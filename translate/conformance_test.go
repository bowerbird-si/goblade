//go:build !goblade_no_format

package translate_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/bowerbird-si/goblade/internal/testfixture"
	"github.com/bowerbird-si/goblade/translate"
)

func records[T any](t *testing.T, path string, want int, run func(int, T)) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	n := 0
	for scan.Scan() {
		n++
		var r T
		if err := json.Unmarshal(scan.Bytes(), &r); err != nil {
			t.Fatalf("row %d: %v", n, err)
		}
		run(n, r)
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Fatalf("replayed %d rows, want %d", n, want)
	}
	t.Logf("verified %d fixture rows", n)
}

func fixtureNumber(raw json.RawMessage) any {
	if len(raw) != 0 && raw[0] == '"' {
		var n string
		_ = json.Unmarshal(raw, &n)
		switch n {
		case "INF":
			return math.Inf(1)
		case "-INF":
			return math.Inf(-1)
		case "NAN":
			return math.NaN()
		}
	}
	if n, err := json.Number(raw).Int64(); err == nil {
		return n
	}
	n, _ := json.Number(raw).Float64()
	return n
}

func TestSelectorConformance(t *testing.T) {
	root := testfixture.ConformanceDir(t)
	type row struct {
		Line, Locale, Expected string
		Number                 json.RawMessage
	}
	records(t, filepath.Join(root, "translate", "selector.jsonl"), 3487, func(i int, r row) {
		got, err := translate.Choose(r.Line, fixtureNumber(r.Number), r.Locale)
		if got != r.Expected || err != nil {
			t.Errorf("row %d Choose(%q, %s, %q) = %q, %v; want %q", i, r.Line, r.Number, r.Locale, got, err, r.Expected)
		}
	})
}

func TestTranslatorConformance(t *testing.T) {
	root := filepath.Join(testfixture.ConformanceDir(t), "translate")
	raw, err := os.ReadFile(filepath.Join(root, "sets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sets map[string]struct{ Locale, Fallback string }
	if err := json.Unmarshal(raw, &sets); err != nil {
		t.Fatal(err)
	}
	translators := make(map[string]*translate.Translator)
	for k, s := range sets {
		tr, err := translate.LoadDir(filepath.Join(root, "lang", k), s.Locale, s.Fallback)
		if err != nil {
			t.Fatal(err)
		}
		if tr.Locale() != s.Locale || tr.Fallback() != s.Fallback {
			t.Fatalf("set %s: got wrong locale or fallback", k)
		}
		translators[k] = tr
	}
	type row struct {
		Set, Op, Key, Locale      string
		Number, Replace, Expected json.RawMessage
	}
	records(t, filepath.Join(root, "translator.jsonl"), 1036, func(i int, r row) {
		tr := translators[r.Set]
		if tr == nil {
			t.Fatalf("row %d: unknown set %q", i, r.Set)
		}
		pairs := orderedPairs(t, r.Replace)
		ctx := context.Background()
		var got any
		var err error
		switch r.Op {
		case "get":
			got, err = tr.Get(ctx, r.Key, pairs, r.Locale)
		case "choice":
			got, err = tr.Choice(ctx, r.Key, fixtureNumber(r.Number), pairs, r.Locale)
		case "has":
			got, err = tr.Has(ctx, r.Key, r.Locale)
		case "has_for_locale":
			got, err = tr.HasForLocale(ctx, r.Key, r.Locale)
		default:
			t.Fatalf("row %d: unknown operation %q", i, r.Op)
		}
		var want any
		if e := json.Unmarshal(r.Expected, &want); e != nil {
			t.Fatal(e)
		}
		if got != want || err != nil {
			t.Errorf("row %d %s/%s(%q, %q) = %#v, %v; want %#v", i, r.Set, r.Op, r.Key, r.Locale, got, err, want)
		}
	})
}

func orderedPairs(t *testing.T, raw json.RawMessage) []translate.Replacement {
	t.Helper()
	if len(raw) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		t.Fatalf("invalid replacement dict %s", raw)
	}
	var pairs []translate.Replacement
	for d.More() {
		k, err := d.Token()
		if err != nil {
			t.Fatal(err)
		}
		var v string
		if err := d.Decode(&v); err != nil {
			t.Fatal(err)
		}
		pairs = append(pairs, translate.Replacement{Key: k.(string), Value: v})
	}
	return pairs
}
