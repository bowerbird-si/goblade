package bladetest

import (
	"reflect"
	"strconv"
	"strings"

	"go.laravel.com/web"
	"golang.org/x/net/html"
)

// TestingT is the assertion surface implemented by *testing.T, for example
// bladetest.Assert(t, recorder, response).
type TestingT interface {
	Helper()
	Errorf(string, ...any)
}

// Assertions tests one response without rerendering it.
type Assertions struct {
	t     TestingT
	v     RecordedView
	found bool
}

// Assert starts a chain, for example
// Assert(t, recorder, response).AssertViewIs("home").AssertSee("Welcome").
func Assert(t TestingT, r *Recorder, response *web.Response) *Assertions {
	t.Helper()
	v, ok := r.View(response)
	if !ok {
		t.Errorf("bladetest: no Blade view recorded for this response")
	}
	return &Assertions{t: t, v: v, found: ok}
}

// AssertViewIs checks the logical name, for example AssertViewIs("posts.show").
func (a *Assertions) AssertViewIs(name string) *Assertions {
	a.t.Helper()
	if a.found && (a.v.NameTruncated || a.v.Name != name) {
		a.t.Errorf("bladetest: view name %q, want %q (truncated=%v)", a.v.Name, name, a.v.NameTruncated)
	}
	return a
}

// AssertViewHas checks data by dot path, for example AssertViewHas("posts.0.Title", "Hello").
func (a *Assertions) AssertViewHas(path string, want any) *Assertions {
	a.t.Helper()
	if !a.dataReady() {
		return a
	}
	got, ok := lookup(a.v.Data, path)
	norm, truncated := snapshot(map[string]any{"want": want})
	if !ok {
		a.t.Errorf("bladetest: view has no value at %q", path)
	} else if truncated || !reflect.DeepEqual(got, norm["want"]) {
		a.t.Errorf("bladetest: view value at %q does not match the expected value", path)
	}
	return a
}

// AssertViewHasAll checks every path, for example AssertViewHasAll(map[string]any{"total": 3}).
func (a *Assertions) AssertViewHasAll(values map[string]any) *Assertions {
	a.t.Helper()
	for path, want := range values {
		a.AssertViewHas(path, want)
	}
	return a
}

// AssertViewMissing checks that a path is absent, for example AssertViewMissing("token").
func (a *Assertions) AssertViewMissing(path string) *Assertions {
	a.t.Helper()
	if !a.dataReady() {
		return a
	}
	if _, ok := lookup(a.v.Data, path); ok {
		a.t.Errorf("bladetest: unexpected view value at %q", path)
	}
	return a
}

func (a *Assertions) dataReady() bool {
	a.t.Helper()
	if a.found && a.v.DataTruncated {
		a.t.Errorf("bladetest: view data exceeded snapshot bounds")
	}
	return a.found && !a.v.DataTruncated
}

func lookup(data map[string]any, path string) (any, bool) {
	var v any = data
	if path == "" {
		return v, true
	}
	for key := range strings.SplitSeq(path, ".") {
		switch val := v.(type) {
		case map[string]any:
			var ok bool
			v, ok = val[key]
			if !ok {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(val) {
				return nil, false
			}
			v = val[i]
		default:
			return nil, false
		}
	}
	return v, true
}

var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")
var escapeGo = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;", "+", "&#43;")

func matchEnd(body, text string) int {
	end := -1
	for _, form := range []string{text, escape.Replace(text), escapeGo.Replace(text)} {
		if i := strings.Index(body, form); i >= 0 && (end < 0 || i+len(form) < end) {
			end = i + len(form)
		}
	}
	return end
}

func (a *Assertions) outputReady() bool {
	a.t.Helper()
	if a.found && a.v.OutputTruncated {
		a.t.Errorf("bladetest: rendered output exceeded snapshot bounds")
	}
	return a.found && !a.v.OutputTruncated
}

// AssertSee checks literal or escaped output, for example AssertSee("A & B").
func (a *Assertions) AssertSee(text string) *Assertions {
	a.t.Helper()
	return a.AssertSeeInOrder(text)
}

// AssertSeeInOrder checks consecutive matches, for example AssertSeeInOrder("First", "Second").
func (a *Assertions) AssertSeeInOrder(texts ...string) *Assertions {
	a.t.Helper()
	if !a.outputReady() {
		return a
	}
	rest := a.v.Output
	for _, text := range texts {
		end := matchEnd(rest, text)
		if end < 0 {
			a.t.Errorf("bladetest: output does not contain %q in order", text)
			break
		}
		rest = rest[end:]
	}
	return a
}

// AssertDontSee rejects literal or escaped output, for example AssertDontSee("Internal").
func (a *Assertions) AssertDontSee(text string) *Assertions {
	a.t.Helper()
	if a.outputReady() && matchEnd(a.v.Output, text) >= 0 {
		a.t.Errorf("bladetest: output contains %q", text)
	}
	return a
}

func textContent(markup string) string {
	var out strings.Builder
	tok := html.NewTokenizer(strings.NewReader(markup))
	ignored := ""
	for kind := tok.Next(); kind != html.ErrorToken; kind = tok.Next() {
		switch kind {
		case html.StartTagToken:
			name, _ := tok.TagName()
			if string(name) == "script" || string(name) == "style" {
				ignored = string(name)
			}
		case html.EndTagToken:
			name, _ := tok.TagName()
			if string(name) == ignored {
				ignored = ""
			}
		case html.TextToken:
			if ignored == "" {
				out.Write(tok.Text())
			}
		}
	}
	return out.String()
}

// AssertSeeText checks visible text after stripping tags and decoding entities,
// for example AssertSeeText("Tom & Jerry").
func (a *Assertions) AssertSeeText(text string) *Assertions {
	a.t.Helper()
	if a.outputReady() && !strings.Contains(textContent(a.v.Output), text) {
		a.t.Errorf("bladetest: visible text does not contain %q", text)
	}
	return a
}

// AssertDontSeeText rejects visible text, for example AssertDontSeeText("Draft").
func (a *Assertions) AssertDontSeeText(text string) *Assertions {
	a.t.Helper()
	if a.outputReady() && strings.Contains(textContent(a.v.Output), text) {
		a.t.Errorf("bladetest: visible text contains %q", text)
	}
	return a
}

// AssertFragment checks the selection requested by ViewResponse.WithFragment,
// for example AssertFragment("results"). Missing captures use Blade's full-view fallback.
func (a *Assertions) AssertFragment(name string) *Assertions {
	a.t.Helper()
	if a.found && (!a.v.FragmentSelected || a.v.FragmentTruncated || a.v.Fragment != name) {
		a.t.Errorf("bladetest: expected selection of fragment %q, got %q (selected=%v)", name, a.v.Fragment, a.v.FragmentSelected)
	}
	return a
}
