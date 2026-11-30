package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DimaKorshikov/rufuzzy"
)

func TestCLIBasicCommands(t *testing.T) {
	var out, errBuf bytes.Buffer

	if code := run([]string{"version"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("version exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), rufuzzy.Version) {
		t.Errorf("version output %q missing %s", out.String(), rufuzzy.Version)
	}

	out.Reset()
	if code := run([]string{"version", "--json"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("version --json exit=%d", code)
	}
	var ver map[string]any
	if err := json.Unmarshal(out.Bytes(), &ver); err != nil || ver["version"] != rufuzzy.Version {
		t.Errorf("invalid version json: %s (%v)", out.String(), err)
	}

	out.Reset()
	if code := run([]string{"phonetic", "--json", "ООО «ТехноМир»"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("phonetic exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"norm":"техномир"`) {
		t.Errorf("unexpected phonetic json: %s", out.String())
	}

	out.Reset()
	if code := run([]string{"distance", "--metric", "dl", "ca", "abc"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("distance exit=%d", code)
	}
	if strings.TrimSpace(out.String()) != "2" {
		t.Errorf("distance dl(ca,abc) = %q, want 2", out.String())
	}

	out.Reset()
	if code := run([]string{"score", "--json", "ксяоми", "Xiaomi"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("score exit=%d", code)
	}
	var sr rufuzzy.ScoreResult
	if err := json.Unmarshal(out.Bytes(), &sr); err != nil || sr.Score < 0.95 {
		t.Errorf("unexpected score json: %s (%v)", out.String(), err)
	}
}

func TestCLIIndexAndStreamingMatchOrderPreservation(t *testing.T) {
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "brands.tsv")
	idxPath := filepath.Join(dir, "brands.rfz")

	corpusTSV := "id\tname\n1\tXiaomi\n2\tGrundfos\n3\tKärcher\n4\tООО «ТехноМир»\n5\tiPhone 14\n6\tiPhone 15\n"
	if err := os.WriteFile(corpusPath, []byte(corpusTSV), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"index", "--in", corpusPath, "--out", idxPath, "--col", "2", "--header"}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("index exit=%d stderr=%s", code, errBuf.String())
	}

	// Stream 200 queries across 8 workers and assert strict output order preservation.
	templates := [][2]string{
		{"ксяоми", "Xiaomi"},
		{"грюндфос", "Grundfos"},
		{"керхер", "Kärcher"},
		{"Техномир ГК", "ООО «ТехноМир»"},
		{"iPhone 14", "iPhone 14"},
	}
	var stdinBuf strings.Builder
	stdinBuf.WriteString("req_id\tquery\n")
	const nQueries = 200
	for i := 0; i < nQueries; i++ {
		tpl := templates[i%len(templates)]
		fmt.Fprintf(&stdinBuf, "%d\t%s\n", i, tpl[0])
	}

	out.Reset()
	errBuf.Reset()
	code := run(
		[]string{"match", "--index", idxPath, "--col", "2", "--header", "--top", "1", "--workers", "8", "--format", "tsv"},
		strings.NewReader(stdinBuf.String()),
		&out,
		&errBuf,
	)
	if code != 0 {
		t.Fatalf("match exit=%d stderr=%s", code, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != nQueries+1 {
		t.Fatalf("match output lines = %d, want %d (header + %d)", len(lines), nQueries+1, nQueries)
	}
	if lines[0] != "query\trank\tdoc_index\tmatch\tscore" {
		t.Errorf("unexpected header: %q", lines[0])
	}
	for i := 0; i < nQueries; i++ {
		parts := strings.Split(lines[i+1], "\t")
		tpl := templates[i%len(templates)]
		if len(parts) != 5 || parts[0] != tpl[0] || parts[3] != tpl[1] {
			t.Fatalf("line %d out of order or wrong match: got %q, want query=%q match=%q", i+1, lines[i+1], tpl[0], tpl[1])
		}
	}

	// CSV input + JSONL output against --corpus directly.
	out.Reset()
	errBuf.Reset()
	csvIn := "id,q\n1,\"ксяоми\"\n2,\"грюндфос\"\n"
	code = run(
		[]string{"match", "--corpus", corpusPath, "--corpus-col", "2", "--corpus-header", "--delim", "\t", "--top", "2", "--format", "json"},
		strings.NewReader("ксяоми\nгрюндфос\n"),
		&out,
		&errBuf,
	)
	if code != 0 {
		t.Fatalf("match --corpus json exit=%d stderr=%s", code, errBuf.String())
	}
	jsonLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(jsonLines) != 2 {
		t.Fatalf("expected 2 JSONL lines, got %d", len(jsonLines))
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(jsonLines[0]), &rec); err != nil || rec["query"] != "ксяоми" {
		t.Errorf("bad jsonl line 0: %s (%v)", jsonLines[0], err)
	}

	// CSV query input with --csv flag.
	out.Reset()
	errBuf.Reset()
	code = run(
		[]string{"match", "--index", idxPath, "--csv", "--delim", ",", "--col", "2", "--header", "--top", "1"},
		strings.NewReader(csvIn),
		&out,
		&errBuf,
	)
	if code != 0 || !strings.Contains(out.String(), "Xiaomi") || !strings.Contains(out.String(), "Grundfos") {
		t.Fatalf("match --csv failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Corrupted index returns exit code 1 cleanly.
	corruptPath := filepath.Join(dir, "corrupt.rfz")
	_ = os.WriteFile(corruptPath, []byte("not-a-valid-index"), 0o644)
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"match", "--index", corruptPath}, strings.NewReader("test\n"), &out, &errBuf); code != 1 {
		t.Errorf("corrupted index exit=%d, want 1", code)
	}
}

type failingWriter struct {
	limit   int
	written int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.written >= w.limit {
		return 0, fmt.Errorf("simulated broken pipe")
	}
	rem := w.limit - w.written
	if len(p) <= rem {
		w.written += len(p)
		return len(p), nil
	}
	w.written += rem
	return rem, fmt.Errorf("simulated broken pipe")
}

type infiniteQueryReader struct {
	line  []byte
	pos   int
	reads int
}

func (r *infiniteQueryReader) Read(p []byte) (int, error) {
	r.reads++
	n := 0
	for n < len(p) {
		copied := copy(p[n:], r.line[r.pos:])
		n += copied
		r.pos = (r.pos + copied) % len(r.line)
	}
	return n, nil
}

type blockingSignalingReader struct {
	payload []byte
	pos     int
	entered chan struct{}
	unblock chan struct{}
	once    bool
}

func (r *blockingSignalingReader) Read(p []byte) (int, error) {
	if r.pos < len(r.payload) {
		n := copy(p, r.payload[r.pos:])
		r.pos += n
		return n, nil
	}
	if !r.once {
		r.once = true
		close(r.entered)
	}
	<-r.unblock
	return 0, io.EOF
}

type gatedFailingWriter struct {
	gate <-chan struct{}
}

func (w *gatedFailingWriter) Write(p []byte) (int, error) {
	<-w.gate
	return 0, fmt.Errorf("simulated broken pipe after reader blocked")
}

func TestCLIAuditRegressions(t *testing.T) {
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "brands.tsv")
	idxPath := filepath.Join(dir, "brands.rfz")
	queriesPath := filepath.Join(dir, "queries.tsv")

	origCorpus := []byte("Xiaomi\nGrundfos\nKärcher\n")
	origQueries := []byte("ксяоми\nгрюндфос\n")
	if err := os.WriteFile(corpusPath, origCorpus, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(queriesPath, origQueries, 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"index", "--in", corpusPath, "--out", idxPath}, nil, &out, &errBuf); code != 0 {
		t.Fatalf("index build failed: code=%d err=%s", code, errBuf.String())
	}
	origIdx, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatal(err)
	}

	// P0 #1: refuse truncating input/index/corpus files directly or via symlink.
	t.Run("refuse_same_file_output", func(t *testing.T) {
		symQueries := filepath.Join(dir, "queries_link.tsv")
		if err := os.Symlink(queriesPath, symQueries); err != nil {
			t.Fatalf("symlink failed: %v", err)
		}

		cases := []struct {
			name      string
			args      []string
			checkFile string
			wantBytes []byte
		}{
			{
				name:      "match_in_equals_out",
				args:      []string{"match", "--index", idxPath, "--in", queriesPath, "--out", queriesPath},
				checkFile: queriesPath,
				wantBytes: origQueries,
			},
			{
				name:      "match_in_equals_out_symlink",
				args:      []string{"match", "--index", idxPath, "--in", queriesPath, "--out", symQueries},
				checkFile: queriesPath,
				wantBytes: origQueries,
			},
			{
				name:      "match_index_equals_out",
				args:      []string{"match", "--index", idxPath, "--in", queriesPath, "--out", idxPath},
				checkFile: idxPath,
				wantBytes: origIdx,
			},
			{
				name:      "match_corpus_equals_out",
				args:      []string{"match", "--corpus", corpusPath, "--in", queriesPath, "--out", corpusPath},
				checkFile: corpusPath,
				wantBytes: origCorpus,
			},
			{
				name:      "index_in_equals_out",
				args:      []string{"index", "--in", corpusPath, "--out", corpusPath},
				checkFile: corpusPath,
				wantBytes: origCorpus,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				out.Reset()
				errBuf.Reset()
				if code := run(tc.args, nil, &out, &errBuf); code != 2 {
					t.Fatalf("got exit=%d, want 2 (stderr=%s)", code, errBuf.String())
				}
				got, err := os.ReadFile(tc.checkFile)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, tc.wantBytes) {
					t.Fatalf("file %s was modified/truncated!", tc.checkFile)
				}
			})
		}

		// Also protect redirected regular file on stdin against --out pointing to the same file.
		f, err := os.Open(queriesPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"match", "--index", idxPath, "--out", queriesPath}, f, &out, &errBuf); code != 2 {
			t.Fatalf("stdin==out got exit=%d, want 2 (stderr=%s)", code, errBuf.String())
		}
		if got, _ := os.ReadFile(queriesPath); !bytes.Equal(got, origQueries) {
			t.Fatalf("queriesPath was modified via stdin==out!")
		}
	})

	// P1 #4 & P2 #3 (round 2): invalid --workers, --top, and NaN/Inf --min-score rejected cleanly.
	t.Run("validate_workers_top_and_min_score", func(t *testing.T) {
		errBuf.Reset()
		if code := run([]string{"match", "--index", idxPath, "--workers", "999999"}, strings.NewReader("ксяоми\n"), &out, &errBuf); code != 2 {
			t.Errorf("--workers 999999 exit=%d, want 2", code)
		}
		errBuf.Reset()
		if code := run([]string{"match", "--index", idxPath, "--top", "0"}, strings.NewReader("ксяоми\n"), &out, &errBuf); code != 2 {
			t.Errorf("--top 0 exit=%d, want 2", code)
		}
		for _, badScore := range []string{"NaN", "+Inf", "-Inf", "-0.1", "1.5"} {
			errBuf.Reset()
			if code := run([]string{"match", "--index", idxPath, "--min-score", badScore}, strings.NewReader("ксяоми\n"), &out, &errBuf); code != 2 {
				t.Errorf("--min-score %s exit=%d, want 2", badScore, code)
			}
		}
	})

	// P1 #5: broken output stops streaming match even on an infinite query reader.
	t.Run("write_error_stops_infinite_stream", func(t *testing.T) {
		inf := &infiniteQueryReader{line: []byte("ксяоми\n")}
		fw := &failingWriter{limit: 16}
		errBuf.Reset()
		code := run([]string{"match", "--index", idxPath, "--workers", "2", "--top", "1"}, inf, fw, &errBuf)
		if code != 1 {
			t.Fatalf("expected exit=1 on failing writer, got %d (stderr=%s)", code, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "write output") {
			t.Errorf("expected write output error in stderr, got %q", errBuf.String())
		}
	})

	// P1 #3 (round 4): concurrent rename of the loaded --index file to the --out path between
	// LoadIndexFile and opening --out must still be caught via os.SameFile without truncating it.
	t.Run("refuse_renamed_index_to_output", func(t *testing.T) {
		renIdxPath := filepath.Join(dir, "rename_src.rfz")
		renOutPath := filepath.Join(dir, "rename_dst.rfz")
		if err := os.WriteFile(renIdxPath, origIdx, 0o644); err != nil {
			t.Fatal(err)
		}
		afterLoadIndexHook = func() {
			if err := os.Rename(renIdxPath, renOutPath); err != nil {
				t.Errorf("rename in hook failed: %v", err)
			}
		}
		defer func() { afterLoadIndexHook = nil }()

		out.Reset()
		errBuf.Reset()
		if code := run([]string{"match", "--index", renIdxPath, "--in", queriesPath, "--out", renOutPath}, nil, &out, &errBuf); code != 2 {
			t.Fatalf("renamed index->out got exit=%d, want 2 (stderr=%s)", code, errBuf.String())
		}
		got, err := os.ReadFile(renOutPath)
		if err != nil {
			t.Fatalf("read renamed index: %v", err)
		}
		if !bytes.Equal(got, origIdx) {
			t.Fatalf("renamed index file was modified/truncated!")
		}
	})

	// P1 #1 (round 2) & P2 (round 3): broken output exits promptly even when stdin is
	// deterministically confirmed to be blocked inside ReadString (TSV) or csv.Reader.Read (CSV).
	// Two 300 KiB lines fit inside the bounded channel buffers so the reader always finishes
	// reading them and blocks on the follow-up Read() (closing enteredBlockingRead), while the
	// first 300 KiB output row overflows the 256 KiB bufio.Writer and triggers the gated write error
	// strictly AFTER the reader is blocked in Read().
	longPad := strings.Repeat(" ", 270*1024) + "а"
	for _, tc := range []struct {
		name string
		args []string
		line string
	}{
		{
			name: "write_error_stops_open_pipe_tsv",
			args: []string{"match", "--index", idxPath, "--workers", "2", "--top", "1"},
			line: "ксяоми " + longPad + "\n",
		},
		{
			name: "write_error_stops_open_pipe_csv",
			args: []string{"match", "--index", idxPath, "--csv", "--delim", ",", "--col", "2", "--workers", "2", "--top", "1"},
			line: "1,\"ксяоми " + longPad + "\"\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enteredBlockingRead := make(chan struct{})
			unblockRead := make(chan struct{})
			defer close(unblockRead)

			reader := &blockingSignalingReader{
				payload: []byte(tc.line + tc.line),
				entered: enteredBlockingRead,
				unblock: unblockRead,
			}
			writer := &gatedFailingWriter{gate: enteredBlockingRead}

			doneRun := make(chan int, 1)
			var localErr bytes.Buffer
			go func() {
				doneRun <- run(tc.args, reader, writer, &localErr)
			}()

			// Verify that the reader actually reached and blocked on the follow-up Read(),
			// and that run() still returns exit code 1 BEFORE defer closes unblockRead.
			select {
			case <-enteredBlockingRead:
			case <-time.After(5 * time.Second):
				t.Fatalf("reader never entered blocking Read()")
			}

			select {
			case code := <-doneRun:
				if code != 1 {
					t.Fatalf("expected exit=1 on blocked reader + write error, got %d (stderr=%s)", code, localErr.String())
				}
				if !strings.Contains(localErr.String(), "write output") {
					t.Errorf("expected write output error in stderr, got %q", localErr.String())
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("cmdMatch hung waiting on blocked stdin after write error")
			}
		})
	}

	// Verify that writing to a distinct existing --out file properly truncates previous longer contents.
	t.Run("truncate_distinct_existing_output", func(t *testing.T) {
		outPath := filepath.Join(dir, "existing_out.tsv")
		if err := os.WriteFile(outPath, []byte(strings.Repeat("OLD_TRAILING_DATA\n", 100)), 0o644); err != nil {
			t.Fatal(err)
		}
		errBuf.Reset()
		if code := run([]string{"match", "--index", idxPath, "--in", queriesPath, "--out", outPath, "--top", "1"}, nil, &out, &errBuf); code != 0 {
			t.Fatalf("match to existing output exit=%d stderr=%s", code, errBuf.String())
		}
		got, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got), "OLD_TRAILING_DATA") {
			t.Fatalf("output file was not truncated before writing: %q", string(got))
		}
	})

	// P2 #1: strict RFC 4180 CSV rejects malformed quotes instead of silently coalescing.
	t.Run("strict_rfc4180_csv", func(t *testing.T) {
		out.Reset()
		errBuf.Reset()
		badCSV := "id,q\n1,\"unclosed quote\n2,\"ксяоми\"\n"
		if code := run([]string{"match", "--index", idxPath, "--csv", "--delim", ",", "--col", "2", "--header"}, strings.NewReader(badCSV), &out, &errBuf); code != 1 {
			t.Errorf("malformed CSV exit=%d, want 1 (stderr=%s)", code, errBuf.String())
		}
	})

	// P2 #2: short commands return exit=1 when writing stdout fails.
	t.Run("short_commands_check_stdout_errors", func(t *testing.T) {
		cmds := [][]string{
			{"version"},
			{"version", "--json"},
			{"phonetic", "Xiaomi"},
			{"distance", "abc", "abd"},
			{"score", "ксяоми", "Xiaomi"},
		}
		for _, c := range cmds {
			errBuf.Reset()
			if code := run(c, nil, &failingWriter{limit: 0}, &errBuf); code != 1 {
				t.Errorf("cmd %v with failing stdout exit=%d, want 1", c, code)
			}
		}
	})
}
