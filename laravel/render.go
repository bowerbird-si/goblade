package laravel

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/bowerbird-si/goblade"
	gobladeMail "github.com/bowerbird-si/goblade/mail"
	lmail "go.laravel.com/mail"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

// View prepares a Blade response, for example
// blade.View(r, "account", data).WithStatus(200).ToResponse().
func View(ctx context.Context, name string, data map[string]any, opts ...goblade.RenderOption) *ViewResponse {
	return &ViewResponse{ctx: ctx, name: name, data: copyData(data), opts: slices.Clone(opts), response: web.HTML("")}
}

// ViewResponse is a request-local builder, for example View(r, "home", nil).
// Configure it before returning its underlying Laravel response.
type ViewResponse struct {
	ctx            context.Context
	name, fragment string
	selectFragment bool
	data           map[string]any
	errs           errorSet
	err            error
	opts           []goblade.RenderOption
	response       *web.Response
	started        bool
}

// With sets view data, for example v.With("title", "Account").
func (v *ViewResponse) With(key string, value any) *ViewResponse {
	v.data[key] = value
	return v
}

// WithErrors merges errors into this view only, for example v.WithErrors(invalid).
// It does not flash them back to the session.
func (v *ViewResponse) WithErrors(invalid *web.InputError) *ViewResponse {
	if invalid != nil && v.err == nil {
		ctx := v.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		name := cmp.Or(invalid.Bag, session.DefaultBag)
		v.err = v.errs.merge(ctx, name, invalid.Fields)
	}
	return v
}

// WithFragment selects a capture, for example v.WithFragment("results").
func (v *ViewResponse) WithFragment(name string) *ViewResponse {
	v.fragment, v.selectFragment = name, true
	return v
}

// WithStatus sets the HTTP response status, for example v.WithStatus(422).
func (v *ViewResponse) WithStatus(code int) *ViewResponse {
	v.response.WithStatus(code)
	return v
}

// WithHeader sets a response header, for example v.WithHeader("Cache-Control", "no-store").
func (v *ViewResponse) WithHeader(key, value string) *ViewResponse {
	v.response.WithHeader(key, value)
	return v
}

// ToResponse returns the underlying Laravel response. Laravel renders it
// during finalization, for example return blade.View(r, "home", nil).ToResponse().
func (v *ViewResponse) ToResponse() *web.Response {
	if !v.started {
		v.started = true
		v.response.Then(func(r *web.Request, res *web.Response) error {
			ctx := v.ctx
			if ctx == nil {
				ctx = r
			}
			if v.err != nil {
				return v.err
			}
			app, err := installed(ctx)
			if err != nil {
				return err
			}
			bindings, opts, err := app.prepare(ctx, r, v.data, v.errs.bags, v.opts)
			if err != nil {
				return err
			}
			if v.selectFragment {
				opts = append(opts, goblade.WithFragment(v.fragment))
			}
			out, err := app.engine.Render(v.name, bindings, opts...)
			if err != nil {
				return err
			}
			res.Body = []byte(out)
			if observer, ok := ctx.Value(observerKey{}).(Observer); ok && observer != nil {
				observer(res, v.name, v.fragment, v.selectFragment, v.data, out)
			}
			return nil
		})
	}
	return v.response
}

// Render renders a Blade view without an HTTP response, for example
// blade.Render(r, "account", data, goblade.WithFragment("details")).
func Render(ctx context.Context, name string, data map[string]any, opts ...goblade.RenderOption) (string, error) {
	app, err := installed(ctx)
	if err != nil {
		return "", err
	}
	bindings, opts, err := app.prepare(ctx, nil, data, nil, opts)
	if err != nil {
		return "", err
	}
	return app.engine.Render(name, bindings, opts...)
}

// RenderRegion independently renders a catalogue region with the same request
// facts as View, for example blade.RenderRegion(r, account, "cart", data).
func RenderRegion(ctx context.Context, key goblade.TrustedViewKey, region string, data map[string]any, opts ...goblade.RenderOption) (string, error) {
	app, err := installed(ctx)
	if err != nil {
		return "", err
	}
	bindings, opts, err := app.prepare(ctx, nil, data, nil, opts)
	if err != nil {
		return "", err
	}
	return app.engine.RenderRegion(key, region, bindings, opts...)
}

// RenderMail renders both Markdown mail bodies using the installed Blade
// application, for example RenderMail(r, message, "mail.receipt", data).
// Pass the returned message to Laravel's mailer for sending or queueing.
func RenderMail(ctx context.Context, base lmail.Message, view string, data map[string]any, opts ...gobladeMail.RenderOption) (lmail.Message, error) {
	app, err := installed(ctx)
	if err != nil {
		return base, err
	}
	// Mail templates have their own scope: HTTP view helpers such as head
	// and url would shadow the mail layout slot and caller's data.
	return app.mail.RenderMessage(ctx, base, view, data, opts...)
}

func requestFromContext(ctx context.Context) *web.Request {
	if r, ok := ctx.(*web.Request); ok {
		return r
	}
	r, _ := ctx.Value(requestKey{}).(*web.Request)
	return r
}

func copyData(data map[string]any) map[string]any {
	out := make(map[string]any, len(data))
	maps.Copy(out, data)
	return out
}

// Observer receives exact response identity and short-lived render inputs.
// For example, a test recorder can snapshot data immediately after rendering.
// The observer must not mutate the response or data, or retain borrowed data.
type Observer func(response *web.Response, name, fragment string, selected bool, data map[string]any, output string)

type observerKey struct{}

// WithObserver adds an opt-in render observer to the caller's context,
// for example via r.WithContext(blade.WithObserver(r.Context(), record)).
func WithObserver(ctx context.Context, observer Observer) context.Context {
	return context.WithValue(ctx, observerKey{}, observer)
}

type factsKey struct{}

func (app *installation) prepare(ctx context.Context, fallback *web.Request, data map[string]any, in map[string]*indexedErrors, opts []goblade.RenderOption) (map[string]any, []goblade.RenderOption, error) {
	r := requestFromContext(ctx)
	if r == nil {
		r = fallback
	}
	f := &facts{ctx: ctx, app: app}
	if r != nil && r.HasSession() {
		f.session = r.Session()
	}
	var err error
	f.errors, err = errorsFor(ctx, f.session, in)
	if err != nil {
		return nil, nil, err
	}
	opts = append(slices.Clone(opts), goblade.WithContext(context.WithValue(ctx, factsKey{}, f)))
	bindings := data
	copied := false
	for name, value := range f.bindings() {
		opts = append(opts, goblade.WithRenderShare(name, value))
		// Keep the adapter's reserved helper names authoritative over root data.
		if _, collision := bindings[name]; collision {
			if !copied {
				bindings = maps.Clone(data)
				copied = true
			}
			delete(bindings, name)
		}
	}
	return bindings, opts, nil
}

func directiveFacts(ctx *goblade.DirectiveContext) (*facts, error) {
	f, ok := ctx.Context.Value(factsKey{}).(*facts)
	if !ok {
		return nil, fmt.Errorf("blade: render this directive through the Laravel adapter")
	}
	return f, nil
}
