package check

import (
	"context"
	"fmt"
	goast "go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"

	"golang.org/x/tools/go/packages"
)

func dataScope(t types.Type) *scope {
	s := child(nil)
	if t == nil {
		return s
	}
	switch dt := under(peel(typed(t)).t).(type) {
	case *types.Map:
		if stringlike(typed(dt.Key())) {
			v := typed(dt.Elem())
			s.fallback = &v
		}
	case *types.Struct:
		for k, v := range fields(t, false) {
			v.addr = false
			s.set(k, v, false)
		}
	case *types.Interface:
		v := dynamic
		s.fallback = &v
	}
	return s
}

func (a *analyzer) discover(ctx context.Context) error {
	mode := packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports
	return a.discoverPackages(&packages.Config{Mode: mode, Dir: a.cfg.Dir, Context: ctx})
}

func (a *analyzer) discoverPackages(config *packages.Config) error {
	pkgs, err := packages.Load(config, a.cfg.Packages...)
	if err != nil {
		return fmt.Errorf("load Go packages: %w", err)
	}
	if len(pkgs) == 0 {
		return fmt.Errorf("no Go packages match %v", a.cfg.Packages)
	}
	if a.codegen != nil {
		a.codegen.Packages = pkgs
	}
	a.cfg.Directives = maps.Clone(a.cfg.Directives)
	a.cfg.Components = maps.Clone(a.cfg.Components)
	if a.cfg.Directives == nil {
		a.cfg.Directives = map[string]string{}
	}
	if a.cfg.Components == nil {
		a.cfg.Components = map[string]string{}
	}
	for _, p := range pkgs {
		if p.Imports[corePath+"/laravel"] != nil {
			a.cfg.Laravel = true
		}
		if len(p.Errors) > 0 {
			return fmt.Errorf("load Go packages: %s", p.Errors[0])
		}
		if p.TypesInfo == nil {
			continue
		}
		for _, file := range p.Syntax {
			trusted := trustedViewKeys(p.TypesInfo, file)
			goast.Inspect(file, func(n goast.Node) bool {
				call, ok := n.(*goast.CallExpr)
				if !ok {
					return true
				}
				fn, ok := calleeObject(p.TypesInfo, call.Fun).(*types.Func)
				if !ok || fn.Pkg() == nil {
					return true
				}
				sig := fn.Signature()
				viewIdx, dataOffset := 0, 1
				region := fn.Name() == "RenderRegion"
				switch fn.Pkg().Path() {
				case corePath:
					if sig.Recv() == nil {
						a.discoverRegistration(p.TypesInfo, fn.Name(), call.Args)
						return true
					}
					if !named(peel(typed(sig.Recv().Type())).t, corePath, "Engine") {
						return true
					}
					switch fn.Name() {
					case "Render", "RenderSections", "RenderSectionList":
					case "RenderTo", "RenderContext":
						viewIdx = 1
					case "RenderRegion", "RenderFragment", "RenderFragments":
						dataOffset = 2
					default:
						return true
					}
					if sel, ok := goast.Unparen(call.Fun).(*goast.SelectorExpr); ok {
						if selection := p.TypesInfo.Selections[sel]; selection != nil && selection.Kind() == types.MethodExpr {
							viewIdx++
						}
					}
				case corePath + "/laravel":
					if sig.Recv() != nil || fn.Name() != "View" && fn.Name() != "Render" && !region {
						return true
					}
					a.cfg.Laravel = true
					viewIdx = 1
					if region {
						dataOffset = 2
					}
				default:
					return true
				}
				dataIdx := viewIdx + dataOffset
				if len(call.Args) <= dataIdx {
					return true
				}
				arg := call.Args[viewIdx]
				name := p.TypesInfo.Types[arg].Value
				if region {
					if id, ok := goast.Unparen(arg).(*goast.Ident); ok {
						name = trusted[p.TypesInfo.Uses[id]]
					}
				}
				if name == nil || name.Kind() != constant.String {
					a.goSite(p, arg, "", OutcomeDynamic, "view-dynamic", "render view name is determined at runtime")
					return true
				}
				key := constant.StringVal(name)
				if _, ok := a.sources[key]; !ok {
					a.goSite(p, arg, key, OutcomeInvalid, "unknown-view", fmt.Sprintf("unknown view %q", key))
					return true
				}
				data := call.Args[dataIdx]
				s := dataScope(p.TypesInfo.TypeOf(data))
				if m, ok := goast.Unparen(data).(*goast.CompositeLit); ok {
					if mt, ok := under(p.TypesInfo.TypeOf(m)).(*types.Map); ok && stringlike(typed(mt.Key())) {
						s.fallback = nil
						for _, e := range m.Elts {
							kv, ok := e.(*goast.KeyValueExpr)
							if !ok {
								continue
							}
							v := p.TypesInfo.Types[kv.Key].Value
							if v == nil || v.Kind() != constant.String {
								f := typed(mt.Elem())
								s.fallback = &f
								continue
							}
							val := typed(types.Default(p.TypesInfo.TypeOf(kv.Value)))
							if _, ok := under(mt.Elem()).(*types.Interface); !ok {
								val = typed(mt.Elem())
							}
							if id, ok := goast.Unparen(kv.Value).(*goast.Ident); ok && p.TypesInfo.Uses[id] == types.Universe.Lookup("nil") {
								val = nilTerm
							}
							s.set(constant.StringVal(v), val, false)
						}
					}
				}
				a.discovered[key] = append(a.discovered[key], s)
				a.goSite(p, arg, key, OutcomeValid, "view", "resolved render target")
				return true
			})
		}
	}
	return nil
}

// trustedViewKeys recognizes local capability bindings from a literal
// Engine.TrustedView call. Reassigned or address-taken bindings remain opaque.
func trustedViewKeys(info *types.Info, file *goast.File) map[types.Object]constant.Value {
	keys := map[types.Object]constant.Value{}
	written := map[types.Object]bool{}
	mark := func(x goast.Expr) {
		if id, ok := goast.Unparen(x).(*goast.Ident); ok {
			written[info.Uses[id]] = true
		}
	}
	goast.Inspect(file, func(n goast.Node) bool {
		switch x := n.(type) {
		case *goast.UnaryExpr:
			if x.Op == token.AND {
				mark(x.X)
			}
		case *goast.RangeStmt:
			if x.Key != nil {
				mark(x.Key)
			}
			if x.Value != nil {
				mark(x.Value)
			}
		case *goast.AssignStmt:
			for _, lhs := range x.Lhs {
				mark(lhs)
			}
			if x.Tok != token.DEFINE || len(x.Lhs) != 2 || len(x.Rhs) != 1 {
				break
			}
			id, ok := x.Lhs[0].(*goast.Ident)
			if !ok || info.Defs[id] == nil {
				break
			}
			call, ok := goast.Unparen(x.Rhs[0]).(*goast.CallExpr)
			if !ok {
				break
			}
			fn, ok := calleeObject(info, call.Fun).(*types.Func)
			if !ok || fn.Name() != "TrustedView" || fn.Pkg() == nil || fn.Pkg().Path() != corePath {
				break
			}
			recv := fn.Signature().Recv()
			if recv != nil && named(peel(typed(recv.Type())).t, corePath, "Engine") && len(call.Args) > 0 {
				keys[info.Defs[id]] = info.Types[call.Args[len(call.Args)-1]].Value
			}
		}
		return true
	})
	for obj := range written {
		delete(keys, obj)
	}
	return keys
}

func calleeObject(info *types.Info, x goast.Expr) types.Object {
	switch e := goast.Unparen(x).(type) {
	case *goast.SelectorExpr:
		return info.Uses[e.Sel]
	case *goast.Ident:
		return info.Uses[e]
	}
	return nil
}

func (a *analyzer) goSite(p *packages.Package, n goast.Node, key string, o Outcome, code, msg string) {
	at, end := p.Fset.PositionFor(n.Pos(), false), p.Fset.PositionFor(n.End(), false)
	d := Diagnostic{Outcome: o, Code: code, Message: msg, View: key, File: at.Filename, Line: at.Line, Column: at.Column, Start: at.Offset, End: end.Offset}
	a.record(d)
}

func overlay(dst, src *scope) {
	if src == nil {
		return
	}
	maps.Copy(dst.names, src.names)
	if src.fallback != nil {
		dst.fallback, dst.assumedFallback = src.fallback, src.assumedFallback
	}
}

// Only literal registration names are discovered. Callbacks are never invoked.
func (a *analyzer) discoverRegistration(info *types.Info, fn string, args []goast.Expr) {
	if len(args) == 0 {
		return
	}
	constString := func(e goast.Expr) (string, bool) {
		x := info.Types[e].Value
		if x != nil && x.Kind() == constant.String {
			return constant.StringVal(x), true
		}
		return "", false
	}
	name, ok := constString(args[0])
	if !ok {
		return
	}
	if a.codegen != nil {
		d := a.codegen
		switch fn {
		case "WithShare", "WithComponent", "WithCondition", "WithDirective", "WithDirectiveFunc", "WithBlockDirective", "WithLazyBlockDirective", "WithRegion", "WithRegionHandler", "WithTagNamespace":
			r := Registration{Kind: fn, Name: name}
			for _, arg := range args[1:] {
				param := RegistrationArg{Type: info.TypeOf(arg)}
				if x, ok := constString(arg); ok {
					param.String = &x
				}
				r.Args = append(r.Args, param)
			}
			d.Registrations = append(d.Registrations, r)
		}
		switch fn {
		case "WithCondition":
			d.Conditions[name] = true
		case "WithRegion", "WithRegionHandler":
			if len(args) > 1 && name != "region" {
				if end, ok := constString(args[1]); ok {
					d.Regions[name] = end
				}
			}
		case "WithTagNamespace":
			if len(args) > 1 {
				if prefix, ok := constString(args[1]); ok {
					d.Namespaces[name] = prefix
				}
			}
		}
	}
	switch fn {
	case "WithDirective", "WithDirectiveFunc", "WithBlockDirective", "WithLazyBlockDirective":
		end := ""
		if fn == "WithBlockDirective" || fn == "WithLazyBlockDirective" {
			if len(args) < 2 {
				return
			}
			end, ok = constString(args[1])
			if !ok {
				return
			}
		}
		if _, explicit := a.cfg.Directives[name]; !explicit {
			a.cfg.Directives[name] = end
		}
	case "WithShare":
		if len(args) > 1 {
			t := info.TypeOf(args[1])
			if t != nil {
				if b, ok := t.(*types.Basic); ok && b.Info()&types.IsUntyped != 0 {
					t = types.Default(t)
				}
				if b, ok := t.(*types.Basic); ok && (b.Kind() == types.Invalid || b.Kind() == types.UntypedNil) {
					t = nil
				}
			}
			if a.shared == nil {
				a.shared = map[string]types.Type{}
				a.sharedConflict = map[string]bool{}
			}
			if prev, exists := a.shared[name]; exists {
				if prev == nil || t == nil || !types.Identical(prev, t) {
					a.shared[name] = nil
					a.sharedConflict[name] = true
				}
			} else if !a.sharedConflict[name] {
				a.shared[name] = t
			}
		}
	case "WithComponent":
		if _, explicit := a.cfg.Components[name]; !explicit {
			a.cfg.Components[name] = ""
		}
	}
}
