package goblade_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"

	"github.com/bowerbird-si/goblade"
	viewsgen "github.com/bowerbird-si/goblade/internal/benchviews"
	"github.com/bowerbird-si/goblade/translate"
)

func ExampleNew() {
	engine := goblade.New(goblade.WithShare("site", "Help Center"))
	out, err := engine.RenderString("<h1>{{ site }}</h1>", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <h1>Help Center</h1>
}

func ExampleEngine_RenderTo() {
	engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"status": "<p>{{ status }}</p>",
	})))
	var body bytes.Buffer
	if err := engine.RenderTo(&body, "status", map[string]any{"status": "Ready"}); err != nil {
		panic(err)
	}
	fmt.Println(body.String())
	// Output: <p>Ready</p>
}

func ExampleEngine_RenderFragments() {
	engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"page": `@fragment('title')<h1>Stock</h1>@endfragment @fragment('total')<b>12</b>@endfragment`,
	})))
	out, err := engine.RenderFragments("page", []string{"total", "title"}, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <b>12</b><h1>Stock</h1>
}

func ExampleEngine_RenderSections() {
	engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"page": `@section('title', 'Stock')@section('notice', 'Updated')`,
	})))
	sections, err := engine.RenderSections("page", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(sections["notice"])
	// Output: Updated
}

func ExampleEngine_RenderSectionList() {
	engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"page": `@section('title', 'Stock')@section('notice', 'Updated')`,
	})))
	sections, err := engine.RenderSectionList("page", nil)
	if err != nil {
		panic(err)
	}
	for _, section := range sections {
		fmt.Println(section.Name, section.Text)
	}
	// Output:
	// title Stock
	// notice Updated
}

func ExampleEngine_Loader() {
	engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{"home": "Home"})))
	fmt.Println(engine.Loader().Exists("home"), engine.Loader().Exists("missing"))
	// Output: true false
}

func ExampleEngine_TrustedView() {
	engine := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"page": "Page"})),
		goblade.WithRegionView("page"),
	)
	_, registered := engine.TrustedView("page")
	_, missing := engine.TrustedView("missing")
	fmt.Println(registered == nil, errors.Is(missing, goblade.ErrMissingView))
	// Output: true true
}

func ExampleEngine_SelectRegion() {
	engine := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{
			"page": `<header>Shop</header>@region('cart')<p>{{ count }} items</p>@endregion`,
		})),
		goblade.WithRegion("region", "endregion", false),
		goblade.WithRegionView("page"),
	)
	key, err := engine.TrustedView("page")
	if err != nil {
		panic(err)
	}
	selection, err := engine.SelectRegion(key, "cart")
	if err != nil {
		panic(err)
	}
	out, err := engine.RenderSelectedRegion(selection, map[string]any{"count": 2})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p>2 items</p>
}

func ExampleEngine_RenderSelectedRegion() {
	engine := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{
			"page": `@region('row')<li>{{ item }}</li>@endregion`,
		})),
		goblade.WithRegion("region", "endregion", false),
		goblade.WithRegionView("page"),
	)
	key, err := engine.TrustedView("page")
	if err != nil {
		panic(err)
	}
	selection, err := engine.SelectRegion(key, "row")
	if err != nil {
		panic(err)
	}
	for _, item := range []string{"Pen", "Paper"} {
		out, err := engine.RenderSelectedRegion(selection, map[string]any{"item": item})
		if err != nil {
			panic(err)
		}
		fmt.Println(out)
	}
	// Output:
	// <li>Pen</li>
	// <li>Paper</li>
}

func ExampleEngine_RenderRegion() {
	engine := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{
			"page": `<main>@region('status')<p>{{ status }}</p>@endregion</main>`,
		})),
		goblade.WithRegion("region", "endregion", false),
		goblade.WithRegionView("page"),
	)
	key, err := engine.TrustedView("page")
	if err != nil {
		panic(err)
	}
	out, err := engine.RenderRegion(key, "status", map[string]any{"status": "Saved"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p>Saved</p>
}

func ExampleWithRegionView() {
	views := goblade.MemoryLoader(map[string]string{
		"cart": `@region('total'){{ 12 }}@endregion`,
		"help": `@region('contact')<p>Contact</p>@endregion`,
	})
	engine := goblade.New(goblade.WithLoader(views), goblade.WithRegionView("cart"))
	_, cartErr := engine.TrustedView("cart")
	_, helpErr := engine.TrustedView("help")
	fmt.Println(cartErr == nil, errors.Is(helpErr, goblade.ErrMissingView))
	// Output: true true
}

func ExampleWithRegion() {
	engine := goblade.New(goblade.WithRegion("panel", "endpanel", false))
	out, err := engine.RenderString(`<main>@panel('status')<p>Ready</p>@endpanel</main>`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <main><p>Ready</p></main>
}

func ExampleWithRegionHandler() {
	engine := goblade.New(goblade.WithRegionHandler("panel", "endpanel", false,
		func(ctx *goblade.RegionContext) (goblade.HTML, error) {
			return ctx.RenderBody(map[string]any{"status": "Ready"})
		},
	))
	out, err := engine.RenderString(`@panel('status')<p>{{ status }}</p>@endpanel`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p>Ready</p>
}

func ExampleLoader() {
	var views goblade.Loader = goblade.MemoryLoader(map[string]string{"home": "<h1>Home</h1>"})
	src, err := views.Load("home")
	if err != nil {
		panic(err)
	}
	_, err = views.Load("missing")
	fmt.Println(src.Text)
	fmt.Println(errors.Is(err, goblade.ErrMissingView))
	// Output:
	// <h1>Home</h1>
	// true
}

func ExampleValidateViewName() {
	fmt.Println(goblade.ValidateViewName("theme::account.profile") == nil)
	fmt.Println(errors.Is(goblade.ValidateViewName("../account"), goblade.ErrSyntax))
	// Output:
	// true
	// true
}

func ExampleValidateComponentName() {
	fmt.Println(goblade.ValidateComponentName("theme::ui.button") == nil)
	fmt.Println(errors.Is(goblade.ValidateComponentName("ui/button"), goblade.ErrSyntax))
	// Output:
	// true
	// true
}

func ExampleMemoryLoader() {
	views := goblade.MemoryLoader(map[string]string{"notice": "<aside>{{ text }}</aside>"})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.Render("notice", map[string]any{"text": "Updated"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <aside>Updated</aside>
}

func ExampleFSLoader() {
	views := goblade.FSLoader(fstest.MapFS{
		"account/profile.blade.html": {Data: []byte("<h1>Profile</h1>")},
	})
	src, err := views.Load("account.profile")
	if err != nil {
		panic(err)
	}
	fmt.Println(src.Text)
	// Output: <h1>Profile</h1>
}

func ExampleDirLoader() {
	dir, err := os.MkdirTemp("", "goblade-views-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "status.blade.html")
	if err := os.WriteFile(path, []byte("Ready"), 0600); err != nil {
		panic(err)
	}

	engine := goblade.New(goblade.WithLoader(goblade.DirLoader(dir, true)))
	out, err := engine.Render("status", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Ready
}

func ExampleChainLoader() {
	base := goblade.MemoryLoader(map[string]string{"banner": "Default", "footer": "Footer"})
	theme := goblade.MemoryLoader(map[string]string{"banner": "Custom"})
	views := goblade.ChainLoader([]goblade.Loader{theme, base}, map[string]goblade.Loader{"base": base})
	for _, name := range []string{"banner", "footer", "base::banner"} {
		src, err := views.Load(name)
		if err != nil {
			panic(err)
		}
		fmt.Println(src.Text)
	}
	// Output:
	// Custom
	// Footer
	// Default
}

func ExampleWithCache() {
	views := goblade.MemoryLoader(map[string]string{"notice": "<p>{{ status }}</p>"})
	var uncachedCompiles, cachedCompiles int
	uncached := goblade.New(
		goblade.WithLoader(views),
		goblade.WithCache(0),
		goblade.WithPrecompiler(func(src goblade.Source) (string, error) {
			uncachedCompiles++
			return src.Text, nil
		}),
	)
	cached := goblade.New(
		goblade.WithLoader(views),
		goblade.WithCache(8),
		goblade.WithPrecompiler(func(src goblade.Source) (string, error) {
			cachedCompiles++
			return src.Text, nil
		}),
	)
	for _, status := range []string{"Queued", "Sent"} {
		if _, err := uncached.Render("notice", map[string]any{"status": status}); err != nil {
			panic(err)
		}
		if _, err := cached.Render("notice", map[string]any{"status": status}); err != nil {
			panic(err)
		}
	}
	fmt.Printf("uncached=%d cached=%d\n", uncachedCompiles, cachedCompiles)
	// Output: uncached=2 cached=1
}

func ExampleWithLocale() {
	dict, err := translate.New("en", "en", translate.MemoryLoader{
		"en.json": map[string]any{"Ready": "Ready"},
		"nl.json": map[string]any{"Ready": "Gereed"},
	})
	if err != nil {
		panic(err)
	}
	engine := goblade.New(goblade.WithTranslator(dict), goblade.WithLocale("nl"))
	out, err := engine.RenderString(`@lang('Ready')`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Gereed
}

func ExampleWithRenderLocale() {
	dict, err := translate.New("en", "en", translate.MemoryLoader{
		"en.json": map[string]any{"Ready": "Ready"},
		"nl.json": map[string]any{"Ready": "Gereed"},
	})
	if err != nil {
		panic(err)
	}
	engine := goblade.New(goblade.WithTranslator(dict))
	out, err := engine.RenderString(`@lang('Ready')`, nil, goblade.WithRenderLocale("nl"))
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Gereed
}

func ExampleWithRenderLocaleShare() {
	engine := goblade.New(goblade.WithLocale("en"))
	out, err := engine.RenderString(`<html lang="{{ language }}"></html>`, nil,
		goblade.WithRenderLocale("nl"), goblade.WithRenderLocaleShare("language"))
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <html lang="nl"></html>
}

func ExampleWithRenderShare() {
	engine := goblade.New(goblade.WithShare("theme", "light"))
	out, err := engine.RenderString(`<body class="{{ theme }}"></body>`, nil, goblade.WithRenderShare("theme", "dark"))
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <body class="dark"></body>
}

func ExampleWithContext() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := goblade.New().RenderString("Ready", nil, goblade.WithContext(ctx))
	fmt.Println(errors.Is(err, context.Canceled))
	// Output: true
}

func ExampleWithFragment() {
	engine := goblade.New()
	out, err := engine.RenderString(`<main>@fragment('cart')<b>Cart</b>@endfragment</main>`, nil, goblade.WithFragment("cart"))
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <b>Cart</b>
}

func ExampleWithStrictMissingKeys() {
	engine := goblade.New(goblade.WithStrictMissingKeys(true))
	_, err := engine.RenderString("{{ missing }}", nil)
	fmt.Println(errors.Is(err, goblade.ErrMissingKey))
	// Output: true
}

func ExampleStrictMissingKeys() {
	engine := goblade.New()
	_, err := engine.RenderString("{{ missing }}", nil, goblade.StrictMissingKeys(true))
	fmt.Println(errors.Is(err, goblade.ErrMissingKey))
	// Output: true
}

func ExampleWithoutDoubleEncoding() {
	engine := goblade.New(goblade.WithoutDoubleEncoding())
	out, err := engine.RenderString("{{ label }}", map[string]any{"label": "Tea &amp; biscuits <3"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Tea &amp; biscuits &lt;3
}

type statusDirective struct{}

func (statusDirective) RenderDirective(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
	return goblade.TrustedHTML("<b>Ready</b>"), nil
}

func ExampleWithDirective() {
	engine := goblade.New(goblade.WithDirective("status", statusDirective{}))
	out, err := engine.RenderString("<p>@status()</p>", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p><b>Ready</b></p>
}

func ExampleWithBlockDirective() {
	engine := goblade.New(goblade.WithBlockDirective("note", "endnote",
		func(_ *goblade.DirectiveContext, body goblade.HTML) (goblade.HTML, error) {
			return goblade.TrustedHTML("<aside>" + body.String() + "</aside>"), nil
		},
	))
	out, err := engine.RenderString(`@note()<p>{{ message }}</p>@endnote`, map[string]any{"message": "Tea & biscuits"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <aside><p>Tea &amp; biscuits</p></aside>
}

func ExampleWithLazyBlockDirective() {
	engine := goblade.New(goblade.WithLazyBlockDirective("showWhen", "endShowWhen",
		func(ctx *goblade.DirectiveContext, body goblade.RenderBody) (goblade.HTML, error) {
			if len(ctx.Args) == 1 && ctx.Args[0].Value == true {
				return body()
			}
			return goblade.HTML{}, nil
		},
	))
	out, err := engine.RenderString(`@showWhen(false){{ missing }}@endShowWhen|@showWhen(true){{ 'Visible' }}@endShowWhen`,
		nil, goblade.StrictMissingKeys(true))
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: |Visible
}

func ExampleWithCondition() {
	engine := goblade.New(goblade.WithCondition("enabled", func(ctx *goblade.DirectiveContext) (bool, error) {
		return len(ctx.Args) == 1 && ctx.Args[0].Value == "reports", nil
	}))
	out, err := engine.RenderString(`@enabled('reports'){{ 'Reports' }}@elseenabled(){{ 'Unavailable' }}@endenabled`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Reports
}

func ExampleWithPrecompiler() {
	engine := goblade.New(goblade.WithPrecompiler(func(src goblade.Source) (string, error) {
		return strings.ReplaceAll(src.Text, "[[title]]", "{{ title }}"), nil
	}))
	out, err := engine.RenderString("<h1>[[title]]</h1>", map[string]any{"title": "Orders"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <h1>Orders</h1>
}

func ExampleWithPrecompilerContext() {
	engine := goblade.New(
		goblade.WithPrecompilerContext(func(src goblade.Source, ctx goblade.PrecompilerContext) (string, error) {
			prefix, ok := ctx.TagNamespace("ui")
			if !ok {
				return src.Text, nil
			}
			return strings.ReplaceAll(src.Text, "[[prefix]]", prefix), nil
		}),
		goblade.WithTagNamespace("ui", "widgets"),
	)
	out, err := engine.RenderString("Component prefix [[prefix]]", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: Component prefix widgets
}

func ExampleWithPrecompilerPasses() {
	engine := goblade.New(goblade.WithPrecompilerPasses(
		func(src goblade.Source) (string, error) {
			return strings.ReplaceAll(src.Text, "[[heading]]", "[[title]]"), nil
		},
		func(src goblade.Source) (string, error) {
			return strings.ReplaceAll(src.Text, "[[title]]", "{{ title }}"), nil
		},
	))
	out, err := engine.RenderString("<h1>[[heading]]</h1>", map[string]any{"title": "Orders"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <h1>Orders</h1>
}

func ExampleWithCreator() {
	engine := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"orders.index": "<h1>{{ title }}</h1>"})),
		goblade.WithCreator("orders.*", func(goblade.ViewContext) (map[string]any, error) {
			return map[string]any{"title": "Orders"}, nil
		}),
	)
	out, err := engine.Render("orders.index", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <h1>Orders</h1>
}

func ExampleWithComposer() {
	engine := goblade.New(
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{"orders.index": "<h1>{{ title }}</h1>"})),
		goblade.WithComposer("orders.*", func(ctx goblade.ViewContext) (map[string]any, error) {
			store, _ := ctx.Lookup("store")
			return map[string]any{"title": fmt.Sprint(store, " orders")}, nil
		}),
	)
	out, err := engine.Render("orders.index", map[string]any{"store": "Outlet"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <h1>Outlet orders</h1>
}

func ExampleWithComponentPrefix() {
	engine := goblade.New(goblade.WithComponentPrefix("ui", func(ctx *goblade.ComponentContext) (goblade.HTML, error) {
		body, _, err := ctx.RenderSlots()
		if err != nil {
			return goblade.HTML{}, err
		}
		return goblade.TrustedHTML("<aside>" + body.String() + "</aside>"), nil
	}))
	out, err := engine.RenderString(`<ui:note>Store hours</ui:note>`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <aside>Store hours</aside>
}

func ExampleWithTagNamespace() {
	engine := goblade.New(
		goblade.WithTagNamespace("ui", "widgets"),
		goblade.WithLoader(goblade.MemoryLoader(map[string]string{
			"components.widgets-note": `<aside>{{ slot }}</aside>`,
		})),
	)
	out, err := engine.RenderString(`<ui:note>Store hours</ui:note>`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <aside>Store hours</aside>
}

func ExampleNewStateKey() {
	state := goblade.NewRenderState()
	count := goblade.NewStateKey[int]()
	goblade.StateSet(state, count, 3)
	value, ok := goblade.StateGet(state, count)
	fmt.Println(value, ok)
	// Output: 3 true
}

func ExampleStateSet() {
	state := goblade.NewRenderState()
	cartID := goblade.NewStateKey[string]()
	goblade.StateSet(state, cartID, "draft")
	goblade.StateSet(state, cartID, "saved")
	id, _ := goblade.StateGet(state, cartID)
	fmt.Println(id)
	// Output: saved
}

func ExampleStateGet() {
	state := goblade.NewRenderState()
	count := goblade.NewStateKey[int]()
	_, before := goblade.StateGet(state, count)
	goblade.StateSet(state, count, 0)
	value, after := goblade.StateGet(state, count)
	fmt.Println(before, after, value)
	// Output: false true 0
}

func ExampleRestrictedPolicyV1() {
	engine := goblade.NewRestricted(goblade.RestrictedPolicyV1())
	err := engine.CheckString(`@include('account')`)
	fmt.Println(errors.Is(err, goblade.ErrPolicy))
	// Output: true
}

func ExampleRestrictedEngine_CheckString() {
	engine := goblade.NewRestricted(goblade.RestrictedPolicyV1())
	fmt.Println(engine.CheckString(`<p>{{ user?.name ?? 'Guest' }}</p>`) == nil)
	// Output: true
}

func ExampleRestrictedEngine_RenderString() {
	engine := goblade.NewRestricted(goblade.RestrictedPolicyV1())
	out, err := engine.RenderString("<p>{{ label }}</p>", map[string]any{"label": "Tea & biscuits"})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p>Tea &amp; biscuits</p>
}

func ExampleRestrictedEngine_RenderJSON() {
	engine := goblade.NewRestricted(goblade.RestrictedPolicyV1())
	out, err := engine.RenderJSON("<p>{{ order.id }}</p>", []byte(`{"order":{"id":9007199254740993}}`))
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <p>9007199254740993</p>
}

func ExampleError() {
	engine := goblade.New(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"orders": "Orders\n{{ missing }}",
	})))
	_, err := engine.Render("orders", nil, goblade.StrictMissingKeys(true))
	var viewErr *goblade.Error
	if errors.As(err, &viewErr) {
		fmt.Println(viewErr.View, viewErr.Line, errors.Is(viewErr, goblade.ErrMissingKey))
	}
	// Output: orders 2 true
}

func ExampleForwardedKeys() {
	bag, err := goblade.NewAttributeBag(goblade.Attribute{Name: "id", Value: "notice"})
	if err != nil {
		panic(err)
	}
	engine := goblade.New(goblade.WithComponentPrefix("ui", func(ctx *goblade.ComponentContext) (goblade.HTML, error) {
		keys := ctx.ForwardedKeys()
		fmt.Println(keys.Available(), keys.Contains("id"), keys.Contains("title"), keys.Keys())
		return goblade.HTML{}, nil
	}))
	if _, err := engine.RenderString(`<ui:box {{ bag }} title="Note" />`, map[string]any{"bag": bag}); err != nil {
		panic(err)
	}
	// Output: true true false [id]
}

func ExampleStringableAttribute() {
	bag, err := (goblade.AttributeBag{}).InsertBound("title", goblade.StringableAttribute("Tea & biscuits"))
	if err != nil {
		panic(err)
	}
	fmt.Println(bag)
	// Output: title="Tea &amp; biscuits"
}

func ExampleEscapableAttribute() {
	value := goblade.EscapableAttribute{Text: `Tea & "biscuits"`, Escape: true}
	bag, err := (goblade.AttributeBag{}).InsertBound("title", value)
	if err != nil {
		panic(err)
	}
	fmt.Println(bag)
	// Output: title="Tea &amp; &quot;biscuits&quot;"
}

func ExampleMaxDepth() {
	engine := goblade.New(goblade.MaxDepth(3), goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"page": `@include('page')`,
	})))
	_, err := engine.Render("page", nil)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleMaxIterations() {
	engine := goblade.New(goblade.MaxIterations(2))
	_, err := engine.RenderString(`@for(i := 0; i < 3; i++){{ i }}@endfor`, nil)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleMaxOutputBytes() {
	engine := goblade.New(goblade.MaxOutputBytes(8))
	_, err := engine.RenderString("<p>Long line</p>", nil)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleMaxSourceBytes() {
	engine := goblade.New(goblade.MaxSourceBytes(8))
	_, err := engine.RenderString("{{ 123456789 }}", nil)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleMaxParseDepth() {
	engine := goblade.New(goblade.MaxParseDepth(2))
	_, err := engine.RenderString("{{ (((((1))))) }}", nil)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleMaxDataDepth() {
	engine := goblade.New(goblade.MaxDataDepth(2))
	data := map[string]any{"value": []any{[]any{[]any{[]any{1}}}}}
	_, err := engine.RenderString("@json(value)", data)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleMaxExpansion() {
	engine := goblade.New(goblade.MaxExpansion(2), goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"row": "<li>Item</li>",
	})))
	_, err := engine.RenderString(`@include('row')@include('row')@include('row')`, nil)
	fmt.Println(errors.Is(err, goblade.ErrLimit))
	// Output: true
}

func ExampleUnlimitedMaxWork() {
	// UnlimitedMaxWork clears an earlier MaxWork ceiling while keeping other limits active.
	engine := goblade.New(goblade.MaxWork(10), goblade.UnlimitedMaxWork(), goblade.MaxIterations(25))
	out, err := engine.RenderString(`@for(i := 0; i < 10; i++){{ i }}@endfor`, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: 0123456789
}

func ExampleNewRenderState() {
	state := goblade.NewRenderState()
	notice := goblade.NewStateKey[string]()
	goblade.StateSet(state, notice, "Ready")
	engine := goblade.New(goblade.WithDirectiveFunc("notice", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
		text, _ := goblade.StateGet(ctx.State, notice)
		return goblade.TrustedHTML(text), nil // The application sets this literal.
	}))
	out, err := engine.RenderString("<aside>@notice()</aside>", nil, goblade.WithRenderState(state))
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <aside>Ready</aside>
}

func ExampleWithLoader() {
	views := goblade.MemoryLoader(map[string]string{"home": "<h1>Home</h1>"})
	engine := goblade.New(goblade.WithLoader(views))
	out, err := engine.Render("home", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output: <h1>Home</h1>
}

func ExampleWithCompiled() {
	// The catalog comes from goblade build.
	engine := goblade.New(goblade.WithCompiled(viewsgen.Templates()...))
	out, err := engine.Render("plain", nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.TrimSpace(out))
	// Output: <!doctype html><main><h1>Cities</h1><p>Browse the directory.</p></main>
}

func ExampleWithCompiledStats() {
	engine := goblade.New(viewsgen.Option())
	var stats goblade.CompiledStats
	if _, err := engine.Render("plain", nil, goblade.WithCompiledStats(&stats)); err != nil {
		panic(err)
	}
	fmt.Println(stats.CompiledViews, stats.FastOps, stats.InterpreterFallbacks)
	// Output: 1 1 0
}
