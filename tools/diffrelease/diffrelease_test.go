package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	base := []outcome{
		{ID: "core/bytes", Bytes: []byte{'a', 0xff, 'b'}},
		{ID: "core/class", Class: "ParseError"},
		{ID: "core/same", Bytes: []byte("unchanged")},
	}
	head := []outcome{
		{ID: "core/bytes", Bytes: []byte{'a', 0xfe, 'b'}},
		{ID: "core/class", Class: "RenderError"},
		{ID: "core/same", Bytes: []byte("unchanged")},
	}
	for _, tt := range []struct {
		name    string
		allowed map[string]bool
		fail    bool
		want    []string
	}{
		{"unlisted differences", nil, true, []string{
			`unexpected core/bytes: byte 1 base="\xffb" (3 bytes) head="\xfeb" (3 bytes)`,
			`unexpected core/class: error class base="ParseError" head="RenderError"`,
			"compared 3 cases (0 deferred): 2 unexpected diffs",
		}},
		{"unused entries", map[string]bool{"core/bytes": true, "core/class": true, "core/same": true, "core/absent": true}, true,
			[]string{"unused allow entry core/absent", "unused allow entry core/same", "0 unexpected diffs, 2 allowed diffs, 2 unused allow entries"}},
		{"only exact changes", map[string]bool{"core/bytes": true, "core/class": true}, false,
			[]string{"0 unexpected diffs, 2 allowed diffs, 0 unused allow entries"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := compare(&out, base, head, tt.allowed, 0)
			if (err != nil) != tt.fail {
				t.Fatalf("compare returned %v, output:\n%s", err, &out)
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("missing %q in:\n%s", want, &out)
				}
			}
		})
	}
}

func TestCompareRejectsMissingOrMisalignedResults(t *testing.T) {
	base := []outcome{{ID: "first"}, {ID: "second"}}
	for _, head := range [][]outcome{nil, {{ID: "first"}}, {{ID: "first"}, {ID: "third"}}} {
		var out bytes.Buffer
		if err := compare(&out, base, head, nil, 0); err == nil {
			t.Errorf("accepted misaligned replay %v", head)
		}
	}
}

func TestCompareReportsNewlyEnabled(t *testing.T) {
	oracle := oracleCase(t, "group/new", "ok", "")
	newCase := outcome{ID: "group/new", Bytes: []byte("ok")}
	base := report{Cases: []outcome{{ID: "existing"}}, Deferred: []string{newCase.ID, "still-deferred"}}
	head := report{Cases: []outcome{{ID: "existing"}, newCase}, Deferred: []string{"still-deferred"}}
	var out bytes.Buffer
	if err := compareReports(&out, base, head, nil, oracle); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 newly enabled", "compared 1 cases (1 deferred): 0 unexpected diffs"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, &out)
		}
	}
	for _, invalid := range []report{
		{Cases: head.Cases, Deferred: []string{"existing", "still-deferred"}},
		{Cases: base.Cases, Deferred: head.Deferred},
		{Cases: []outcome{{ID: "existing"}, {ID: "extra"}, newCase}, Deferred: head.Deferred},
		{Cases: head.Cases, Deferred: []string{newCase.ID, "still-deferred"}},
	} {
		if err := compareReports(&out, base, invalid, nil, oracle); err == nil {
			t.Errorf("accepted mismatched report %+v", invalid)
		}
	}
}

func TestCompareReportsRejectsNewlyEnabledOracleMismatches(t *testing.T) {
	const id = "group/new"
	base := report{Cases: []outcome{{ID: "existing"}}, Deferred: []string{id}}
	for _, tt := range []struct {
		name, expected, setup, got, class, wantError string
	}{
		{"wrong bytes", "exact", "", "changed", "", "byte 0"},
		{"unexpected error", "", "{}", "", "RenderError", `error class oracle="" head="RenderError"`},
		{"wrong error class", "", `{"expected_error":"ParseError"}`, "", "RenderError", `error class oracle="ParseError" head="RenderError"`},
		{"expected error", "", `{"expected_error":"ParseError"}`, "", "ParseError", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			oracle := oracleCase(t, id, tt.expected, tt.setup)
			head := report{Cases: []outcome{{ID: "existing"}, {ID: id, Bytes: []byte(tt.got), Class: tt.class}}}
			var out bytes.Buffer
			err := compareReports(&out, base, head, nil, oracle)
			if (err != nil) != (tt.wantError != "") || err != nil && !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("compareReports returned %v, want %q; output:\n%s", err, tt.wantError, &out)
			}
		})
	}
}

func oracleCase(t *testing.T, id, expected, setup string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, filepath.FromSlash(id))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "expected.html"), []byte(expected), 0600); err != nil {
		t.Fatal(err)
	}
	if setup != "" {
		if err := os.WriteFile(filepath.Join(dir, "setup.json"), []byte(setup), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
