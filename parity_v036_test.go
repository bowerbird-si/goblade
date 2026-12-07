package goblade_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/translate"
)

func TestCommentStrippingBeforeTagsAndDirectives(t *testing.T) {
	t.Parallel()
	views := goblade.MemoryLoader(map[string]string{
		"components.ab": `<span>{{ title }}</span>`,
		"page": strings.Join([]string{
			`x{{-- hidden --}}@csrf`,
			`@i{{-- hidden --}}f(true)YES @end{{-- hidden --}}if`,
			`@{{-- hidden --}}@csrf`,
			`@@i{{-- hidden --}}f (true)`,
			`@{{-- hidden --}}{{ 1 }}`,
			`<x-{{--name--}}ab title="x@if" />`,
			`@verbatim{{-- kept --}}@endverbatim`,
		}, "\n"),
	})
	engine := goblade.New(
		goblade.WithLoader(views),
		goblade.WithEchoSourceTransform(func(expr string) (string, error) {
			if strings.TrimSpace(expr) == "1" {
				return "999", nil
			}
			return expr, nil
		}),
	)
	got, err := engine.Render("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`x@csrf`,
		`YES @csrf`,
		`@if(true)`,
		`{{ 1 }}`,
		`<span>x@if</span>{{-- kept --}}`,
	}, "\n")
	if got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestTranslationGroupAndNestedMapsPreserveOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for rel, content := range map[string]string{
		"nl/editor.json":   `{"title":"Bewerker :name","save":"Opslaan"}`,
		"en/editor.json":   `{"nested":{"b":"EN B :NAME","a":"EN A :name"}}`,
		"en/settings.json": `{"language_select":{"nl":"Dutch (:code)","en":"English (:Code)","fr":"French (:CODE)"},"list":["zero :name","one :Name"]}`,
	} {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tr, err := translate.LoadDir(dir, "nl", "en")
	if err != nil {
		t.Fatal(err)
	}
	engine := goblade.New(
		goblade.WithTranslator(tr),
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{
			"page": strings.Join([]string{
				`@foreach(k, v in trans('editor', {name: 'ada'})){{ k }}={{ v }};@endforeach`,
				`@foreach(k, v in __('editor.nested', {name: 'ada'}, 'en')){{ k }}={{ v }};@endforeach`,
				`@foreach(k, v in trans('settings.language_select', {code: 'iso'})){{ k }}={{ v }};@endforeach`,
				`@foreach(i, v in trans('settings.list', {name: 'ada'})){{ i }}={{ v }};@endforeach`,
				`{{ trans('settings.missing :name', {name: 'ada'}) }}`,
			}, "|"),
		})),
	)
	got, err := engine.Render("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "title=Bewerker ada;save=Opslaan;|b=EN B ADA;a=EN A ada;|nl=Dutch (iso);en=English (Iso);fr=French (ISO);|0=zero ada;1=one Ada;|settings.missing ada"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
