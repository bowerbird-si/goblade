//go:build goblade_no_format

package goblade_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/translate"
)

const formatBridgeEnabled = false

func TestNoFormatBuildTag(t *testing.T) {
	t.Parallel()

	tr, err := translate.New("en", "en", translate.MemoryLoader{
		"en.json": map[string]any{"hello :name": "Hello :Name"},
	})
	if err != nil {
		t.Fatal(err)
	}

	engine := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{
			"core": strings.Join([]string{
				`<p>{{ title }}</p>`,
				`<p>{{ collect(items).count() }}:{{ arr.first(items) }}</p>`,
				`<p>{{ js(tag) }}|@json(nums)</p>`,
				`<p>{{ isset(str) ? 'yes' : 'no' }}:{{ isset(js.from) ? 'yes' : 'no' }}</p>`,
				`<p>{{ __('hello :name', {'name': 'world'}) }}</p>`,
				`<p>{{ trans_choice('{0} none|{1} one|[2,*] :count items', 3) }}</p>`,
			}, "\n"),
			"shadow":     `{{ str }}`,
			"use-str":    `{{ str.upper('hi') }}`,
			"use-php":    `{{ php.strlen('hi') }}`,
			"use-number": `{{ number.format(1000) }}`,
			"use-carbon": `{{ carbon.now() }}`,
			"use-js-ns":  `{{ js.from('hi') }}`,
			"alias-str":  `@use('str'){{ str.upper('hi') }}`,
			"alias-js":   `@use('js'){{ js.from('hi') }}`,
		})),
		goblade.WithTranslator(tr),
	)

	out, err := engine.Render("core", map[string]any{
		"title": "Zero-Dep Core",
		"items": []string{"alpha", "beta"},
		"tag":   "ok",
		"nums":  []int{1, 2},
	})
	if err != nil {
		t.Fatalf("core render failed under goblade_no_format: %v", err)
	}
	want := strings.Join([]string{
		`<p>Zero-Dep Core</p>`,
		`<p>2:alpha</p>`,
		`<p>&#039;ok&#039;|[1,2]</p>`,
		`<p>no:no</p>`,
		`<p>Hello World</p>`,
		`<p>3 items</p>`,
	}, "\n")
	if out != want {
		t.Fatalf("core output mismatch:\ngot:\n%s\nwant:\n%s", out, want)
	}

	// User template variables named str/php/number/carbon/js still shadow cleanly.
	if got, err := engine.Render("shadow", map[string]any{"str": "value"}); err != nil || got != "value" {
		t.Fatalf("shadow render = (%q, %v), want (%q, nil)", got, err, "value")
	}

	// Disabled built-in namespaces return a clear error.
	for _, view := range []string{"use-str", "use-php", "use-number", "use-carbon", "use-js-ns", "alias-str", "alias-js"} {
		_, err := engine.Render(view, nil)
		if !errors.Is(err, goblade.ErrType) || !strings.Contains(err.Error(), "goblade_no_format") {
			t.Fatalf("%s: expected ErrType mentioning goblade_no_format, got %v", view, err)
		}
	}

	// Explicit WithShare overrides still work under goblade_no_format.
	custom := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"custom-str": `{{ str.upper('hi') }}`})),
		goblade.WithShare("str", map[string]any{
			"upper": strings.ToUpper,
		}),
	)
	if got, err := custom.Render("custom-str", nil); err != nil || got != "HI" {
		t.Fatalf("custom namespace = (%q, %v), want (%q, nil)", got, err, "HI")
	}
}
