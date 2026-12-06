package main

import (
	"bytes"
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
	base := report{Cases: []outcome{{ID: "existing"}}, Deferred: []string{"new", "still-deferred"}}
	head := report{Cases: []outcome{{ID: "existing"}, {ID: "new"}}, Deferred: []string{"still-deferred"}}
	var out bytes.Buffer
	if err := compareReports(&out, base, head, nil); err != nil {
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
		{Cases: []outcome{{ID: "existing"}, {ID: "extra"}, {ID: "new"}}, Deferred: head.Deferred},
		{Cases: []outcome{{ID: "existing"}, {ID: "new"}}, Deferred: []string{"new", "still-deferred"}},
	} {
		if err := compareReports(&out, base, invalid, nil); err == nil {
			t.Errorf("accepted mismatched report %+v", invalid)
		}
	}
}
