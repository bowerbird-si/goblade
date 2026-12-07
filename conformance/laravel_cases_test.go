package conformance

import "strings"

// Adapter fixtures run through a real Laravel request and the same public
// response builder applications use. Standalone fixtures keep their original host.
func laravelCase(id string) bool {
	if group, name, ok := strings.Cut(id, "/"); ok && group == "compiler-whitespace" {
		for _, prefix := range []string{"auth", "can", "canany", "cannot", "context", "csrf-method", "env-production", "errors", "guest", "inject", "session", "vite"} {
			if strings.HasPrefix(name, prefix+"-") {
				return true
			}
		}
	}
	switch id {
	case "compiler/directive-adjacency-argumentless-echo",
		"compiler/directive-nbsp-before-arguments-is-text",
		"compiler/literal-at-non-ascii-word-boundaries",
		"compiler/method-field-uses-oracle-bytes",
		"directives/auth-alternate",
		"directives/can-elsecan",
		"directives/canany-elsecanany",
		"directives/cannot-elsecannot",
		"directives/context-hit",
		"directives/context-miss",
		"directives/csrf-token",
		"directives/env-list",
		"directives/error-bag",
		"directives/guest-alternate",
		"directives/inject",
		"directives/old-fallback",
		"directives/session-hit",
		"directives/session-miss",
		"directives/vite-manifest",
		"directives/vite-react-refresh-hot",
		"examples/j01-csrf-method-spoofing-old-input-and-errors",
		"examples/j02-auth-and-abilities",
		"examples/j03-environment-and-session-flashes",
		"examples/m02-pagination",
		"examples/n02-a-settings-form-with-components-errors-and-old-input",
		"issue-93/implicit-context-value",
		"issue-93/implicit-errors",
		"issue-93/implicit-message",
		"issue-93/implicit-session-key",
		"issue-93/implicit-session-value",
		"spec-by-example/e18-auth-context",
		"spec-by-example/e19-inject-use",
		"spec-by-example/e20-forms",
		"spec-syntax/06-header",
		"spec-syntax/12-route",
		"wp23/urls-auth",
		"wp23/vite-build-directory":
		return true
	}
	return false
}
