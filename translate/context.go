package translate

import "context"

type localeKey struct{}

// WithLocale sets a request's locale without changing a shared translator,
// e.g. ctx = WithLocale(ctx, "nl").
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, localeKey{}, locale)
}

// LocaleFromContext returns the locale set by WithLocale, or "" when absent.
func LocaleFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	locale, _ := ctx.Value(localeKey{}).(string)
	return locale
}
