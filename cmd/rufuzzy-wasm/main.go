//go:build js && wasm

package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"syscall/js"
)

func argStringMax(args []js.Value, idx int, def string, required bool, maxBytes int) (string, error) {
	if idx >= len(args) || args[idx].IsUndefined() || args[idx].IsNull() {
		if required {
			return "", fmt.Errorf("missing required string argument at index %d", idx)
		}
		return def, nil
	}
	if args[idx].Type() != js.TypeString {
		return "", fmt.Errorf("argument %d must be a string", idx)
	}
	v := args[idx]
	// Box primitive JS string into a String object (O(1) wrapper, no copy) so syscall/js can inspect .length / .slice.
	boxed := js.Global().Get("Object").Invoke(v)
	utf16Len := boxed.Get("length").Int()
	if utf16Len > maxBytes {
		return "", fmt.Errorf("argument %d length exceeds limit %d bytes", idx, maxBytes)
	}
	// Each UTF-16 code unit encodes to at most 3 UTF-8 bytes (a valid surrogate pair of 2 units encodes to 4 bytes).
	// When utf16Len <= maxBytes/3, the UTF-8 representation is guaranteed to fit within maxBytes.
	if utf16Len <= maxBytes/3 {
		return v.String(), nil
	}
	// Stream large non-ASCII JS strings in 64k UTF-16 chunks so oversized payloads abort early
	// without allocating the entire string in Go memory.
	const chunkUnits = 65536
	var sb strings.Builder
	totalBytes := 0
	for pos := 0; pos < utf16Len; {
		end := pos + chunkUnits
		if end > utf16Len {
			end = utf16Len
		} else {
			// Avoid splitting a valid UTF-16 surrogate pair across chunk boundaries
			// (only extend when a high surrogate at end-1 is paired with a low surrogate at end).
			hi := boxed.Call("charCodeAt", end-1).Int()
			if hi >= 0xD800 && hi <= 0xDBFF {
				lo := boxed.Call("charCodeAt", end).Int()
				if lo >= 0xDC00 && lo <= 0xDFFF {
					end++
				}
			}
		}
		chunk := boxed.Call("slice", pos, end).String()
		totalBytes += len(chunk)
		if totalBytes > maxBytes {
			return "", fmt.Errorf("argument %d UTF-8 size exceeds limit %d bytes", idx, maxBytes)
		}
		sb.WriteString(chunk)
		pos = end
	}
	return sb.String(), nil
}

func argString(args []js.Value, idx int, def string, required bool) (string, error) {
	return argStringMax(args, idx, def, required, maxWasmJSONBytes)
}

func argInt(args []js.Value, idx int, def int, required bool) (int, error) {
	if idx >= len(args) || args[idx].IsUndefined() || args[idx].IsNull() {
		if required {
			return 0, fmt.Errorf("missing required integer argument at index %d", idx)
		}
		return def, nil
	}
	if args[idx].Type() != js.TypeNumber {
		return 0, fmt.Errorf("argument %d must be a number", idx)
	}
	f := args[idx].Float()
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < -1e15 || f > 1e15 {
		return 0, fmt.Errorf("argument %d must be a finite integer", idx)
	}
	return int(f), nil
}

func argInt64(args []js.Value, idx int) (int64, error) {
	if idx >= len(args) || args[idx].Type() != js.TypeNumber {
		return 0, fmt.Errorf("argument %d must be a numeric handle", idx)
	}
	f := args[idx].Float()
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < 1 || f > 9007199254740991 {
		return 0, fmt.Errorf("argument %d is not a valid integer handle", idx)
	}
	return int64(f), nil
}

func argFloat(args []js.Value, idx int, def float64) (float64, error) {
	if idx >= len(args) || args[idx].IsUndefined() || args[idx].IsNull() {
		return def, nil
	}
	if args[idx].Type() != js.TypeNumber {
		return 0, fmt.Errorf("argument %d must be a number", idx)
	}
	return args[idx].Float(), nil
}

func main() {
	engine := newWasmEngine()
	done := make(chan struct{})
	var shutdownOnce sync.Once

	uint8ArrayCtor := js.Global().Get("Uint8Array")
	apiObj := js.Global().Get("Object").New()
	var funcs []js.Func

	reg := func(name string, fn func(this js.Value, args []js.Value) any) {
		jf := js.FuncOf(fn)
		funcs = append(funcs, jf)
		apiObj.Set(name, jf)
	}

	reg("versionInfo", func(_ js.Value, _ []js.Value) any {
		return engine.versionInfoJSON()
	})

	reg("normalize", func(_ js.Value, args []js.Value) any {
		text, err := argString(args, 0, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		profile, err := argString(args, 1, "entity", false)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.normalizeJSON(text, profile)
	})

	reg("phonetic", func(_ js.Value, args []js.Value) any {
		text, err := argString(args, 0, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		profile, err := argString(args, 1, "entity", false)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.phoneticJSON(text, profile)
	})

	reg("score", func(_ js.Value, args []js.Value) any {
		query, err := argString(args, 0, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		target, err := argString(args, 1, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		profile, err := argString(args, 2, "entity", false)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.scoreJSON(query, target, profile)
	})

	reg("scoreBatch", func(_ js.Value, args []js.Value) any {
		pairsJSON, err := argString(args, 0, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		profile, err := argString(args, 1, "entity", false)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.scoreBatchJSON(pairsJSON, profile)
	})

	reg("matchTopK", func(_ js.Value, args []js.Value) any {
		query, err := argString(args, 0, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		corpusJSON, err := argString(args, 1, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		topK, err := argInt(args, 2, 5, false)
		if err != nil {
			return errJSON(err.Error())
		}
		minScore, err := argFloat(args, 3, 0.0)
		if err != nil {
			return errJSON(err.Error())
		}
		profile, err := argString(args, 4, "entity", false)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.matchTopKJSON(query, corpusJSON, topK, minScore, profile)
	})

	reg("buildIndex", func(_ js.Value, args []js.Value) any {
		corpusJSON, err := argString(args, 0, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		profile, err := argString(args, 1, "entity", false)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.buildIndexJSON(corpusJSON, profile)
	})

	reg("loadIndexBytes", func(_ js.Value, args []js.Value) any {
		return withWasmRecover(func() string {
			if len(args) < 1 || !args[0].InstanceOf(uint8ArrayCtor) {
				return errJSON("argument 0 must be a Uint8Array")
			}
			n := args[0].Get("byteLength").Int()
			if n <= 0 {
				return errJSON("empty index buffer")
			}
			if n > maxWasmIndexBytes {
				return errJSON(fmt.Sprintf("index size %d exceeds limit %d bytes", n, maxWasmIndexBytes))
			}
			// Claim a handle slot BEFORE allocating up to 128 MiB and copying bytes from JS.
			handle, err := engine.reserveHandle()
			if err != nil {
				return errJSON(err.Error())
			}
			defer engine.cancelHandle(handle)
			buf := make([]byte, n)
			js.CopyBytesToGo(buf, args[0])
			return engine.loadReservedIndexBytesJSON(handle, buf)
		})
	})

	reg("saveIndexBytes", func(_ js.Value, args []js.Value) any {
		resObj := js.Global().Get("Object").New()
		handle, err := argInt64(args, 0)
		if err != nil {
			resObj.Set("ok", false)
			resObj.Set("error", err.Error())
			return resObj
		}
		raw, err := engine.saveIndexBytes(handle)
		if err != nil {
			resObj.Set("ok", false)
			resObj.Set("error", err.Error())
			return resObj
		}
		jsBytes := uint8ArrayCtor.New(len(raw))
		js.CopyBytesToJS(jsBytes, raw)
		resObj.Set("ok", true)
		resObj.Set("bytes", jsBytes)
		return resObj
	})

	reg("searchIndex", func(_ js.Value, args []js.Value) any {
		handle, err := argInt64(args, 0)
		if err != nil {
			return errJSON(err.Error())
		}
		query, err := argString(args, 1, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		topK, err := argInt(args, 2, 5, false)
		if err != nil {
			return errJSON(err.Error())
		}
		minScore, err := argFloat(args, 3, 0.0)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.searchIndexJSON(handle, query, topK, minScore)
	})

	reg("searchIndexBatch", func(_ js.Value, args []js.Value) any {
		handle, err := argInt64(args, 0)
		if err != nil {
			return errJSON(err.Error())
		}
		queriesJSON, err := argString(args, 1, "", true)
		if err != nil {
			return errJSON(err.Error())
		}
		topK, err := argInt(args, 2, 5, false)
		if err != nil {
			return errJSON(err.Error())
		}
		minScore, err := argFloat(args, 3, 0.0)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.searchIndexBatchJSON(handle, queriesJSON, topK, minScore)
	})

	reg("indexStats", func(_ js.Value, args []js.Value) any {
		handle, err := argInt64(args, 0)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.indexStatsJSON(handle)
	})

	reg("freeIndex", func(_ js.Value, args []js.Value) any {
		handle, err := argInt64(args, 0)
		if err != nil {
			return errJSON(err.Error())
		}
		return engine.freeIndexJSON(handle)
	})

	reg("shutdown", func(_ js.Value, _ []js.Value) any {
		freed := 0
		shutdownOnce.Do(func() {
			freed = engine.closeAll()
			if cur := js.Global().Get("__rufuzzyWasm"); cur.Equal(apiObj) {
				js.Global().Delete("__rufuzzyWasm")
			}
			close(done)
		})
		return okJSON(map[string]any{"shutdown": true, "freed_handles": freed})
	})

	js.Global().Set("__rufuzzyWasm", apiObj)
	if cb := js.Global().Get("__rufuzzyWasmOnReady"); cb.Type() == js.TypeFunction {
		js.Global().Delete("__rufuzzyWasmOnReady")
		cb.Invoke(apiObj)
	}

	<-done
	for _, fn := range funcs {
		fn.Release()
	}
}
