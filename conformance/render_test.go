package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/pagination"
	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/php"
)

type alert struct {
	Type    string `blade:"type"`
	Message string `blade:"message"`
}

func (a *alert) ShouldRender() bool { return a.Message != "" }
func (*alert) View() string         { return "components.alert" }
func (a *alert) IsError() bool      { return a.Type == "error" }

func fixtureOptions(views map[string]string, setup fixtureSetup) []goblade.Option {
	namespaced := make(map[string]string)
	for name, source := range views {
		if local, ok := strings.CutPrefix(name, "packages."); ok {
			namespaced[local] = source
		}
	}
	root := goblade.MemoryLoader(views)
	loader := goblade.ChainLoader([]goblade.Loader{root}, map[string]goblade.Loader{
		"fixture":      goblade.MemoryLoader(namespaced),
		"fixtureviews": root,
		"pagination":   pagination.Views(),
	})
	options := []goblade.Option{goblade.WithLoader(loader),
		goblade.WithClock(func() time.Time { return oracleTime }),
		goblade.WithCondition("weekend", func(ctx *goblade.DirectiveContext) (bool, error) {
			if len(ctx.Args) != 1 {
				return false, fmt.Errorf("@weekend expects one day")
			}
			return weekend(ctx.Args[0].Value), nil
		}),
		goblade.WithShare("weekend", weekend),
		goblade.WithShare("pow", math.Pow),
		goblade.WithShare("icon_tint", func(icon string) string {
			if icon == "🌍" {
				return "blue"
			}
			return "neutral"
		}),
		goblade.WithDirectiveFunc("money", fixtureMoney),
		goblade.WithDirectiveFunc("fixtureRow", fixtureRow),
		goblade.WithComponent("wp10-icon", func(*goblade.ComponentContext) (goblade.Component, error) {
			return &fixtureIcon{ink: "navy"}, nil
		}),
		goblade.WithComponent("wp10-inline", func(ctx *goblade.ComponentContext) (goblade.Component, error) {
			secret, _ := ctx.Props["secret"].(string)
			return &fixtureInline{secret: secret}, nil
		}),
		goblade.WithComponent("wp10-closure", func(*goblade.ComponentContext) (goblade.Component, error) {
			return &fixtureClosure{}, nil
		}),
		goblade.WithComponent("alert", func(*goblade.ComponentContext) (goblade.Component, error) {
			return &alert{Type: "info"}, nil
		}),
	}
	if setup.Register == "extensions" {
		options = append(options,
			goblade.WithPrecompiler(prepareExtensionSource),
			goblade.WithEchoSourceTransform(func(expr string) (string, error) {
				if strings.TrimSpace(expr) == "echo_source" {
					return "'ECHO_SOURCE_REWRITTEN'", nil
				}
				return expr, nil
			}),
			goblade.WithDirectiveFunc("pair", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
				if len(ctx.Args) != 2 {
					return goblade.HTML{}, fmt.Errorf("@pair expects two values")
				}
				return goblade.TrustedHTML(fmt.Sprint(ctx.Args[0].Value) + ":" + fmt.Sprint(ctx.Args[1].Value)), nil
			}),
			goblade.WithDirectiveFunc("badge", func(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
				if len(ctx.Args) != 1 {
					return goblade.HTML{}, fmt.Errorf("@badge expects one value")
				}
				return goblade.TrustedHTML("<b>" + html.EscapeString(fmt.Sprint(ctx.Args[0].Value)) + "</b>"), nil
			}),
			goblade.WithCreator("widgets.*", func(goblade.ViewContext) (map[string]any, error) {
				return map[string]any{"label": "created"}, nil
			}),
			goblade.WithComposer("widgets.*", func(ctx goblade.ViewContext) (map[string]any, error) {
				label, _ := ctx.Lookup("label")
				return map[string]any{"label": fmt.Sprint(label) + " and composed", "amount": fixtureAmount{100}.String()}, nil
			}),
		)
	}
	if setup.translator != nil {
		options = append(options, goblade.WithTranslator(setup.translator))
	}
	if setup.DoubleEncode != nil && !*setup.DoubleEncode {
		options = append(options, goblade.WithoutDoubleEncoding())
	}
	for _, prepended := range setup.prependedViews {
		options = append(options, goblade.WithPrependedLoader(goblade.MemoryLoader(prepended)))
	}
	return options
}

func renderFixture(views map[string]string, data map[string]any, setup fixtureSetup) (string, error) {
	return renderFixtureWith(views, data, setup, nil, nil)
}

func renderFixtureWith(views map[string]string, data map[string]any, setup fixtureSetup, extra []goblade.Option, stats *goblade.CompiledStats) (string, error) {
	e := goblade.New(append(fixtureOptions(views, setup), extra...)...)
	bindPaginators(context.Background(), data, e)
	opts := []goblade.RenderOption{goblade.StrictMissingKeys(setup.ExpectedError == "ErrorException"), goblade.WithCompiledStats(stats)}
	if setup.SharedSectionViews != nil {
		state := goblade.NewRenderState(goblade.WithSharedSections())
		opts = append(opts, goblade.WithRenderState(state))
		var out strings.Builder
		for _, view := range setup.SharedSectionViews {
			part, err := e.Render(view, data, opts...)
			if err != nil {
				return "", err
			}
			out.WriteString(part)
		}
		mainPart, err := e.Render("template", data, opts...)
		if err != nil {
			return "", err
		}
		out.WriteString(mainPart)
		return out.String(), nil
	}
	if setup.Sections {
		sections, err := e.RenderSectionList("template", data, opts...)
		if err != nil {
			return "", err
		}
		pairs := make([][2]string, 0, len(sections))
		for _, section := range sections {
			pairs = append(pairs, [2]string{section.Name, section.Text})
		}
		var out bytes.Buffer
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		err = encoder.Encode(pairs)
		return strings.TrimSuffix(out.String(), "\n"), err
	}
	if setup.FragmentIf == nil || *setup.FragmentIf {
		if setup.Fragment != nil {
			return e.RenderFragment("template", *setup.Fragment, data, opts...)
		}
		if len(setup.Fragments) != 0 {
			var names []string
			if err := json.Unmarshal(setup.Fragments, &names); err != nil {
				return "", err
			}
			return e.RenderFragments("template", names, data, opts...)
		}
	}
	return e.Render("template", data, opts...)
}

func errorClass(err error) string {
	var diagnostic *goblade.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, goblade.ErrSyntax):
		return "ParseError"
	case errors.Is(err, goblade.ErrMissingView):
		return "InvalidArgumentException"
	case errors.Is(err, goblade.ErrMissingKey):
		return "ErrorException"
	case errors.Is(err, goblade.ErrJSONEncoding):
		return "JsonException"
	case errors.As(err, &diagnostic):
		switch {
		case diagnostic.Message == "division by zero":
			return "DivisionByZeroError"
		case strings.Contains(diagnostic.Message, "separator") && strings.Contains(diagnostic.Message, "empty"),
			strings.Contains(diagnostic.Message, "greater than or equal to 0"):
			return "ValueError"
		}
	}
	return ""
}

func weekend(day any) bool {
	s, _ := day.(string)
	return s == "Sat" || s == "Sun"
}

func fixtureMoney(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
	if len(ctx.Args) != 1 {
		return goblade.HTML{}, fmt.Errorf("@money expects one amount")
	}
	n, err := strconv.ParseFloat(fmt.Sprint(ctx.Args[0].Value), 64)
	if err != nil {
		return goblade.HTML{}, err
	}
	text, err := php.NumberFormat(format.Float(n), 2)
	return goblade.TrustedHTML(text + " €"), err
}

func fixtureRow(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
	if len(ctx.Args) != 1 {
		return goblade.HTML{}, fmt.Errorf("@fixtureRow expects one data map")
	}
	entries, err := ctx.Entries(0)
	if err != nil {
		return goblade.HTML{}, err
	}
	data := make(map[string]any, len(entries))
	for _, entry := range entries {
		name, ok := entry.Key.(string)
		if !ok {
			return goblade.HTML{}, fmt.Errorf("@fixtureRow requires string keys")
		}
		data[name] = entry.Value
	}
	return ctx.IncludeView("row", data)
}

type fixtureIcon struct {
	Size string `blade:"size"`
	ink  string
}

func (*fixtureIcon) ShouldRender() bool { return true }
func (f *fixtureIcon) Ink() string      { return f.ink }
func (*fixtureIcon) Template() string {
	return `<svg width="{{ size }}" {{ attributes.Merge({}) }} data-ink="{{ Ink() }}">{{ slot }}</svg>`
}

type fixtureInline struct {
	Label  string `blade:"label"`
	secret string
}

func (f *fixtureInline) ShouldRender() bool { return f.secret != "skip" }
func (f *fixtureInline) LabelText() string  { return strings.ToUpper(f.Label) }
func (*fixtureInline) Template() string {
	return "<i>{{ LabelText() }}:{{ hidden ?? 'hidden' }}:{{ slot }}</i>"
}

type fixtureClosure struct {
	Label string `blade:"label"`
}

func (*fixtureClosure) ShouldRender() bool { return true }
func (*fixtureClosure) Template() string   { return "<b>{{ label }}:{{ slot }}</b>" }

type fixtureAmount struct{ cents int }

func (f fixtureAmount) String() string { return fmt.Sprintf("<%d>", f.cents) }

// The oracle registers a whole-source replacement, then a second replacement
// after masking raw blocks. Match only the raw blocks used in this fixture.
var extensionSource = regexp.MustCompile(`(?s)@verbatim.*?@endverbatim|@code.*?@endcode|WP14_PREPARED`)

func prepareExtensionSource(source goblade.Source) (string, error) {
	prepared := strings.ReplaceAll(source.Text, "WP14_ORIGINAL", "WP14_PREPARED")
	return extensionSource.ReplaceAllStringFunc(prepared, func(part string) string {
		if part == "WP14_PREPARED" {
			return "WP14_COMPILED"
		}
		return part
	}), nil
}
