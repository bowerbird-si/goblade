// Package goblade renders Blade templates with Go-first expressions.
//
// Construct an Engine with New and a Loader, then reuse it across requests.
// Render returns a string. RenderTo writes only after the template succeeds.
// RenderString accepts trusted inline template source.
//
// Templates and registered callbacks are application code, not a sandbox.
// Ordinary echoes escape HTML text. Use TrustedHTML only for application-owned
// or independently sanitized markup, and validate URLs in their own context.
//
// Community package, not affiliated with Laravel.
package goblade
