package conformance

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/check"
	"github.com/bowerbird-si/goblade/internal/migrate"
	"github.com/bowerbird-si/goblade/internal/testfixture"
)

func TestMigrationRoundTrip(t *testing.T) {
	root := testfixture.Path(t, "../../oxblade/conformance", "cases")
	cases := discoverCases(t, root)
	exceptions := readManifest(t, "divergences.toml")
	var total, clean, pending, matched, checked, external int
	t.Cleanup(func() {
		t.Logf("migration: total=%d clean=%d pending=%d byte-matched=%d check-passed=%d external/diverged=%d", total, clean, pending, matched, checked, external)
	})
	for id, c := range sortedCases(cases) {
		total++
		views := map[string]string{}
		marks := 0
		for _, rel := range sortedKeys(c.sources) {
			source := strings.TrimSuffix(rel, ".blade.html") + ".blade.php"
			result, err := migrate.Template(source, string(readFile(t, filepath.Join(c.dir, source))), migrate.Config{})
			if err != nil {
				t.Errorf("%s %s: %v", id, source, err)
				continue
			}
			marks += result.Report.Pending
			views[c.sources[rel]] = result.Template
		}
		if marks > 0 {
			pending++
			continue
		}
		clean++
		setup := readSetup(t, c.dir)
		if exceptions[id].status != "" || laravelCase(id) || setup.Register != "" || setup.ExpectedError != "" {
			external++
			continue
		}
		// The standalone checker does not exercise a Laravel translation catalogue.
		if setup.translator != nil {
			external++
			continue
		}
		data := readData(t, c, setup)
		want := string(readFile(t, filepath.Join(c.dir, "expected.html")))
		got, err := renderFixture(views, data, setup)
		if err != nil || got != want {
			if got != want {
				start := commonPrefix(got, want)
				t.Errorf("%s: render %v: got %q want %q; template %q", id, err, got[max(0, start-10):min(len(got), start+60)], want[max(0, start-10):min(len(want), start+60)], views["template"])
			} else {
				t.Errorf("%s: render %v", id, err)
			}
		} else {
			matched++
		}
		r, err := check.Check(context.Background(), check.Config{Sources: views, Directives: map[string]string{"money": "", "fixtureRow": "", "weekend": "endweekend", "elseweekend": "", "unlessweekend": "endweekend"}, Components: map[string]string{"alert": "", "wp10-icon": "", "wp10-inline": "", "wp10-closure": "",
			"fixture::chip": "packages.chip", "fixture::group": "packages.group.index"}})
		if err != nil {
			t.Errorf("%s: check: %v", id, err)
			continue
		}
		bad := false
		for _, d := range r.Diagnostics {
			if d.Outcome == check.OutcomeInvalid {
				t.Errorf("%s: check %s %s %s", id, d.View, d.Code, d.Message)
				bad = true
			}
		}
		if !bad {
			checked++
		}
	}
	if total != 1015 {
		t.Errorf("want 1015 PHP templates, got %d", total)
	}
	const minClean, minVerified = 875, 735
	if clean < minClean || matched < minVerified || checked < minVerified {
		t.Errorf("migration coverage regressed: clean %d (min %d), matched %d and checked %d (min %d)", clean, minClean, matched, checked, minVerified)
	}
}
