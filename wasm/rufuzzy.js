/**
 * Thin zero-dependency JavaScript wrapper for rufuzzy WebAssembly (cmd/rufuzzy-wasm).
 * Works in modern browsers (main thread & Web Workers) and Node.js (v20+, or v18 with globalThis.crypto).
 *
 * Requires Go's matching `wasm_exec.js` runtime to be loaded first (providing `globalThis.Go`).
 */
(function (root, factory) {
  if (typeof module === "object" && module.exports) {
    module.exports = factory();
  } else {
    root.RuFuzzyWasm = factory();
  }
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  "use strict";

  const EXPECTED_WASM_API_VERSION = 1;
  const EXPECTED_INDEX_SCHEMA_VERSION = 1;
  const EXPECTED_PHONETIC_RULES_VERSION = 12;
  const MAX_WASM_CORPUS = 250000;
  const MAX_WASM_BATCH = 10000;
  const MAX_WASM_TOP_K = 1000;
  const MAX_WASM_BATCH_TOTAL_RESULTS = 200000;
  const MAX_WASM_JSON_BYTES = 32 * 1024 * 1024;
  const MAX_WASM_INDEX_BYTES = 128 * 1024 * 1024;

  function defaultLimits() {
    return {
      maxCorpus: MAX_WASM_CORPUS,
      maxBatch: MAX_WASM_BATCH,
      maxTopK: MAX_WASM_TOP_K,
      maxBatchTotalResults: MAX_WASM_BATCH_TOTAL_RESULTS,
      maxJsonBytes: MAX_WASM_JSON_BYTES,
      maxIndexBytes: MAX_WASM_INDEX_BYTES,
    };
  }

  function validateProfile(profile) {
    if (profile !== "" && profile !== "entity" && profile !== "product") {
      throw new Error('rufuzzy-wasm: unknown profile (expected "entity" or "product")');
    }
  }

  function validateTopKAndMinScore(topK, minScore, maxTopK) {
    if (typeof topK !== "number" || !Number.isInteger(topK) || topK <= 0 || topK > maxTopK) {
      const desc = typeof topK === "number" ? String(topK) : typeof topK;
      throw new Error(`rufuzzy-wasm: invalid top_k (${desc}; must be an integer in [1, ${maxTopK}])`);
    }
    if (typeof minScore !== "number" || !Number.isFinite(minScore) || minScore < 0 || minScore > 1) {
      const desc = typeof minScore === "number" ? String(minScore) : typeof minScore;
      throw new Error(`rufuzzy-wasm: invalid min_score (${desc}; must be finite in [0, 1])`);
    }
  }

  /**
   * Computes exact UTF-8 byte length of `str` without allocating memory,
   * returning -1 immediately if it exceeds `limit`.
   */
  function measureUtf8Bytes(str, limit) {
    const len = str.length;
    if (len > limit) {
      return -1;
    }
    let bytes = 0;
    for (let i = 0; i < len; i++) {
      const c = str.charCodeAt(i);
      if (c < 0x80) {
        bytes += 1;
      } else if (c < 0x800) {
        bytes += 2;
      } else if (c >= 0xd800 && c <= 0xdbff) {
        if (i + 1 < len) {
          const next = str.charCodeAt(i + 1);
          if (next >= 0xdc00 && next <= 0xdfff) {
            bytes += 4;
            i++;
          } else {
            bytes += 3;
          }
        } else {
          bytes += 3;
        }
      } else {
        bytes += 3;
      }
      if (bytes > limit) {
        return -1;
      }
    }
    return bytes;
  }

  /**
   * Computes exact UTF-8 byte length of `JSON.stringify(str)` without allocating,
   * accounting for quotes, JSON escape sequences, UTF-8 multibyte chars, and lone surrogates.
   * Returns -1 immediately as soon as `remainingBudget` is exceeded.
   */
  function measureJsonStringUtf8Bytes(str, remainingBudget) {
    const len = str.length;
    if (len + 2 > remainingBudget) {
      return -1;
    }
    let bytes = 2; // surrounding double quotes
    for (let i = 0; i < len; i++) {
      const c = str.charCodeAt(i);
      if (
        c === 0x22 || // "
        c === 0x5c || // \
        c === 0x08 || // \b
        c === 0x09 || // \t
        c === 0x0a || // \n
        c === 0x0c || // \f
        c === 0x0d // \r
      ) {
        bytes += 2;
      } else if (c < 0x20) {
        bytes += 6; // \u00xx
      } else if (c < 0x80) {
        bytes += 1;
      } else if (c < 0x800) {
        bytes += 2;
      } else if (c >= 0xd800 && c <= 0xdbff) {
        if (i + 1 < len) {
          const next = str.charCodeAt(i + 1);
          if (next >= 0xdc00 && next <= 0xdfff) {
            bytes += 4;
            i++;
          } else {
            bytes += 6; // lone high surrogate -> \udxxx
          }
        } else {
          bytes += 6;
        }
      } else if (c >= 0xdc00 && c <= 0xdfff) {
        bytes += 6; // lone low surrogate -> \udxxx
      } else {
        bytes += 3;
      }
      if (bytes > remainingBudget) {
        return -1;
      }
    }
    return bytes;
  }

  function validateSingleString(val, maxBytes, field) {
    if (typeof val !== "string") {
      throw new TypeError(`rufuzzy-wasm: ${field} must be a string`);
    }
    if (measureUtf8Bytes(val, maxBytes) < 0) {
      throw new Error(`rufuzzy-wasm: ${field} UTF-8 size exceeds limit ${maxBytes} bytes`);
    }
    return val;
  }

  function serializeStringArrayStrict(arr, maxLen, maxBytes, field, formatOverflow) {
    if (!Array.isArray(arr)) {
      throw new TypeError(`rufuzzy-wasm: ${field} must be an array of strings`);
    }
    const len = arr.length;
    if (typeof len !== "number" || !Number.isSafeInteger(len) || len < 0) {
      throw new TypeError(`rufuzzy-wasm: ${field} must have a valid non-negative integer length`);
    }
    if (len > maxLen) {
      throw new Error(
        formatOverflow ? formatOverflow(len) : `rufuzzy-wasm: ${field} count ${len} exceeds limit ${maxLen}`
      );
    }
    // Snapshot primitive strings once into a fresh plain array so JSON.stringify
    // cannot re-invoke user getters or custom toJSON hooks (TOCTOU protection).
    const clean = new Array(len);
    let totalBytes = 2; // "[]"
    for (let i = 0; i < len; i++) {
      const item = arr[i];
      if (typeof item !== "string") {
        throw new TypeError(`rufuzzy-wasm: ${field}[${i}] must be a string`);
      }
      if (i > 0) {
        totalBytes += 1; // ","
      }
      const n = measureJsonStringUtf8Bytes(item, maxBytes - totalBytes);
      if (n < 0) {
        throw new Error(`rufuzzy-wasm: ${field} JSON size exceeds limit ${maxBytes} bytes`);
      }
      totalBytes += n;
      clean[i] = item;
    }
    return JSON.stringify(clean);
  }

  function serializePairsStrict(pairs, maxLen, maxBytes) {
    if (!Array.isArray(pairs)) {
      throw new TypeError("rufuzzy-wasm: pairs must be an array of [query, target] tuples");
    }
    const len = pairs.length;
    if (typeof len !== "number" || !Number.isSafeInteger(len) || len < 0) {
      throw new TypeError("rufuzzy-wasm: pairs must have a valid non-negative integer length");
    }
    if (len > maxLen) {
      throw new Error(`rufuzzy-wasm: pairs count ${len} exceeds limit ${maxLen}`);
    }
    const clean = new Array(len);
    let totalBytes = 2; // "[]"
    for (let i = 0; i < len; i++) {
      const pair = pairs[i];
      if (!Array.isArray(pair) || pair.length !== 2) {
        throw new TypeError(`rufuzzy-wasm: pairs[${i}] must contain exactly 2 strings`);
      }
      const a = pair[0];
      const b = pair[1];
      if (typeof a !== "string") {
        throw new TypeError(`rufuzzy-wasm: pairs[${i}][0] must be a string`);
      }
      if (typeof b !== "string") {
        throw new TypeError(`rufuzzy-wasm: pairs[${i}][1] must be a string`);
      }
      totalBytes += (i > 0 ? 1 : 0) + 3; // optional ",", "[", ",", "]"
      if (totalBytes > maxBytes) {
        throw new Error(`rufuzzy-wasm: pairs JSON size exceeds limit ${maxBytes} bytes`);
      }
      const n0 = measureJsonStringUtf8Bytes(a, maxBytes - totalBytes);
      if (n0 < 0) {
        throw new Error(`rufuzzy-wasm: pairs JSON size exceeds limit ${maxBytes} bytes`);
      }
      totalBytes += n0;
      const n1 = measureJsonStringUtf8Bytes(b, maxBytes - totalBytes);
      if (n1 < 0) {
        throw new Error(`rufuzzy-wasm: pairs JSON size exceeds limit ${maxBytes} bytes`);
      }
      totalBytes += n1;
      clean[i] = [a, b];
    }
    return JSON.stringify(clean);
  }

  function unwrapEnvelope(rawJson) {
    if (typeof rawJson !== "string") {
      throw new Error("rufuzzy-wasm: unexpected non-string bridge response");
    }
    const env = JSON.parse(rawJson);
    if (!env || typeof env !== "object") {
      throw new Error("rufuzzy-wasm: malformed JSON envelope");
    }
    if (!env.ok) {
      throw new Error(env.error || "rufuzzy-wasm: unknown engine error");
    }
    return env.data;
  }

  function toValidatedUint8View(bytes, maxIndexBytes) {
    const cap = maxIndexBytes || MAX_WASM_INDEX_BYTES;
    let view;
    if (bytes instanceof Uint8Array) {
      view = bytes;
    } else if (bytes instanceof ArrayBuffer) {
      view = new Uint8Array(bytes);
    } else if (ArrayBuffer.isView(bytes)) {
      view = new Uint8Array(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    } else {
      throw new TypeError("rufuzzy-wasm: bytes must be a Uint8Array, ArrayBuffer, or TypedArray");
    }
    if (view.byteLength === 0) {
      throw new Error("rufuzzy-wasm: empty index buffer");
    }
    if (view.byteLength > cap) {
      throw new Error(
        `rufuzzy-wasm: index size ${view.byteLength} exceeds limit ${cap} bytes`
      );
    }
    return view;
  }

  class RuFuzzyWasmIndex {
    constructor(client, api, handle, stats, fingerprint) {
      this._client = client;
      this._api = api;
      this._handle = handle;
      this._stats = stats;
      this._fingerprint = fingerprint;
    }

    _ensureOpen() {
      if (!this._handle || !this._api || !this._client || this._client._closed) {
        throw new Error("rufuzzy-wasm: index has been closed");
      }
    }

    get fingerprint() {
      return this._fingerprint;
    }

    stats() {
      this._ensureOpen();
      const data = unwrapEnvelope(this._api.indexStats(this._handle));
      this._stats = data.stats;
      this._fingerprint = data.fingerprint;
      return data;
    }

    search(query, opts = {}) {
      this._ensureOpen();
      const lim = this._client._limits;
      const topK = opts.topK !== undefined ? opts.topK : 5;
      const minScore = opts.minScore !== undefined ? opts.minScore : 0.0;
      validateTopKAndMinScore(topK, minScore, lim.maxTopK);
      const q = validateSingleString(query, lim.maxJsonBytes, "query");
      return unwrapEnvelope(this._api.searchIndex(this._handle, q, topK, minScore));
    }

    searchBatch(queries, opts = {}) {
      this._ensureOpen();
      const lim = this._client._limits;
      const topK = opts.topK !== undefined ? opts.topK : 5;
      const minScore = opts.minScore !== undefined ? opts.minScore : 0.0;
      validateTopKAndMinScore(topK, minScore, lim.maxTopK);
      const budgetMax = Math.floor(lim.maxBatchTotalResults / topK);
      const maxQueries = Math.min(lim.maxBatch, budgetMax);
      const formatOverflow =
        budgetMax < lim.maxBatch
          ? (len) =>
              `rufuzzy-wasm: batch output budget exceeded: ${len} queries * top_k ${topK} > ${lim.maxBatchTotalResults}`
          : null;
      const payload = serializeStringArrayStrict(
        queries,
        maxQueries,
        lim.maxJsonBytes,
        "queries",
        formatOverflow
      );
      return unwrapEnvelope(this._api.searchIndexBatch(this._handle, payload, topK, minScore));
    }

    saveBytes() {
      this._ensureOpen();
      const res = this._api.saveIndexBytes(this._handle);
      if (!res || !res.ok) {
        throw new Error((res && res.error) || "rufuzzy-wasm: saveIndexBytes failed");
      }
      return res.bytes;
    }

    close() {
      if (!this._handle) {
        this._api = null;
        this._client = null;
        return;
      }
      const h = this._handle;
      const api = this._api;
      const client = this._client;
      this._handle = 0;
      this._api = null;
      this._client = null;
      if (!api || !client || client._closed) {
        // Parent client already closed & freed all handles in Go runtime.
        return;
      }
      unwrapEnvelope(api.freeIndex(h));
    }
  }

  class RuFuzzyWasmClient {
    constructor(api, go, runPromise, ownerToken, limits) {
      this._api = api;
      this._go = go;
      this._runPromise = runPromise;
      this._ownerToken = ownerToken;
      this._limits = limits || defaultLimits();
      this._closed = false;
    }

    _ensureOpen() {
      if (this._closed || !this._api) {
        throw new Error("rufuzzy-wasm: client has been closed");
      }
    }

    versionInfo() {
      this._ensureOpen();
      return unwrapEnvelope(this._api.versionInfo());
    }

    normalize(text, profile = "entity") {
      this._ensureOpen();
      validateProfile(profile);
      const s = validateSingleString(text, this._limits.maxJsonBytes, "text");
      return unwrapEnvelope(this._api.normalize(s, profile));
    }

    phonetic(text, profile = "entity") {
      this._ensureOpen();
      validateProfile(profile);
      const s = validateSingleString(text, this._limits.maxJsonBytes, "text");
      return unwrapEnvelope(this._api.phonetic(s, profile));
    }

    score(query, target, profile = "entity") {
      this._ensureOpen();
      validateProfile(profile);
      const q = validateSingleString(query, this._limits.maxJsonBytes, "query");
      const t = validateSingleString(target, this._limits.maxJsonBytes, "target");
      return unwrapEnvelope(this._api.score(q, t, profile));
    }

    scoreBatch(pairs, profile = "entity") {
      this._ensureOpen();
      validateProfile(profile);
      const payload = serializePairsStrict(pairs, this._limits.maxBatch, this._limits.maxJsonBytes);
      return unwrapEnvelope(this._api.scoreBatch(payload, profile));
    }

    matchTopK(query, corpus, opts = {}) {
      this._ensureOpen();
      const topK = opts.topK !== undefined ? opts.topK : 5;
      const minScore = opts.minScore !== undefined ? opts.minScore : 0.0;
      const profile = opts.profile !== undefined ? opts.profile : "entity";
      validateProfile(profile);
      validateTopKAndMinScore(topK, minScore, this._limits.maxTopK);
      const q = validateSingleString(query, this._limits.maxJsonBytes, "query");
      const payload = serializeStringArrayStrict(
        corpus,
        this._limits.maxCorpus,
        this._limits.maxJsonBytes,
        "corpus"
      );
      return unwrapEnvelope(this._api.matchTopK(q, payload, topK, minScore, profile));
    }

    buildIndex(corpus, opts = {}) {
      this._ensureOpen();
      const profile = opts.profile !== undefined ? opts.profile : "entity";
      validateProfile(profile);
      const payload = serializeStringArrayStrict(
        corpus,
        this._limits.maxCorpus,
        this._limits.maxJsonBytes,
        "corpus"
      );
      const data = unwrapEnvelope(this._api.buildIndex(payload, profile));
      return new RuFuzzyWasmIndex(this, this._api, data.handle, data.stats, data.fingerprint);
    }

    loadIndexBytes(bytes) {
      this._ensureOpen();
      const view = toValidatedUint8View(bytes, this._limits.maxIndexBytes);
      const data = unwrapEnvelope(this._api.loadIndexBytes(view));
      return new RuFuzzyWasmIndex(this, this._api, data.handle, data.stats, data.fingerprint);
    }

    async close() {
      if (this._closed) {
        return;
      }
      this._closed = true;
      const api = this._api;
      const go = this._go;
      const ownerToken = this._ownerToken;
      this._api = null;
      this._go = null;
      try {
        if (api && typeof api.shutdown === "function") {
          unwrapEnvelope(api.shutdown());
        }
        if (this._runPromise) {
          await this._runPromise;
        }
      } finally {
        // Go's wasm_exec.js may leave a pending runtime timer after main() exits;
        // clear scheduled timeouts so neither browsers nor Node.js fire _resume() on an exited program.
        if (go && go._scheduledTimeouts instanceof Map) {
          for (const timer of go._scheduledTimeouts.values()) {
            clearTimeout(timer);
          }
          go._scheduledTimeouts.clear();
        }
        if (globalThis.__rufuzzyWasmOwner === ownerToken) {
          delete globalThis.__rufuzzyWasmOwner;
        }
      }
    }
  }

  /**
   * Instantiates rufuzzy.wasm and returns a ready RuFuzzyWasmClient.
   * Pass either `{ wasmBytes: Uint8Array | ArrayBuffer }` or `{ wasmUrl: string }`.
   */
  async function load(options = {}) {
    const GoCtor = options.Go || (typeof globalThis !== "undefined" ? globalThis.Go : undefined);
    if (typeof GoCtor !== "function") {
      throw new Error(
        "rufuzzy-wasm: Go WebAssembly runtime (wasm_exec.js) must be loaded before calling load()"
      );
    }
    // Synchronously reserve the global JS slot before any await so concurrent load() calls
    // in the same global scope cannot race and overwrite each other's bridge.
    if (globalThis.__rufuzzyWasmOwner || globalThis.__rufuzzyWasm) {
      throw new Error(
        "rufuzzy-wasm: an active or pending instance is already loaded in this JS global scope; call close() first"
      );
    }
    const ownerToken = Symbol("rufuzzyWasmOwner");
    globalThis.__rufuzzyWasmOwner = ownerToken;

    let go = null;
    let client = null;
    try {
      go = new GoCtor();
      let wasmSource;
      if (options.wasmBytes) {
        wasmSource = WebAssembly.instantiate(options.wasmBytes, go.importObject);
      } else if (options.wasmUrl) {
        if (typeof fetch !== "function") {
          throw new Error("rufuzzy-wasm: fetch is unavailable; pass wasmBytes instead");
        }
        const resp = await fetch(options.wasmUrl);
        if (!resp.ok) {
          throw new Error(`rufuzzy-wasm: failed to fetch ${options.wasmUrl} (HTTP ${resp.status})`);
        }
        const mime = ((resp.headers && resp.headers.get("content-type")) || "")
          .split(";")[0]
          .trim()
          .toLowerCase();
        if (typeof WebAssembly.instantiateStreaming === "function" && mime === "application/wasm") {
          const fallback = typeof resp.clone === "function" ? resp.clone() : null;
          wasmSource = WebAssembly.instantiateStreaming(resp, go.importObject).catch(async (err) => {
            if (!fallback) {
              throw err;
            }
            const buf = await fallback.arrayBuffer();
            return WebAssembly.instantiate(buf, go.importObject);
          });
        } else {
          const buf = await resp.arrayBuffer();
          wasmSource = WebAssembly.instantiate(buf, go.importObject);
        }
      } else {
        throw new Error("rufuzzy-wasm: either wasmBytes or wasmUrl is required");
      }

      const instantiated = await wasmSource;
      const instance = instantiated.instance || instantiated;

      let resolveReady;
      const readyPromise = new Promise((resolve) => {
        resolveReady = resolve;
      });
      globalThis.__rufuzzyWasmOnReady = (api) => resolveReady(api);

      let runErr = null;
      const runPromise = Promise.resolve(go.run(instance)).catch((err) => {
        runErr = err;
        throw err;
      });

      let api;
      try {
        api = await Promise.race([
          readyPromise,
          runPromise.then(() => {
            throw runErr || new Error("rufuzzy-wasm: Go WASM runtime exited before signaling readiness");
          }),
        ]);
      } finally {
        if (globalThis.__rufuzzyWasmOnReady) {
          delete globalThis.__rufuzzyWasmOnReady;
        }
      }

      client = new RuFuzzyWasmClient(api, go, runPromise, ownerToken, defaultLimits());
      const info = client.versionInfo();
      client._limits = {
        maxCorpus: info.max_corpus || MAX_WASM_CORPUS,
        maxBatch: info.max_batch || MAX_WASM_BATCH,
        maxTopK: info.max_top_k || MAX_WASM_TOP_K,
        maxBatchTotalResults: info.max_batch_total_results || MAX_WASM_BATCH_TOTAL_RESULTS,
        maxJsonBytes: info.max_json_bytes || MAX_WASM_JSON_BYTES,
        maxIndexBytes: info.max_index_bytes || MAX_WASM_INDEX_BYTES,
      };
      if (info.wasm_api_version !== EXPECTED_WASM_API_VERSION) {
        await client.close();
        throw new Error(
          `rufuzzy-wasm: incompatible wasm_api_version=${info.wasm_api_version}, expected ${EXPECTED_WASM_API_VERSION}`
        );
      }
      if (
        options.checkContracts !== false &&
        (info.index_schema_version !== EXPECTED_INDEX_SCHEMA_VERSION ||
          info.phonetic_rules_version !== EXPECTED_PHONETIC_RULES_VERSION)
      ) {
        await client.close();
        throw new Error(
          `rufuzzy-wasm: contract mismatch (schema=${info.index_schema_version}, rules=${info.phonetic_rules_version})`
        );
      }
      return client;
    } catch (err) {
      if (go && go._scheduledTimeouts instanceof Map) {
        for (const timer of go._scheduledTimeouts.values()) {
          clearTimeout(timer);
        }
        go._scheduledTimeouts.clear();
      }
      if (globalThis.__rufuzzyWasmOwner === ownerToken) {
        delete globalThis.__rufuzzyWasmOwner;
      }
      throw err;
    }
  }

  return {
    load,
    RuFuzzyWasmClient,
    RuFuzzyWasmIndex,
    EXPECTED_WASM_API_VERSION,
    EXPECTED_INDEX_SCHEMA_VERSION,
    EXPECTED_PHONETIC_RULES_VERSION,
    MAX_WASM_CORPUS,
    MAX_WASM_BATCH,
    MAX_WASM_TOP_K,
    MAX_WASM_BATCH_TOTAL_RESULTS,
    MAX_WASM_JSON_BYTES,
    MAX_WASM_INDEX_BYTES,
  };
});
