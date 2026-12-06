package pagination

import (
	"context"
	"embed"
	"fmt"
	"html"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/encode"
)

//go:embed views/*.blade.html
var stock embed.FS

func stockViews() goblade.Loader {
	root, err := fs.Sub(stock, "views")
	if err != nil {
		panic(err) // The directory is part of the compile-time embed.
	}
	return aliases{goblade.FSLoader(root)}
}

type aliases struct{ goblade.Loader }

func alias(name string) string {
	switch name {
	case "bootstrap-3":
		return "default"
	case "simple-bootstrap-3":
		return "simple-default"
	default:
		return name
	}
}

func (a aliases) Load(key string) (goblade.Source, error) { return a.Loader.Load(alias(key)) }
func (a aliases) Exists(key string) bool                  { return a.Loader.Exists(alias(key)) }

// Views returns the embedded pagination namespace, for example
// goblade.ChainLoader([]goblade.Loader{app}, map[string]goblade.Loader{"pagination": pagination.Views()}).
func Views() goblade.Loader { return stockViews() }

// Register configures a loader with application roots ahead of stock views.
// Use goblade.New(pagination.Register(goblade.DirLoader("resources/blade", false))).
func Register(roots ...goblade.Loader) goblade.Option {
	return goblade.WithLoader(goblade.ChainLoader(roots, map[string]goblade.Loader{"pagination": Views()}))
}

// RenderOption configures one call to Render or Links, for example Template("bootstrap-5").
type RenderOption func(*renderOptions)

type renderOptions struct {
	view string
	data map[string]any
	opts []goblade.RenderOption
}

// Template selects the link template, for example Template("pagination::tailwind").
// Unqualified names select the pagination namespace.
func Template(view string) RenderOption { return func(o *renderOptions) { o.view = view } }

// Data supplies additional template bindings, for example Data(map[string]any{"label": "More cities"}).
// The paginator binding, and elements on length-aware pages, are reserved.
func Data(data map[string]any) RenderOption {
	data = maps.Clone(data)
	return func(o *renderOptions) { maps.Copy(o.data, data) }
}

// BladeOptions supplies additional Goblade render options, for example BladeOptions(goblade.StrictMissingKeys(true)).
func BladeOptions(opts ...goblade.RenderOption) RenderOption {
	opts = slices.Clone(opts)
	return func(o *renderOptions) { o.opts = append(o.opts, opts...) }
}

// Render renders a length-aware paginator using Tailwind unless a view is selected.
func (p *LengthAwareView) Render(ctx context.Context, env *goblade.Environment, opts ...RenderOption) (goblade.HTML, error) {
	return render(ctx, env, p, p.Elements(), p.view, "tailwind", opts)
}

// Links renders a length-aware paginator, for example p.Links(env, Template("bootstrap-5")).
func (p *LengthAwareView) Links(env *goblade.Environment, opts ...RenderOption) (goblade.HTML, error) {
	return p.Render(context.Background(), env, opts...)
}

// Render renders a simple paginator using simple Tailwind unless a view is selected.
func (p *SimpleView) Render(ctx context.Context, env *goblade.Environment, opts ...RenderOption) (goblade.HTML, error) {
	return render(ctx, env, p, nil, p.view, "simple-tailwind", opts)
}

// Links renders a simple paginator, for example p.Links(env).
func (p *SimpleView) Links(env *goblade.Environment, opts ...RenderOption) (goblade.HTML, error) {
	return p.Render(context.Background(), env, opts...)
}

// Render renders a cursor paginator using simple Tailwind unless a view is selected.
func (p *CursorView) Render(ctx context.Context, env *goblade.Environment, opts ...RenderOption) (goblade.HTML, error) {
	return render(ctx, env, p, nil, p.view, "simple-tailwind", opts)
}

// Links renders a cursor paginator, for example p.Links(env, Template("simple-default")).
func (p *CursorView) Links(env *goblade.Environment, opts ...RenderOption) (goblade.HTML, error) {
	return p.Render(context.Background(), env, opts...)
}

func render(ctx context.Context, env *goblade.Environment, paginator any, elements map[int]Element, view, fallback string, opts []RenderOption) (goblade.HTML, error) {
	o := renderOptions{view: view, data: map[string]any{}}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.view == "" {
		o.view = fallback
	}
	if !strings.Contains(o.view, "::") {
		o.view = "pagination::" + o.view
	}
	if env == nil {
		return goblade.HTML{}, fmt.Errorf("pagination: missing Goblade environment")
	}
	o.data["paginator"] = paginator
	if elements != nil {
		o.data["elements"] = elements
	}
	if _, ok := o.data["pagination_label"]; !ok {
		o.data["pagination_label"] = label
	}
	o.data["pagination_attribute"] = func(key string) string {
		return fmt.Sprint(label(key))
	}
	o.data["pagination_href"] = navigationHref
	o.data["pagination_item"] = func(item *int) string {
		if item == nil {
			return ""
		}
		return strconv.Itoa(*item)
	}
	out, err := env.Render(o.view, o.data, append(o.opts, goblade.WithContext(ctx))...)
	return goblade.TrustedHTML(strings.TrimLeft(out, " \t\r\n\x00\v")), err
}

// Checking both spellings rejects ambiguous URLs. Only the original bytes
// are escaped for output, so arbitrary cursor data never gets re-encoded as
// URL syntax or interpreted as an HTML entity.
func navigationHref(raw string) goblade.HTML {
	if !navigationURL(raw) || !navigationURL(html.UnescapeString(raw)) {
		return goblade.HTML{}
	}
	return goblade.TrustedHTML(encode.Escape(raw, true))
}

func navigationURL(s string) bool {
	if strings.IndexFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0 {
		return false
	}
	s = strings.Trim(s, " ")
	path, _, _ := strings.Cut(s, "?")
	path, _, _ = strings.Cut(path, "#")
	if strings.ContainsRune(path, '\\') || strings.HasPrefix(path, "//") {
		return false
	}
	first, _, _ := strings.Cut(path, "/")
	if !strings.ContainsRune(first, ':') {
		return true
	}
	scheme, host, ok := strings.Cut(path, "://")
	host, _, _ = strings.Cut(host, "/")
	return ok && host != "" && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https"))
}

// Translate in the template so the lookup uses the engine's normal locale,
// error handling and render budget. Only the built-in fallbacks are trusted.
func label(text string) any {
	switch text {
	case "pagination.previous":
		return goblade.TrustedHTML("&laquo; Previous")
	case "pagination.next":
		return goblade.TrustedHTML("Next &raquo;")
	}
	return text
}
