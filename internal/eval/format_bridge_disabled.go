//go:build goblade_no_format

package eval

import "time"

// DefaultNamespaces returns an empty map when built with -tags goblade_no_format.
func DefaultNamespaces() map[string]Namespace {
	return map[string]Namespace{}
}

// NamespacesAt returns an empty map when built with -tags goblade_no_format.
func NamespacesAt(time.Time) map[string]Namespace {
	return map[string]Namespace{}
}

func (r *state) namespace(name string) (Namespace, bool) {
	if ns, ok := r.Namespaces[name]; ok {
		return ns, true
	}
	return nil, false
}

func (r *state) disabledNamespaceErr(name string) error {
	if !r.BuiltinNamespaces {
		return nil
	}
	switch name {
	case "php", "str", "number", "carbon", "js":
		return typeError("built-in helper namespace %q is disabled by the goblade_no_format build tag", name)
	default:
		return nil
	}
}
