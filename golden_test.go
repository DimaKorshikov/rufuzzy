package rufuzzy

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoldenPairsSchema(t *testing.T) {
	path := filepath.Join("tests", "golden", "golden_pairs.tsv")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()

	validSlices := map[string]bool{
		"exact_typo_ru":   true,
		"phonetic_ru":     true,
		"cross_script":    true,
		"multi_word_orgs": true,
		"sku_and_units":   true,
		"hard_negative":   true,
	}
	counts := make(map[string]int)
	seen := make(map[string]bool)

	sc := bufio.NewScanner(f)
	lineNo := 0
	headerSeen := false
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !headerSeen && strings.HasPrefix(line, "label\t") {
			headerSeen = true
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 5 {
			t.Fatalf("%s:%d: expected 5 tab-separated columns, got %d", path, lineNo, len(parts))
		}
		label, sliceName, query, target := parts[0], parts[1], strings.TrimSpace(parts[2]), strings.TrimSpace(parts[3])
		if label != "0" && label != "1" {
			t.Fatalf("%s:%d: invalid label %q", path, lineNo, label)
		}
		if !validSlices[sliceName] {
			t.Fatalf("%s:%d: unknown slice %q", path, lineNo, sliceName)
		}
		if sliceName == "hard_negative" && label != "0" {
			t.Fatalf("%s:%d: hard_negative must have label 0", path, lineNo)
		}
		if sliceName != "hard_negative" && label != "1" {
			t.Fatalf("%s:%d: positive slice %q must have label 1", path, lineNo, sliceName)
		}
		if query == "" || target == "" {
			t.Fatalf("%s:%d: empty query or target", path, lineNo)
		}
		key := sliceName + "\x00" + strings.ToLower(query) + "\x00" + strings.ToLower(target)
		if seen[key] {
			t.Fatalf("%s:%d: duplicate pair %q -> %q in %s", path, lineNo, query, target, sliceName)
		}
		seen[key] = true
		counts[sliceName]++
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	if !headerSeen {
		t.Fatalf("%s: missing TSV header", path)
	}

	minCounts := map[string]int{
		"exact_typo_ru":   45,
		"phonetic_ru":     45,
		"cross_script":    130,
		"multi_word_orgs": 35,
		"sku_and_units":   25,
		"hard_negative":   70,
	}
	total := 0
	for sl, minN := range minCounts {
		if counts[sl] < minN {
			t.Errorf("slice %q has %d pairs, want >= %d", sl, counts[sl], minN)
		}
		total += counts[sl]
	}
	if total < 350 {
		t.Errorf("total golden pairs = %d, want >= 350", total)
	}
}

func TestGoldenPairsQualityGate(t *testing.T) {
	path := filepath.Join("tests", "golden", "golden_pairs.tsv")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()

	type row struct {
		label  int
		slice  string
		query  string
		target string
	}
	var rows []row
	seenDoc := make(map[string]bool)
	var corpus []string

	sc := bufio.NewScanner(f)
	headerSeen := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !headerSeen && strings.HasPrefix(line, "label\t") {
			headerSeen = true
			continue
		}
		p := strings.Split(line, "\t")
		lbl := 0
		if p[0] == "1" {
			lbl = 1
		}
		r := row{label: lbl, slice: p[1], query: strings.TrimSpace(p[2]), target: strings.TrimSpace(p[3])}
		rows = append(rows, r)
		for _, txt := range []string{r.target, func() string {
			if r.label == 0 {
				return r.query
			}
			return ""
		}()} {
			if txt != "" {
				low := strings.ToLower(txt)
				if !seenDoc[low] {
					seenDoc[low] = true
					corpus = append(corpus, txt)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan: %v", err)
	}

	opts := DefaultMatchOptions()
	prepDocs := make([]Prepared, len(corpus))
	targetIDs := make(map[string]map[int]bool, len(corpus))
	for i, doc := range corpus {
		prepDocs[i] = Prepare(doc, opts)
		low := strings.ToLower(doc)
		if targetIDs[low] == nil {
			targetIDs[low] = make(map[int]bool)
		}
		targetIDs[low][i] = true
	}

	sliceN := make(map[string]int)
	sliceR5 := make(map[string]int)
	negN, negFP80 := 0, 0

	for _, r := range rows {
		if r.label == 0 {
			negN++
			if Score(r.query, r.target, opts).Score >= 0.80 {
				negFP80++
			}
			continue
		}
		sliceN[r.slice]++
		pq := Prepare(r.query, opts)
		gold := targetIDs[strings.ToLower(r.target)]
		// Find rank in top-5
		topScore := make([]float64, 5)
		topID := make([]int, 5)
		for i := range topID {
			topID[i] = -1
		}
		for i := range prepDocs {
			sc := ScorePrepared(pq, prepDocs[i], opts).Score
			if sc <= topScore[4] {
				continue
			}
			pos := 4
			for pos > 0 && sc > topScore[pos-1] {
				topScore[pos] = topScore[pos-1]
				topID[pos] = topID[pos-1]
				pos--
			}
			topScore[pos] = sc
			topID[pos] = i
		}
		for _, id := range topID {
			if id >= 0 && gold[id] {
				sliceR5[r.slice]++
				break
			}
		}
	}

	for sl, n := range sliceN {
		r5 := 100.0 * float64(sliceR5[sl]) / float64(n)
		if r5 < 98.0 {
			t.Errorf("slice %q Recall@5 = %.1f%% (%d/%d), want >= 98.0%%", sl, r5, sliceR5[sl], n)
		}
	}
	fpr := 100.0 * float64(negFP80) / float64(max(1, negN))
	if fpr > 5.0 {
		t.Errorf("hard_negative FPR@0.80 = %.1f%% (%d/%d), want <= 5.0%%", fpr, negFP80, negN)
	}
}
