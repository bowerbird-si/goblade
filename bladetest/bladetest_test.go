package bladetest

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bowerbird-si/goblade"
	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestRecordHTTPResponse(t *testing.T) {
	t.Parallel()
	var recorder Recorder
	type post struct{ Title string }
	type exchange struct {
		response *web.Response
		data     map[string]any
	}
	const requests = 16
	var exchanges sync.Map
	app, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_BASE_PATH": t.TempDir(), "SESSION_DRIVER": "memory", "APP_URL": "https://example.test",
		}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Packages: []laravel.Package{blade.Package(blade.WithExtensions(
			goblade.WithLoader(goblade.MemoryLoader(map[string]string{
				"posts": `<header>outside</header>@fragment('results')<p data-internal="secret">{{ post.Title }}</p><em>End</em>@endfragment`,
			})),
		))},
		Routes: laravel.Routes{Bare: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/posts/{slug}", func(r *web.Request) *web.Response {
				slug := r.PathValue("slug")
				r = r.WithContext(recorder.Context(r.Context()))
				data := map[string]any{"post": &post{Title: slug + " & title"}, "ids": []int{1, 2}, "meta": map[string]any{"empty": nil}}
				res := blade.View(r, "posts", data).With("count", 2).WithFragment("results").ToResponse()
				exchanges.Store(slug, exchange{res, data})
				return res
			})
			rt.Get("/plain", func(r *web.Request) *web.Response {
				res := web.HTML("plain")
				exchanges.Store("plain", exchange{response: res})
				return res
			})
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})

	for i := range requests {
		slug := fmt.Sprintf("post-%02d", i)
		t.Run(slug, func(t *testing.T) {
			t.Parallel()
			w := httptest.NewRecorder()
			app.ServeHTTP(w, httptest.NewRequest("GET", "https://example.test/posts/"+slug, nil))
			if w.Code != 200 {
				t.Fatalf("HTTP %d", w.Code)
			}
			item, _ := exchanges.Load(slug)
			x := item.(exchange)
			view, ok := recorder.View(x.response)
			if !ok || view.Output != w.Body.String() {
				t.Fatalf("response capture=%+v, %v", view, ok)
			}
			x.data["post"].(*post).Title = "changed"
			x.data["ids"].([]int)[0] = 99
			view.Data["post"].(map[string]any)["Title"] = "also changed"
			x.response.Body[0] = '!'
			Assert(t, &recorder, x.response).
				AssertViewIs("posts").
				AssertViewHas("post.Title", slug+" & title").
				AssertViewHasAll(map[string]any{"ids.0": 1, "count": 2, "meta.empty": nil}).
				AssertViewMissing("post.missing").
				AssertSee("secret").
				AssertSeeInOrder(slug+" & title", "End").
				AssertDontSee("outside").
				AssertSeeText(slug + " & title").
				AssertDontSeeText("secret").
				AssertFragment("results")

			copy := *x.response
			for _, other := range []*web.Response{&copy, web.HTML(w.Body.String()), nil} {
				if _, ok := recorder.View(other); ok {
					t.Fatal("capture leaked to another response")
				}
			}
		})
	}

	plain := httptest.NewRecorder()
	app.ServeHTTP(plain, httptest.NewRequest("GET", "https://example.test/plain", nil))
	item, handled := exchanges.Load("plain")
	if !handled {
		t.Fatalf("plain handler did not run (HTTP %d)", plain.Code)
	}
	if _, ok := recorder.View(item.(exchange).response); ok {
		t.Fatal("captured a non-Blade response")
	}
}

func TestRecordingLimits(t *testing.T) {
	t.Parallel()
	var recorder Recorder
	res := web.HTML("")
	cyclic := map[string]any{}
	cyclic["loop"] = cyclic
	recorder.record(res, strings.Repeat("a", maxLabel+1), strings.Repeat("f", maxLabel+1), true, cyclic, strings.Repeat("o", maxOutput+1))
	got, ok := recorder.View(res)
	if !ok || !got.DataTruncated || got.Data != nil || !got.NameTruncated || !got.FragmentTruncated ||
		!got.OutputTruncated || len(got.Output) != maxOutput {
		t.Fatal("snapshot did not enforce limits")
	}
	for i := 0; i < maxRecords; i++ {
		recorder.record(web.HTML(""), "x", "", false, nil, "")
	}
	if _, ok := recorder.View(res); ok || len(recorder.entries) != maxRecords {
		t.Fatal("recorder did not evict by capacity")
	}

	for _, v := range []any{strings.Repeat("x", maxDataBytes+1), make([]int, maxDataNodes+1)} {
		if got, truncated := snapshot(map[string]any{"big": v}); !truncated || got != nil {
			t.Fatal("retained oversized view input")
		}
	}
}

func TestAssertionsFailForWrongAndIncompleteData(t *testing.T) {
	t.Parallel()
	var recorder Recorder
	res := web.HTML("")
	recorder.record(res, "test", "fragment", true, map[string]any{"title": "observed"}, "<b>one</b> two")
	var errors countFailures
	Assert(&errors, &recorder, res).AssertViewIs("other").AssertViewHas("title", "other").
		AssertViewMissing("title").AssertSee("three").AssertSeeInOrder("two", "one").
		AssertDontSee("two").AssertSeeText("missing").AssertDontSeeText("two").AssertFragment("wrong")
	Assert(&errors, &recorder, web.HTML("")).AssertViewIs("other")
	if errors != 10 {
		t.Fatalf("got %d failures, want 10", errors)
	}
}

type countFailures int

func (*countFailures) Helper()                 {}
func (f *countFailures) Errorf(string, ...any) { *f++ }
