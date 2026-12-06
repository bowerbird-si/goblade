package conformance

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsComponentsUsePHPTruthiness(t *testing.T) {
	root := "overlays/examples/n02-a-settings-form-with-components-errors-and-old-input/views/components"
	views := map[string]string{
		"template":               `<x-demo-card :title="value">Card</x-demo-card><x-demo-button :href="value">Button</x-demo-button>`,
		"components.demo-card":   string(readFile(t, filepath.Join(root, "demo-card.blade.html"))),
		"components.demo-button": string(readFile(t, filepath.Join(root, "demo-button.blade.html"))),
	}
	for _, tt := range []struct {
		value string
		truth bool
	}{{"0", false}, {" ", true}} {
		got, err := renderFixture(views, map[string]any{"value": tt.value}, fixtureSetup{})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "<h3>") != tt.truth || strings.Contains(got, "<a ") != tt.truth ||
			strings.Contains(got, "<button ") == tt.truth {
			t.Errorf("truthiness of %q did not render as %t: %s", tt.value, tt.truth, got)
		}
	}
}
