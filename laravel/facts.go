package laravel

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"reflect"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/value"
	"go.laravel.com/auth"
	"go.laravel.com/head"
	"go.laravel.com/session"
	"go.laravel.com/urls"
	"go.laravel.com/view"
)

type facts struct {
	app     *installation
	ctx     context.Context
	session *session.Session
	errors  ErrorBag
	pending any // immediately consumed by the generated @let in an @if child scope
}

func (f *facts) bindings() map[string]any {
	return map[string]any{
		"blade_facts": map[string]any{
			"auth":       func(guard ...string) bool { return f.auth(false, guard...) },
			"guest":      func(guard ...string) bool { return f.auth(true, guard...) },
			"can":        func(ability any, subject ...any) bool { return f.gate(false, ability, subject...) },
			"cannot":     func(ability any, subject ...any) bool { return f.gate(true, ability, subject...) },
			"canany":     eval.HelperFunc(f.canAny),
			"env":        f.environment,
			"production": func() bool { return f.app.env == "production" },
			"bind":       f.bind,
			"bound":      func() any { v := f.pending; f.pending = nil; return v },
			"inject":     f.inject,
		},
		"errors":       f.errors.bindings(),
		"old":          f.old,
		"route":        f.route,
		"url":          func(path string) string { return urls.To(f.ctx, path) },
		"secure_url":   f.secureURL,
		"action":       f.action,
		"head":         f.head,
		"config":       func(key string, defaults ...any) any { return lookup(f.app.config, key, defaults) },
		"csrf_token":   f.token,
		"csrf_field":   f.csrf,
		"method_field": methodField,
		"auth_user":    view.Funcs(f.ctx)["user"].(func() any)(),
		"auth": func() map[string]any {
			return map[string]any{
				"id":    func() string { return auth.ID(f.ctx) },
				"check": func() bool { return f.auth(false) },
				"guest": func() bool { return f.auth(true) },
			}
		},
	}
}

func (f *facts) auth(guest bool, guards ...string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	if len(guards) > 1 {
		return false
	}
	name := "web"
	if len(guards) > 0 && guards[0] != "" {
		name = guards[0]
	}
	if check := f.app.guards[name]; check != nil {
		return check(f.ctx) != guest
	}
	if name != "web" {
		return false
	}
	return (auth.ID(f.ctx) != "") != guest
}

type ability interface {
	Allowed(context.Context) (bool, error)
}

func (f *facts) gate(negate bool, check any, subjects ...any) (ok bool) {
	// Laravel abilities panic on missing/mismatched typed guards, and custom
	// resolvers may do the same. Neither a panic nor error is a usable denial.
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	var allowed bool
	var err error
	switch check := check.(type) {
	case string:
		if f.app.gate == nil {
			return false
		}
		allowed, err = f.app.gate(f.ctx, check, subjects...)
	case ability:
		if len(subjects) > 0 {
			return false
		}
		allowed, err = check.Allowed(f.ctx)
	default:
		return false
	}
	return err == nil && allowed != negate
}

func (f *facts) canAny(ctx context.Context, b *budget.Budget, args []value.Value) (value.Value, error) {
	if len(args) == 0 {
		return value.Value{}, fmt.Errorf("%w: @canany expects abilities", goblade.ErrType)
	}
	if err := ctx.Err(); err != nil {
		return value.Value{}, err
	}
	count, at := indexedList(args[0].Unwrap())
	var subjects []any
	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			return value.Value{}, err
		}
		if err := b.ChargeIteration(); err != nil {
			return value.Value{}, err
		}
		if err := b.ChargeWork(1); err != nil {
			return value.Value{}, err
		}
		if i == 0 && len(args) > 1 {
			if err := b.ChargeWork(len(args) - 1); err != nil {
				return value.Value{}, err
			}
			subjects = make([]any, len(args)-1)
			for j, arg := range args[1:] {
				subjects[j] = arg.Unwrap()
			}
		}
		item := at(i)
		if err := ctx.Err(); err != nil {
			return value.Value{}, err
		}
		allowed := f.gate(false, item, subjects...)
		if err := ctx.Err(); err != nil {
			return value.Value{}, err
		}
		if allowed {
			return value.Wrap(true), nil
		}
	}
	return value.Wrap(false), nil
}

// indexedList exposes the existing argument without materializing another list.
func indexedList(v any) (int, func(int) any) {
	if ordered, ok := v.(value.Ordered); ok {
		return ordered.Len(), func(i int) any { _, item := ordered.At(i); return item.Unwrap() }
	}
	ref := reflect.ValueOf(v)
	if ref.Kind() == reflect.Slice || ref.Kind() == reflect.Array {
		return ref.Len(), func(i int) any { return ref.Index(i).Interface() }
	}
	return 1, func(int) any { return v }
}

func list(v any) []any {
	count, at := indexedList(v)
	out := make([]any, count)
	for i := range out {
		out[i] = at(i)
	}
	return out
}

func (f *facts) environment(patterns ...any) bool {
	for _, raw := range patterns {
		for _, item := range list(raw) {
			if pattern, ok := item.(string); ok {
				if match, _ := path.Match(pattern, string(f.app.env)); match {
					return true
				}
			}
		}
	}
	return false
}

func (f *facts) bind(kind, key string, bags ...string) bool {
	f.pending = nil
	switch kind {
	case "error":
		bag := f.errors
		if len(bags) > 0 {
			bag = bag.Bag(bags[0])
		}
		if !bag.Has(key) {
			return false
		}
		f.pending = bag.First(key)
	case "session":
		if f.session == nil {
			return false
		}
		f.pending = f.session.Get(key)
		if f.pending == nil {
			return false
		}
	case "context":
		values, _ := f.ctx.Value(contextKey{}).(map[string]any)
		v, exists := values[key]
		if !exists {
			return false
		}
		f.pending = v
	default:
		return false
	}
	return true
}

func (f *facts) inject(key string) (any, error) {
	v, ok := f.app.injections[key]
	if !ok {
		return nil, fmt.Errorf("blade: unregistered view dependency %q", key)
	}
	return v, nil
}

func (f *facts) old(key string, defaults ...any) any {
	if f.session != nil {
		if v, ok := f.session.OldInput(key); ok {
			return v
		}
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return nil
}

func lookup(values map[string]any, key string, defaults []any) any {
	if v, ok := values[key]; ok {
		return v
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return nil
}

func (f *facts) route(name string, params ...any) (string, error) {
	if len(params) == 1 {
		switch v := params[0].(type) {
		case map[string]any:
			params[0] = urls.Params(v)
		case value.Ordered:
			out := make(urls.Params, v.Len())
			for i := 0; i < v.Len(); i++ {
				key, item := v.At(i)
				k, ok := key.Unwrap().(string)
				if !ok {
					return "", fmt.Errorf("blade: route parameters must have names")
				}
				out[k] = item.Unwrap()
			}
			params[0] = out
		}
	}
	return urls.Route(f.ctx, name, params...)
}

func (f *facts) action(name string, params any, absolute ...bool) (string, error) {
	// Laravel for Go routes are named explicitly, not looked up by controller
	// class. Use that name as the stable action identifier.
	text, err := f.route(name, params)
	if err != nil || len(absolute) == 0 || absolute[0] {
		return text, err
	}
	u, err := url.Parse(text)
	if err != nil {
		return "", err
	}
	return u.RequestURI(), nil
}

func (f *facts) secureURL(target string, suffix ...any) (string, error) {
	u, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	if u.IsAbs() {
		return target, nil
	}
	u, err = url.Parse(urls.To(f.ctx, target))
	if err != nil {
		return "", err
	}
	u.Scheme = "https"
	if len(suffix) > 0 {
		raw := strings.TrimRight(u.EscapedPath(), "/")
		for _, entry := range list(suffix[0]) {
			part, ok := entry.(string)
			if !ok {
				return "", fmt.Errorf("blade: URL path segments must be strings")
			}
			raw += "/" + url.PathEscape(part)
		}
		p, err := url.PathUnescape(raw)
		if err != nil {
			return "", err
		}
		u.Path, u.RawPath = p, raw
	}
	return u.String(), nil
}

func (f *facts) head() (_ goblade.HTML, err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("blade: head() requires Laravel request metadata")
		}
	}()
	text, err := head.Render(f.ctx)
	if err != nil {
		return goblade.HTML{}, err
	}
	return goblade.TrustedHTML(text), nil // framework head renderer, not caller text
}

func (f *facts) token() string {
	if f.session == nil {
		return ""
	}
	return f.session.Token()
}

var escapeAttribute = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace

func (f *facts) csrf() goblade.HTML {
	token := f.token()
	if token == "" {
		return goblade.HTML{}
	}
	return goblade.TrustedHTML(`<input type="hidden" name="_token" value="` + escapeAttribute(token) + `" autocomplete="off">`)
}

func methodField(method string) goblade.HTML {
	return goblade.TrustedHTML(`<input type="hidden" name="_method" value="` + escapeAttribute(method) + `">`)
}

func renderCSRF(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
	f, err := directiveFacts(ctx)
	if err != nil {
		return goblade.HTML{}, err
	}
	return f.csrf(), nil
}

func renderMethod(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
	if len(ctx.Args) == 1 {
		if method, ok := ctx.Args[0].Value.(string); ok {
			return methodField(method), nil
		}
	}
	return goblade.HTML{}, fmt.Errorf("@method expects one string")
}
