package main

import (
	"bytes"
	"testing"
)

func TestBuildUserMethods(t *testing.T) {
	d := newBuildTest(t)
	d.write("models/models.go", `package models

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type Currency string
type Cents int64

type ctxKey struct{}

func WithLocale(ctx context.Context, loc string) context.Context {
	return context.WithValue(ctx, ctxKey{}, loc)
}

type Greeter interface {
	Greet() string
}

type Profile struct {
	Handle string
}

func (p *Profile) DisplayName() string {
	return "@" + p.Handle
}

type User struct {
	First, Last string
	Bio         *Profile
	Label       string
	Calls       int
}

func (u User) FullName() string {
	return u.First + " " + u.Last
}

func (u *User) PtrBadge(prefix string) string {
	return prefix + ":" + u.First
}

func (u *User) Greeting(ctx context.Context, salutation string) string {
	loc, _ := ctx.Value(ctxKey{}).(string)
	if loc == "" {
		loc = "en"
	}
	return fmt.Sprintf("%s %s (%s)", salutation, u.First, loc)
}

func (u *User) FormatAmount(amount Cents, cur Currency) string {
	return fmt.Sprintf("%s %d.%02d", cur, amount/100, amount%100)
}

func (u *User) Join(sep string, parts ...string) string {
	return u.First + ":" + strings.Join(parts, sep)
}

func (u *User) Profile() *Profile {
	u.Calls++
	return u.Bio
}

func (u *User) MayFail(fail bool) (string, error) {
	if fail {
		return "", errors.New("boom")
	}
	return "ok:" + u.First, nil
}

func (u *User) Explode() string {
	panic("kaboom")
}

func (u *User) Greet() string {
	return "hi " + u.First
}

func (u *User) HasBio() bool {
	return u.Bio != nil
}

func FormatPrice(cents int64) string {
	return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
}
`)

	d.write("app/render.go", `package app

import (
	"github.com/bowerbird-si/goblade"
	"example.test/app/models"
)

func NewAppEngine(loader goblade.Loader) *goblade.Engine {
	return goblade.New(
		goblade.WithLoader(loader),
		goblade.WithShare("sharedPrice", models.FormatPrice),
		goblade.WithShare("siteProfile", &models.Profile{Handle: "goblade"}),
	)
}

func RenderAll(e *goblade.Engine, u *models.User, uv models.User, users []models.User, g models.Greeter) {
	_, _ = e.Render("methods", map[string]any{
		"user":        u,
		"userVal":     uv,
		"greeter":     g,
		"formatPrice": models.FormatPrice,
		"fail":        false,
	})
	_, _ = e.Render("foreach_methods", map[string]any{
		"users": users,
	})
	_, _ = e.Render("optional_methods", map[string]any{
		"user": u,
	})
	_, _ = e.Render("chain_nil", map[string]any{
		"user": u,
	})
	_, _ = e.Render("panic_method", map[string]any{
		"user": u,
	})
	_, _ = e.Render("shared_methods", nil)
}
`)

	d.write("resources/blade/methods.blade.html",
		`{{ user.FullName() }}|{{ user.PtrBadge('VIP') }}|{{ user.Greeting('Hello') }}|{{ user.FormatAmount(1250, 'EUR') }}|{{ user.Join('-', 'a', 'b') }}|{{ user.Profile().DisplayName() }}|{{ user.Profile().Handle }}|{{ user.Bio.DisplayName() }}|{{ user.Label }}|{{ userVal.FullName() }}|{{ greeter.Greet() }}|{{ formatPrice(499) }}|{{ user.MayFail(fail) }}|@if(user.HasBio())yes @else no @endif`)

	d.write("resources/blade/foreach_methods.blade.html",
		`@foreach(u in users)[{{ u.FullName() }}/{{ u.PtrBadge('M') }}]@endforeach`)

	d.write("resources/blade/optional_methods.blade.html",
		`[{{ user?.FullName() }}|{{ user?.Profile()?.DisplayName() }}|{{ user?.Bio?.Handle }}]`)

	d.write("resources/blade/chain_nil.blade.html",
		`{{ user.Profile().DisplayName() }}`)

	d.write("resources/blade/panic_method.blade.html",
		`{{ user.Explode() }}`)

	d.write("resources/blade/shared_methods.blade.html",
		`{{ sharedPrice(999) }}|{{ siteProfile.DisplayName() }}`)

	// Verify goblade check passes cleanly on all method templates!
	var checkOut, checkErr bytes.Buffer
	if code := run(t.Context(), []string{"check", "--views", "resources/blade", "--pkg", "./app"}, &checkOut, &checkErr); code != 0 {
		t.Fatalf("goblade check failed (exit %d):\n%s\n%s", code, checkOut.String(), checkErr.String())
	}

	// Build compiled catalog discovering types from ./app!
	d.run(0, "--views", "resources/blade", "--out", "viewsgen", "--types", "./app")
	d.run(0, "--views", "resources/blade", "--out", "viewsgen", "--types", "./app", "--check")

	d.write("methods_integration_test.go", `package app_test

import (
	"context"
	"strings"
	"testing"

	"example.test/app/models"
	"example.test/app/viewsgen"
	"github.com/bowerbird-si/goblade"
)

func TestUserMethodsCompiledParity(t *testing.T) {
	loader := goblade.DirLoader("resources/blade", false)
	sharedOpts := []goblade.Option{
		goblade.WithLoader(loader),
		goblade.WithShare("sharedPrice", models.FormatPrice),
		goblade.WithShare("siteProfile", &models.Profile{Handle: "goblade"}),
	}
	interp := goblade.New(sharedOpts...)
	compiled := goblade.New(append(sharedOpts, viewsgen.Option())...)

	ctx := models.WithLocale(context.Background(), "nl")
	u := &models.User{First: "Ada", Last: "Lovelace", Bio: &models.Profile{Handle: "ada"}, Label: "field-wins"}
	uv := models.User{First: "Grace", Last: "Hopper"}
	data := map[string]any{
		"user":        u,
		"userVal":     uv,
		"greeter":     models.Greeter(u),
		"formatPrice": models.FormatPrice,
		"fail":        false,
	}

	// 1. Main methods template: byte parity + zero FallbackOps!
	want, err := interp.Render("methods", data, goblade.WithContext(ctx))
	if err != nil {
		t.Fatalf("interp methods: %v", err)
	}
	var stats goblade.CompiledStats
	got, err := compiled.Render("methods", data, goblade.WithContext(ctx), goblade.WithCompiledStats(&stats))
	if err != nil {
		t.Fatalf("compiled methods: %v", err)
	}
	if got != want {
		t.Fatalf("methods mismatch:\ngot:  %q\nwant: %q", got, want)
	}
	if !strings.Contains(got, "Ada Lovelace|VIP:Ada|Hello Ada (nl)|EUR 12.50|Ada:a-b|@ada|ada|@ada|field-wins|Grace Hopper|hi Ada|$4.99|ok:Ada|yes") {
		t.Fatalf("unexpected methods output: %q", got)
	}
	if stats.FastOps < 14 || stats.FallbackOps != 0 {
		t.Fatalf("expected all method ops on fast path, got stats: %+v", stats)
	}

	// 2. Method returning error propagates error identically.
	errData := map[string]any{
		"user": u, "userVal": uv, "greeter": models.Greeter(u),
		"formatPrice": models.FormatPrice, "fail": true,
	}
	_, errInterp := interp.Render("methods", errData, goblade.WithContext(ctx))
	_, errComp := compiled.Render("methods", errData, goblade.WithContext(ctx))
	if errInterp == nil || errComp == nil || !strings.Contains(errComp.Error(), "boom") {
		t.Fatalf("expected boom error, got interp=%v compiled=%v", errInterp, errComp)
	}

	// 3. @foreach auto-inferred slice elements (including pointer-receiver method on addressable []User!).
	users := []models.User{
		{First: "Ada", Last: "Lovelace"},
		{First: "Alan", Last: "Turing"},
	}
	wantLoop, err := interp.Render("foreach_methods", map[string]any{"users": users})
	if err != nil {
		t.Fatalf("interp foreach_methods: %v", err)
	}
	var loopStats goblade.CompiledStats
	gotLoop, err := compiled.Render("foreach_methods", map[string]any{"users": users}, goblade.WithCompiledStats(&loopStats))
	if err != nil {
		t.Fatalf("compiled foreach_methods: %v", err)
	}
	if gotLoop != wantLoop || gotLoop != "[Ada Lovelace/M:Ada][Alan Turing/M:Alan]" {
		t.Fatalf("foreach_methods mismatch: got %q want %q", gotLoop, wantLoop)
	}
	// Only the outer foreach iterable expression uses FallbackOps (1); all 4 method calls must be FastOps!
	if loopStats.FastOps < 4 || loopStats.FallbackOps != 1 {
		t.Fatalf("expected foreach method calls on fast path, got stats: %+v", loopStats)
	}

	// 4. Optional navigation ?. with non-nil, nil Bio, and nil User.
	for _, tc := range []struct {
		name string
		user *models.User
		want string
	}{
		{"full", u, "[Ada Lovelace|@ada|ada]"},
		{"nil-bio", &models.User{First: "Ada", Last: "Lovelace"}, "[Ada Lovelace||]"},
		{"nil-user", nil, "[||]"},
	} {
		var optStats goblade.CompiledStats
		w, err := interp.Render("optional_methods", map[string]any{"user": tc.user})
		if err != nil {
			t.Fatalf("interp optional %s: %v", tc.name, err)
		}
		g, err := compiled.Render("optional_methods", map[string]any{"user": tc.user}, goblade.WithCompiledStats(&optStats))
		if err != nil {
			t.Fatalf("compiled optional %s: %v", tc.name, err)
		}
		if g != w || g != tc.want {
			t.Fatalf("optional %s: got %q interp %q want %q", tc.name, g, w, tc.want)
		}
		if optStats.FallbackOps != 0 {
			t.Fatalf("optional %s fell back: %+v", tc.name, optStats)
		}
	}

	// 5. Chained nil error MUST NOT invoke Profile() twice!
	nilBioUser := &models.User{First: "Ada", Last: "Lovelace", Bio: nil}
	_, err = compiled.Render("chain_nil", map[string]any{"user": nilBioUser})
	if err == nil {
		t.Fatal("expected error for nil Profile().DisplayName()")
	}
	if nilBioUser.Calls != 1 {
		t.Fatalf("Profile() called %d times on chained nil error, want 1", nilBioUser.Calls)
	}

	// 6. Panic inside direct Go method call is recovered cleanly.
	_, err = compiled.Render("panic_method", map[string]any{"user": u})
	if err == nil {
		t.Fatal("expected recovered error for panicking method")
	}

	// 7. Nil interface and typed-nil interface safely produce errors without panicking.
	for _, gVal := range []any{nil, models.Greeter((*models.User)(nil))} {
		_, e1 := interp.Render("methods", map[string]any{
			"user": u, "userVal": uv, "greeter": gVal, "formatPrice": models.FormatPrice, "fail": false,
		}, goblade.WithContext(ctx))
		_, e2 := compiled.Render("methods", map[string]any{
			"user": u, "userVal": uv, "greeter": gVal, "formatPrice": models.FormatPrice, "fail": false,
		}, goblade.WithContext(ctx))
		if e1 == nil || e2 == nil {
			t.Fatalf("expected error for nil/typed-nil greeter %T: interp=%v compiled=%v", gVal, e1, e2)
		}
	}

	// 8. Engine-level WithShare function and user object lowered on fast path.
	var sharedStats goblade.CompiledStats
	wantShared, err := interp.Render("shared_methods", nil)
	if err != nil {
		t.Fatalf("interp shared_methods: %v", err)
	}
	gotShared, err := compiled.Render("shared_methods", nil, goblade.WithCompiledStats(&sharedStats))
	if err != nil {
		t.Fatalf("compiled shared_methods: %v", err)
	}
	if gotShared != wantShared || gotShared != "$9.99|@goblade" {
		t.Fatalf("shared_methods mismatch: got %q want %q", gotShared, wantShared)
	}
	if sharedStats.FastOps < 2 || sharedStats.FallbackOps != 0 {
		t.Fatalf("expected shared methods on fast path, got stats: %+v", sharedStats)
	}
}
`)

	d.goRun(true, "test", "-v", ".")
}
