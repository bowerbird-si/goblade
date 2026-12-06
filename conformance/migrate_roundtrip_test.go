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
	var total, clean, pending, matched, errorMatched, checked, expectedDiagnostics, renderExcluded int
	t.Cleanup(func() {
		t.Logf("migration: total=%d clean=%d pending=%d byte-matched=%d error-matched=%d check-passed=%d check-expected-diagnostic=%d render-excluded=%d", total, clean, pending, matched, errorMatched, checked, expectedDiagnostics, renderExcluded)
	})
	directives := map[string]string{
		"money": "", "fixtureRow": "", "pair": "", "badge": "",
		"weekend": "endweekend", "elseweekend": "", "unlessweekend": "endweekend",
	}
	renderOnlyExclusions := map[string]string{
		"compiler/method-field-uses-oracle-bytes": "PHP @method accepts an already escaped argument, whereas Goblade escapes the argument itself",
		"extensions/source-hooks":                 "the fixture's source hook masks PHP code in Laravel; migrating that code to @let changes what the hook can see",
	}
	for id, c := range sortedCases(cases) {
		total++
		views := map[string]string{}
		marks := 0
		for _, rel := range sortedKeys(c.sources) {
			source := strings.TrimSuffix(rel, ".blade.html") + ".blade.php"
			result, err := migrate.Template(source, string(readFile(t, filepath.Join(c.dir, source))), migrate.Config{Extensions: directives})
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
		if reason, ok := renderOnlyExclusions[id]; ok {
			renderExcluded++
			t.Logf("%s: Laravel render comparison excluded: %s", id, reason)
		} else if exception, ok := exceptions[id]; ok {
			renderExcluded++
			t.Logf("%s: Laravel render comparison excluded: %s", id, exception.reason)
		} else {
			data := readData(t, c, setup)
			want := string(readFile(t, filepath.Join(c.dir, "expected.html")))
			var got string
			var err error
			if laravelCase(id) {
				got, err = renderLaravelFixture(t, c, views, data, setup)
			} else {
				got, err = renderFixture(views, data, setup)
			}
			switch {
			case setup.ExpectedError != "":
				if want != "" || got != "" || errorClass(err) != setup.ExpectedError {
					t.Errorf("%s: expected %s with no output, got %q and %s (%v)", id, setup.ExpectedError, got, errorClass(err), err)
				} else {
					errorMatched++
				}
			case got != want:
				start := commonPrefix(got, want)
				t.Errorf("%s: render %v: got %q want %q; template %q", id, err, got[max(0, start-10):min(len(got), start+60)], want[max(0, start-10):min(len(want), start+60)], views["template"])
			case err != nil:
				t.Errorf("%s: render %v", id, err)
			default:
				matched++
			}
		}

		r, err := check.Check(context.Background(), check.Config{Sources: views, Laravel: laravelCase(id), Directives: directives, Components: map[string]string{"alert": "", "wp10-icon": "", "wp10-inline": "", "wp10-closure": "",
			"fixture::chip": "packages.chip", "fixture::group": "packages.group.index"}})
		if err != nil {
			t.Errorf("%s: check: %v", id, err)
			continue
		}
		var invalid []check.Diagnostic
		for _, d := range r.Diagnostics {
			if d.Outcome == check.OutcomeInvalid {
				invalid = append(invalid, d)
			}
		}
		switch {
		case len(invalid) == 0:
			checked++
		case id == "directives/expected-missing-view" && len(invalid) == 1 && invalid[0].Code == "unknown-view":
			expectedDiagnostics++
		default:
			for _, d := range invalid {
				t.Errorf("%s: check %s %s %s", id, d.View, d.Code, d.Message)
			}
		}
	}
	if total != 1015 {
		t.Errorf("want 1015 PHP templates, got %d", total)
	}
	if clean+pending != total || matched+errorMatched+renderExcluded != clean || checked+expectedDiagnostics != clean {
		t.Errorf("incomplete coverage: clean=%d pending=%d, renders=%d+%d+%d, checks=%d+%d",
			clean, pending, matched, errorMatched, renderExcluded, checked, expectedDiagnostics)
	}
	if clean < 878 || matched < 868 || errorMatched < 5 || checked < 877 || renderExcluded > 5 {
		t.Errorf("migration coverage regressed: clean=%d (min 878), byte-matched=%d (min 868), error-matched=%d (min 5), checked=%d (min 877), exclusions=%d (max 5)",
			clean, matched, errorMatched, checked, renderExcluded)
	}
}
