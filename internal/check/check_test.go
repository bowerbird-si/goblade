package check

import (
	"go/types"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/goblade/internal/eval"
)

func diagnostics(r Result, code string) []Diagnostic {
	var out []Diagnostic
	for _, d := range r.Diagnostics {
		if d.Code == code {
			out = append(out, d)
		}
	}
	return out
}

func TestPolicies(t *testing.T) {
	for _, test := range []struct {
		policy           Policy
		failed, reported bool
	}{
		{"", false, true}, {PolicyWarn, false, true}, {PolicyStrict, true, true}, {PolicyIgnore, false, false},
	} {
		t.Run(string(test.policy), func(t *testing.T) {
			cfg := Config{Sources: map[string]string{"root": `@include(target)<x-dynamic-component :component="target" />{{ user.Name }}`},
				Bindings: map[string]map[string]types.Type{"root": {"target": types.Typ[types.String], "user": anyType}}, Policy: test.policy}
			got, err := Check(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != OutcomeDynamic || got.Failed != test.failed {
				t.Fatalf("unexpected result %+v", got)
			}
			if has := slices.ContainsFunc(got.Diagnostics, func(d Diagnostic) bool { return d.Outcome == OutcomeDynamic }); has != test.reported {
				t.Fatalf("dynamic diagnostics reported = %v", has)
			}
			cfg.Sources["root"] += `{{ "a" + 1 }}`
			got, err = Check(t.Context(), cfg)
			if err != nil || !got.Failed || got.Outcome != OutcomeInvalid {
				t.Fatalf("invalid expression must fail under every policy: %+v %v", got, err)
			}
		})
	}
}
func TestSecurityDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		codes     []string
		want      Outcome
	}{
		{"bare URL", `<a href={{ url }}>link</a>`, []string{"unquoted-attribute", "url-dynamic"}, OutcomeInvalid},
		{"bare ordinary", `<div title={{ t }}></div>`, []string{"unquoted-attribute"}, OutcomeInvalid},
		{"single and double quotes", `<a href='/users/{{ t }}' title="{{ t }}">link</a>`, nil, OutcomeValid},
		{"raw string", `{!! t !!}`, []string{"raw-echo"}, OutcomeInvalid},
		{"raw any", `{!! unknown !!}`, []string{"raw-echo"}, OutcomeInvalid},
		{"raw trusted", `{!! html !!}`, nil, OutcomeValid},
		{"raw trusted attribute", `<div title="{!! html !!}"></div>`, []string{"raw-attribute"}, OutcomeInvalid},
		{"trusted escaped attribute", `<div title="{{ html }}"></div>`, []string{"trusted-attribute"}, OutcomeInvalid},
		{"static unsafe URL", `<a href=" JavaScript&#58;open">link</a>`, []string{"url-scheme"}, OutcomeInvalid},
		{"unsafe prefix", `<a href='vbscript:{{ t }}'>link</a>`, []string{"url-scheme"}, OutcomeInvalid},
		{"constant interpolated URL", `<a href="{{ 'javascript:' + 'open' }}">link</a>`, []string{"url-scheme"}, OutcomeInvalid},
		{"constant harmless URL", `<img src="{{ 'https://example.test/x' }}">`, nil, OutcomeValid},
		{"dynamic quoted URL", `<img src="{{ url }}">`, []string{"url-dynamic"}, OutcomeDynamic},
		{"expression delimiters", `<div title="{{ flag ? "a>b" : "'<' haha" }}"></div>`, nil, OutcomeValid},
		{"comment and script markup", `<!-- <a href={{ url }}> --> <script>const text = "<a href={{ url }}>";</script>`, nil, OutcomeValid},
		{"component raw attribute", `<x-box title="{!! html !!}" />`, []string{"raw-attribute"}, OutcomeInvalid},
		{"component bound URL", `<x-box :href="url" />`, []string{"url-dynamic"}, OutcomeDynamic},
		{"component interpolated scheme", `<x-box href="java{{ 'script' }}:open" />`, []string{"url-scheme"}, OutcomeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := types.NewPackage(corePath, "goblade")
			h := types.NewNamed(types.NewTypeName(0, p, "HTML", nil), types.NewStruct(nil, nil), nil)
			views := map[string]string{"root": tc.src}
			if strings.HasPrefix(tc.name, "component ") {
				views["components.box"] = "box"
			}
			r, err := Check(t.Context(), Config{Sources: views, Bindings: map[string]map[string]types.Type{"root": {
				"url": text.t, "t": text.t, "html": h, "unknown": anyType, "flag": boolean.t,
			}}})
			if err != nil {
				t.Fatal(err)
			}
			var codes []string
			for _, d := range r.Diagnostics {
				if d.Outcome != OutcomeValid && d.Code != "expression-dynamic" {
					codes = append(codes, d.Code)
				}
			}
			slices.Sort(codes)
			slices.Sort(tc.codes)
			if r.Outcome != tc.want || !slices.Equal(codes, tc.codes) {
				t.Fatalf("wanted %s %v, got %s %v: %+v", tc.want, tc.codes, r.Outcome, codes, r.Diagnostics)
			}
		})
	}
}
func TestStaticContracts(t *testing.T) {
	for _, tc := range []struct{ name, src, code string }{
		{"ternary incompatible", `{{ true ? "x" : 1 }}`, "branch-type"},
		{"coalescing incompatible", `{{ "x" ?? false }}`, "branch-type"},
		{"dynamic with impossible operand", `{{ unknown + false }}`, "operator"},
		{"constant overflow", `{{ 1000000000000000000000000000000000000000 }}`, "constant"},
		{"unregistered built-in directive", `@vite("app.js")`, "directive-dynamic"},
		{"registered directive", `@paint("color")`, "directive-dynamic"},
		{"opaque component", `<x-widget />`, "component-dynamic"},
		{"registered component missing view", `<x-missing />`, "unknown-component"},
		{"bad Laravel helper arg", `{{ errors.get(false) }}`, "argument"},
		{"bad Laravel helper arity", `{{ csrf_token(1) }}`, "arity"},
		{"valid typed Laravel output", `{{ csrf_token() }} {{ errors.first("name") }} {!! head() !!} {{ route("home") }}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Check(t.Context(), Config{Sources: map[string]string{"root": tc.src}, Laravel: true,
				Bindings:   map[string]map[string]types.Type{"root": {"unknown": anyType}},
				Directives: map[string]string{"paint": ""}, Components: map[string]string{"widget": "", "missing": "undefined-view"}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.code == "" {
				if r.Outcome != OutcomeValid {
					t.Fatalf("unexpected %+v", r)
				}
				return
			}
			if len(diagnostics(r, tc.code)) == 0 {
				t.Fatalf("expected %q in %+v", tc.code, r.Diagnostics)
			}
		})
	}
}

func TestViewTypesAndLimits(t *testing.T) {
	p := model(t)
	r, err := Check(t.Context(), Config{Sources: map[string]string{"root": `{{ display_name }} {{ Score + 1 }}`}, ViewTypes: map[string]types.Type{"root": types.NewPointer(p.Scope().Lookup("Guest").Type())}, Policy: PolicyStrict})
	if err != nil || r.Outcome != OutcomeValid {
		t.Fatalf("struct model not resolved: %+v %v", r, err)
	}
	for _, tc := range []struct {
		name        string
		size, depth int
		code        string
	}{
		{"source", 5, 0, "source-limit"}, {"parse", 0, 2, "parse-limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Check(t.Context(), Config{Sources: map[string]string{"root": `{{ (((1))) }}`}, MaxSourceBytes: tc.size, MaxParseDepth: tc.depth})
			if err != nil || r.Outcome != OutcomeInvalid || len(diagnostics(r, tc.code)) != 1 {
				t.Fatalf("expected %s: %+v %v", tc.code, r, err)
			}
		})
	}
}

func TestFormatterInventory(t *testing.T) {
	actual := eval.NamespacesAt(time.Unix(0, 0))
	if len(actual) == 0 {
		t.Skip("built with goblade_no_format")
	}
	for ns, helpers := range actual {
		for name := range helpers {
			if formatters[ns][name] == nil {
				t.Errorf("%s.%s is missing from checker", ns, name)
			}
		}
	}
	for ns, helpers := range formatters {
		for name := range helpers {
			if actual[ns][name] == nil {
				t.Errorf("%s.%s is missing from renderer", ns, name)
			}
		}
	}
}

func TestTranslationChecks(t *testing.T) {
	for _, tc := range []struct {
		src     string
		outcome Outcome
		code    string
	}{
		{`@lang('Hi :name', {name: 'Guest'}) @choice('one|many', [1, 2]) {{ __('ok') }} {{ trans('ok') }} {{ trans_choice('one|many', 2, nil, nil) }}`, OutcomeValid, ""},
		{`@lang({name: 'Guest'})Hi :name @endlang`, OutcomeValid, ""},
		{`@lang(42)`, OutcomeInvalid, "argument"},
		{`@choice('one', true)`, OutcomeInvalid, "argument"},
		{`{{ trans_choice('one', 'not a number') }}`, OutcomeInvalid, "argument"},
		{`{{ trans('key', false) }}`, OutcomeInvalid, "argument"},
		{`{{ __('key', {}, true) }}`, OutcomeInvalid, "argument"},
		{`{{ trans_choice('one') }}`, OutcomeInvalid, "arity"},
		{`<div title="@lang('key')"></div>`, OutcomeDynamic, "html-context-dynamic"},
		{`<div title=@choice('a|b', 2)></div>`, OutcomeDynamic, "html-context-dynamic"},
		{`<div title="@lang@verbatim "quoted" @endverbatim @endlang"></div>`, OutcomeDynamic, "html-context-dynamic"},
		{`<div @lang('attributes')></div>`, OutcomeDynamic, "html-context-dynamic"},
		{`<div title="{{ __('key') }}"></div>`, OutcomeValid, ""},
	} {
		t.Run(tc.src, func(t *testing.T) {
			r, err := Check(t.Context(), Config{Sources: map[string]string{"root": tc.src}})
			if err != nil || r.Outcome != tc.outcome || tc.code != "" && len(diagnostics(r, tc.code)) == 0 {
				t.Fatalf("want %s %s, got %+v (%v)", tc.outcome, tc.code, r, err)
			}
		})
	}
}

func TestUserMethodChecks(t *testing.T) {
	pkg := types.NewPackage("example.test/models", "models")
	userObj := types.NewTypeName(0, pkg, "User", nil)
	userStruct := types.NewStruct([]*types.Var{
		types.NewField(0, pkg, "Name", types.Typ[types.String], false),
	}, nil)
	userType := types.NewNamed(userObj, userStruct, nil)
	ptrUser := types.NewPointer(userType)

	// Value receiver method: FullName() string
	valRecv := types.NewVar(0, pkg, "u", userType)
	valSig := types.NewSignatureType(valRecv, nil, nil, nil, types.NewTuple(types.NewVar(0, pkg, "", types.Typ[types.String])), false)
	userType.AddMethod(types.NewFunc(0, pkg, "FullName", valSig))

	// Pointer receiver method: Badge(prefix string) string
	ptrRecv := types.NewVar(0, pkg, "u", ptrUser)
	ptrSig := types.NewSignatureType(ptrRecv, nil, nil,
		types.NewTuple(types.NewVar(0, pkg, "prefix", types.Typ[types.String])),
		types.NewTuple(types.NewVar(0, pkg, "", types.Typ[types.String])), false)
	userType.AddMethod(types.NewFunc(0, pkg, "Badge", ptrSig))

	// Global function: FormatPrice(cents int64) string
	fnSig := types.NewSignatureType(nil, nil, nil,
		types.NewTuple(types.NewVar(0, pkg, "cents", types.Typ[types.Int64])),
		types.NewTuple(types.NewVar(0, pkg, "", types.Typ[types.String])), false)

	for _, tc := range []struct {
		name    string
		src     string
		outcome Outcome
		code    string
	}{
		{"value and ptr methods on pointer", `{{ ptr.FullName() }} {{ ptr.Badge("VIP") }}`, OutcomeValid, ""},
		{"ptr method on foreach slice element", `@foreach(u in users){{ u.FullName() }} {{ u.Badge("M") }}@endforeach`, OutcomeValid, ""},
		{"ptr method rejected on non-addressable value", `{{ val.Badge("VIP") }}`, OutcomeInvalid, "member"},
		{"optional call on nil literal", `{{ nil?.FullName() }}`, OutcomeValid, ""},
		{"optional call on pointer", `{{ ptr?.Badge("VIP") }}`, OutcomeValid, ""},
		{"wrong argument type on method", `{{ ptr.Badge(42) }}`, OutcomeInvalid, "argument"},
		{"global function valid", `{{ formatPrice(499) }}`, OutcomeValid, ""},
		{"global function wrong arg", `{{ formatPrice("bad") }}`, OutcomeInvalid, "argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Check(t.Context(), Config{
				Sources: map[string]string{"root": tc.src},
				Globals: map[string]types.Type{"formatPrice": fnSig},
				Bindings: map[string]map[string]types.Type{
					"root": {
						"ptr":   ptrUser,
						"val":   userType,
						"users": types.NewSlice(userType),
					},
				},
			})
			if err != nil || r.Outcome != tc.outcome || (tc.code != "" && len(diagnostics(r, tc.code)) == 0) {
				t.Fatalf("want %s %s, got %+v (%v)", tc.outcome, tc.code, r, err)
			}
		})
	}
}

func TestCommentStrippingHTMLSafetyAndSpans(t *testing.T) {
	t.Parallel()
	bindings := map[string]types.Type{
		"url": types.Typ[types.String],
		"raw": types.Typ[types.String],
	}
	cases := []struct {
		name     string
		views    map[string]string
		wantCode string
		forbid   string
		wantOut  Outcome
	}{
		{
			name:     "url scheme split by comment",
			views:    map[string]string{"root": `<a href="java{{-- c --}}script:alert(1)">x</a>`},
			wantCode: "url-scheme",
			wantOut:  OutcomeInvalid,
		},
		{
			name:     "url dynamic masked by comment slash",
			views:    map[string]string{"root": `<a href="{{-- / --}}{{ url }}">x</a>`},
			wantCode: "url-dynamic",
			wantOut:  OutcomeDynamic,
		},
		{
			name:     "tag close inside comment",
			views:    map[string]string{"root": `<a {{-- > --}} href="javascript:alert(1)">x</a>`},
			wantCode: "url-scheme",
			wantOut:  OutcomeInvalid,
		},
		{
			name:     "script end inside comment",
			views:    map[string]string{"root": `<script>{{-- </script> --}} {!! raw !!}</script>`},
			wantCode: "raw-echo",
			wantOut:  OutcomeInvalid,
		},
		{
			name: "quoted component attr with leading comment",
			views: map[string]string{
				"components.link": `<a {{ attributes }}>ok</a>`,
				"root":            `<x-link href="{{-- c --}}{{ url }}" />`,
			},
			forbid:  "unquoted-attribute",
			wantOut: OutcomeDynamic,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Check(t.Context(), Config{
				Sources:  tc.views,
				Bindings: map[string]map[string]types.Type{"root": bindings},
				Policy:   PolicyStrict,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != tc.wantOut {
				t.Fatalf("outcome = %s, want %s; diags: %+v", got.Outcome, tc.wantOut, got.Diagnostics)
			}
			if tc.wantCode != "" && len(diagnostics(got, tc.wantCode)) == 0 {
				t.Fatalf("expected diagnostic %q in %+v", tc.wantCode, got.Diagnostics)
			}
			if tc.forbid != "" && len(diagnostics(got, tc.forbid)) != 0 {
				t.Fatalf("unexpected diagnostic %q in %+v", tc.forbid, got.Diagnostics)
			}
		})
	}

	// Shorthand map entry span after a Blade comment must point at the exact identifier.
	src := `{{-- comment --}}{{ {missing} }}`
	got, err := Check(t.Context(), Config{
		Sources:  map[string]string{"root": src},
		Bindings: map[string]map[string]types.Type{"root": {}},
		Policy:   PolicyStrict,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantStart := strings.Index(src, "missing")
	found := false
	for _, d := range got.Diagnostics {
		if d.Outcome == OutcomeInvalid && d.Start == wantStart {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected diagnostic at byte %d, got %+v", wantStart, got.Diagnostics)
	}

	// Optional indexing in callee position must be recognized by optionalCallee.
	fnType := types.NewSignatureType(nil, nil, nil, nil, types.NewTuple(types.NewVar(0, nil, "", types.Typ[types.String])), false)
	optGot, err := Check(t.Context(), Config{
		Sources:  map[string]string{"root": `{{ nil?.[0]() }} {{ empty?.[0]() }}`},
		Bindings: map[string]map[string]types.Type{"root": {"empty": types.NewArray(fnType, 0)}},
		Policy:   PolicyStrict,
	})
	if err != nil {
		t.Fatal(err)
	}
	if optGot.Outcome != OutcomeValid {
		t.Fatalf("optional index callee outcome = %s, want valid; diags: %+v", optGot.Outcome, optGot.Diagnostics)
	}
}
