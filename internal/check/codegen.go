package check

import (
	"go/types"

	"golang.org/x/tools/go/packages"
)

// Registration ties a literal name and kind to the ordered argument signatures.
type Registration struct {
	Kind, Name string
	Args       []RegistrationArg
}

// RegistrationArg records a static type and, if present, a literal string value.
type RegistrationArg struct {
	Type   types.Type
	String *string
}

// Discovery is the statically discoverable host surface shared with goblade build.
type Discovery struct {
	Packages                                    []*packages.Package
	Bindings                                    map[string]map[string]types.Type
	Shared                                      map[string]types.Type
	Types                                       []types.Type
	Directives, Components, Regions, Namespaces map[string]string
	Conditions                                  map[string]bool
	Registrations                               []Registration
}

// Discover finds registered directives and render data without running host code.
func Discover(config *packages.Config, patterns, views []string) (Discovery, error) {
	out := Discovery{Bindings: map[string]map[string]types.Type{}, Shared: map[string]types.Type{}, Conditions: map[string]bool{}, Regions: map[string]string{}, Namespaces: map[string]string{}}
	a := analyzer{cfg: Config{Packages: patterns}, sources: map[string]*source{}, discovered: map[string][]*scope{}, seen: map[Diagnostic]bool{}, codegen: &out}
	for _, key := range views {
		a.sources[key] = &source{}
	}
	if err := a.discoverPackages(config); err != nil {
		return out, err
	}
	out.Directives, out.Components = a.cfg.Directives, a.cfg.Components
	for name, t := range a.shared {
		out.Shared[name] = t
		if t != nil {
			out.Types = append(out.Types, t)
		}
	}
	for view, scopes := range a.discovered {
		bindings := map[string]types.Type{}
		for _, s := range scopes {
			for name, b := range s.names {
				t := b.value.t
				if t != nil {
					out.Types = append(out.Types, t)
				}
				if seen, ok := bindings[name]; ok && (seen == nil || t == nil || !types.Identical(seen, t)) {
					bindings[name] = nil
				} else {
					bindings[name] = t
				}
			}
		}
		out.Bindings[view] = bindings
	}
	return out, nil
}
