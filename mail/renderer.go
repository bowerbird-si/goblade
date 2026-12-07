// Package mail renders Laravel Markdown mail components into HTML and text.
package mail

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/encode"
	lmail "go.laravel.com/mail"
	xhtml "golang.org/x/net/html"
)

const (
	maxCSS      = 256 << 10
	maxMarkdown = 1 << 20
	maxHTML     = 4 << 20
)

// ErrTheme indicates an invalid or unavailable mail theme.
var ErrTheme = errors.New("goblade/mail: invalid or unavailable theme")

// ErrEmptyText indicates that RenderMessage would trigger the framework's
// automatic conversion from HTML because the Blade text body is empty.
var ErrEmptyText = errors.New("goblade/mail: empty Blade text would trigger Laravel's HTML fallback")

//go:embed views/*/*.blade.html views/html/default.css
var stock embed.FS

// Option configures a Renderer, for example WithApplication("Store", "https://example.test", "en").
type Option func(*settings)

type settings struct {
	files             fs.FS
	app               goblade.Loader
	name, url, locale string
	theme             string
	clock             func() time.Time
	rights            string
	rightsSet         bool
	opts              []goblade.Option
}

// WithFS sets the application Blade root, for example WithFS(root.FS())
// after root is opened with os.OpenRoot("resources/blade").
func WithFS(files fs.FS) Option { return func(s *settings) { s.files = files } }

// WithLoader adds an application loader before the filesystem and embedded views.
// For example, WithLoader(goblade.MemoryLoader(views)) can serve views from memory.
func WithLoader(app goblade.Loader) Option { return func(s *settings) { s.app = app } }

// WithApplication sets the header name, URL, and locale used by stock components.
func WithApplication(name, url, locale string) Option {
	return func(s *settings) { s.name, s.url, s.locale = name, url, locale }
}

// WithDefaultTheme sets the default CSS theme, for example WithDefaultTheme("brand").
func WithDefaultTheme(theme string) Option { return func(s *settings) { s.theme = theme } }

// WithClock sets the footer clock, for example WithClock(time.Now).
func WithClock(clock func() time.Time) Option { return func(s *settings) { s.clock = clock } }

// WithRights sets the stock footer line, for example WithRights("All rights reserved.").
func WithRights(text string) Option { return func(s *settings) { s.rights, s.rightsSet = text, true } }

// WithBladeOptions installs Goblade extensions in both channels, for example
// WithBladeOptions(goblade.WithStrictMissingKeys(true)). The renderer owns the loader.
func WithBladeOptions(opts ...goblade.Option) Option {
	return func(s *settings) { s.opts = append(s.opts, opts...) }
}

// RenderOption configures one message, for example Theme("brand").
type RenderOption func(*renderOptions)

type renderOptions struct {
	theme string
	blade []goblade.RenderOption
}

// Theme selects a theme for one mail, for example Theme("mail::themes.brand").
func Theme(name string) RenderOption { return func(o *renderOptions) { o.theme = name } }

// BladeOptions passes per-render Goblade options to the two channels.
func BladeOptions(opts ...goblade.RenderOption) RenderOption {
	return func(o *renderOptions) { o.blade = append(o.blade, opts...) }
}

// Renderer renders isolated HTML and text channels. Reuse a Renderer across
// messages when its loaders, extensions and clock are safe for concurrent calls.
type Renderer struct {
	html, text *goblade.Engine
	htmlLoader goblade.Loader
	settings   settings
}

// NewRenderer creates a renderer with embedded stock components.
// For example, NewRenderer(WithFS(root.FS())).
func NewRenderer(opts ...Option) *Renderer {
	s := settings{name: "Laravel", url: "http://localhost", locale: "en", theme: "default", clock: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	if s.clock == nil {
		s.clock = time.Now
	}
	r := &Renderer{settings: s}
	for _, ch := range []string{"html", "text"} {
		builtins, err := fs.Sub(stock, "views/"+ch)
		if err != nil {
			panic(err)
		} // The directories are part of the embed.
		var files goblade.Loader
		if s.files != nil {
			files = goblade.FSLoader(s.files)
		}
		root := goblade.ChainLoader([]goblade.Loader{s.app, files}, nil)
		loader := goblade.ChainLoader([]goblade.Loader{channelLoader{ch, root}}, map[string]goblade.Loader{"mail": goblade.FSLoader(builtins)})
		engine := goblade.New(append(append([]goblade.Option{goblade.WithLocale(s.locale)}, s.opts...),
			goblade.WithLoader(loader),
			goblade.MaxOutputBytes(maxHTML),
			goblade.WithClock(s.clock),
			goblade.WithShare("mail_name", s.name),
			goblade.WithShare("mail_url", s.url),
			goblade.WithShare("mail_rights", s.rights),
			goblade.WithShare("mail_rights_set", s.rightsSet),
			goblade.WithShare("mail_markdown", func(slot goblade.Slot) (goblade.HTML, error) { return Markdown(slot.String()) }),
			goblade.WithShare("mail_strip", stripMarkup),
			goblade.WithShare("mail_link", stockLink),
			goblade.WithShare("mail_lang_tag", func(locale string) string { return strings.ReplaceAll(locale, "_", "-") }),
		)...)
		if ch == "html" {
			r.html, r.htmlLoader = engine, loader
		} else {
			r.text = engine
		}
	}
	return r
}

// Decode before checking, then always escape ampersands (including any
// remaining entity spellings). The inliner reads that exact canonical URL
// and re-escapes it on serialization.
func stockLink(raw string) goblade.HTML {
	if len(raw) > maxHTML || !safeStockLink(raw) {
		return goblade.HTML{}
	}
	canonical := raw
	if strings.ContainsRune(raw, '&') {
		// Attribute entity rules preserve ordinary query pairs such as
		// &not=1. A literal quote must not end the synthetic attribute.
		z := xhtml.NewTokenizer(strings.NewReader(`<a href="` + strings.ReplaceAll(raw, `"`, "&#34;") + `">`))
		if z.Next() != xhtml.StartTagToken {
			return goblade.HTML{}
		}
		_, hasAttr := z.TagName()
		if !hasAttr {
			return goblade.HTML{}
		}
		_, value, _ := z.TagAttr()
		canonical = string(value)
		if !safeStockLink(canonical) {
			return goblade.HTML{}
		}
	}
	// Always double-escape ampersands (even when WithoutDoubleEncoding is
	// active) so the HTML parser and recipient receive the exact validated raw
	// URL, never an entity-decoded scheme mutation.
	return goblade.TrustedHTML(encode.Escape(escapeURI(raw), true))
}

func safeStockLink(url string) bool {
	return strings.IndexFunc(url, func(r rune) bool { return r < ' ' || r == 0x7f }) < 0 && safeURL(url, false)
}

type channelLoader struct {
	channel string
	root    goblade.Loader
}

func (l channelLoader) key(key string) string {
	if name, ok := strings.CutPrefix(key, "mail::"); ok {
		return "mail::" + l.channel + "." + name
	}
	return key
}
func (l channelLoader) Load(key string) (goblade.Source, error) { return l.root.Load(l.key(key)) }
func (l channelLoader) Exists(key string) bool                  { return l.root.Exists(l.key(key)) }

var themeName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (r *Renderer) css(ctx context.Context, theme string, data map[string]any, opts []goblade.RenderOption) (string, error) {
	name := strings.TrimPrefix(theme, "mail::themes.")
	if !themeName.MatchString(name) {
		return "", ErrTheme
	}
	if name == theme && r.htmlLoader.Exists("mail."+name) {
		return r.html.Render("mail."+name, data, opts...)
	}
	if r.settings.files != nil {
		f, err := r.settings.files.Open("vendor/mail/html/themes/" + name + ".css")
		if err == nil {
			defer f.Close()
			b, err := io.ReadAll(io.LimitReader(f, maxCSS+1))
			if err != nil {
				return "", err
			}
			if len(b) > maxCSS {
				return "", goblade.ErrLimit
			}
			return string(b), ctx.Err()
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	key := "mail::themes." + name
	if r.htmlLoader.Exists(key) {
		return r.html.Render(key, data, opts...)
	}
	if name == "default" {
		b, err := stock.ReadFile("views/html/default.css")
		return string(b), err
	}
	return "", fmt.Errorf("%w: %s", ErrTheme, name)
}

func (r *Renderer) options(ctx context.Context, opts []RenderOption) renderOptions {
	o := renderOptions{theme: r.settings.theme}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	o.blade = append(o.blade, goblade.WithContext(ctx),
		goblade.WithRenderLocaleShare("mail_locale"),
		goblade.WithRenderShare("mail_year", r.settings.clock().Year()))
	return o
}

func bindings(data any) (map[string]any, error) {
	if data == nil {
		return nil, nil
	}
	if m, ok := data.(map[string]any); ok {
		return m, nil
	}
	v := reflect.ValueOf(data)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, fmt.Errorf("goblade/mail: data must be a map[string]any or struct")
	}
	m := make(map[string]any, v.NumField())
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if f.IsExported() {
			m[f.Name] = v.Field(i).Interface()
		}
	}
	return m, nil
}

// Render renders both channels, for example r.Render(ctx, "mail.receipt", data).
func (r *Renderer) Render(ctx context.Context, view string, data any, opts ...RenderOption) (htmlOut, textOut string, err error) {
	m, err := bindings(data)
	if err != nil {
		return "", "", err
	}
	o := r.options(ctx, opts)
	htmlOut, err = r.renderHTML(ctx, view, m, o)
	if err != nil {
		return "", "", err
	}
	textOut, err = r.renderText(view, m, o)
	if err != nil {
		return "", "", err
	}
	return htmlOut, textOut, nil
}

// RenderHTML renders the HTML channel with its theme inlined.
func (r *Renderer) RenderHTML(ctx context.Context, view string, data any, opts ...RenderOption) (string, error) {
	m, err := bindings(data)
	if err != nil {
		return "", err
	}
	return r.renderHTML(ctx, view, m, r.options(ctx, opts))
}

func (r *Renderer) renderHTML(ctx context.Context, view string, m map[string]any, o renderOptions) (string, error) {
	if !themeName.MatchString(strings.TrimPrefix(o.theme, "mail::themes.")) {
		return "", ErrTheme
	}
	raw, err := r.html.Render(view, m, o.blade...)
	if err != nil {
		return "", err
	}
	css, err := r.css(ctx, o.theme, m, o.blade)
	if err != nil {
		return "", err
	}
	return inlineCSS(ctx, strings.ReplaceAll(raw, `\[`, "["), css)
}

// RenderText renders the independent plain-text component tree.
func (r *Renderer) RenderText(ctx context.Context, view string, data any, opts ...RenderOption) (string, error) {
	m, err := bindings(data)
	if err != nil {
		return "", err
	}
	return r.renderText(view, m, r.options(ctx, opts))
}

func (r *Renderer) renderText(view string, m map[string]any, o renderOptions) (string, error) {
	raw, err := r.text.Render(view, m, o.blade...)
	if err != nil {
		return "", err
	}
	return normalizeText(strings.TrimLeft(raw, " \t\r\n\x00\v")), nil
}

// RenderMessage replaces a Laravel for Go message's view names with the
// rendered bodies, preserving the envelope, attachments, and metadata.
func (r *Renderer) RenderMessage(ctx context.Context, base lmail.Message, view string, data any, opts ...RenderOption) (lmail.Message, error) {
	h, t, err := r.Render(ctx, view, data, opts...)
	if err != nil {
		return base, err
	}
	if t == "" && h != "" {
		return base, ErrEmptyText
	}
	base.View, base.TextView, base.HTML, base.Text = "", "", h, t
	return base, nil
}
