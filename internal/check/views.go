package check

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
)

func (a *analyzer) globals() *scope {
	s := child(nil)
	for name, t := range a.shared {
		if t != nil {
			s.set(name, typed(t), false)
		} else {
			s.set(name, dynamic, false)
		}
	}
	for name, t := range a.cfg.Globals {
		s.set(name, typed(t), false)
	}
	return s
}
func (a *analyzer) view(key string, parent, data *scope, ancestors []map[string]term, input htmlContext) {
	src := a.sources[key]
	if src == nil || src.tree == nil {
		return
	}
	a.reached[key] = true
	s := child(parent)
	overlay(s, dataScope(a.cfg.ViewTypes[key]))
	overlay(s, data)
	for n, t := range a.cfg.Bindings[key] {
		s.set(n, typed(t), false)
	}
	if data == nil && a.cfg.ViewTypes[key] == nil && a.cfg.Bindings[key] == nil && !src.components && parent.parent == nil {
		v := dynamic
		s.fallback, s.assumedFallback = &v, true
	}
	if src.components && len(ancestors) == 0 && data == nil {
		s.set("slot", term{tag: "slot"}, false)
		s.set("attributes", term{tag: "attributes"}, false)
		v := dynamic
		s.fallback, s.assumedFallback = &v, true
	}
	for _, done := range a.contexts[key] {
		if done.html == input && equivalentScopes(done.scope, s) && equivalentFrames(done.ancestors, ancestors) {
			if done.hadIssues {
				a.issues++ // Findings are already recorded, but this call was not proven valid.
			}
			return
		}
	}
	if a.active[key] || len(a.active) >= 64 || a.visits[key] >= 64 {
		a.add(src, src.tree.Span, OutcomeDynamic, "view-recursion", "view has a recursive or highly variable render context", "")
		return
	}
	a.active[key] = true
	a.visits[key]++
	defer delete(a.active, key)
	entry := snapshotScope(s)
	w := walker{a: a, source: src, htmlInput: input, ancestors: ancestors, echoValues: map[int]term{}, fields: map[types.Type]map[string]term{}, closures: map[*ast.Expr]bool{}, queuedClosures: map[*ast.Expr]bool{}, calledClosures: map[*ast.Expr]bool{}}
	start := a.issues
	w.nodes(s, src.tree.Nodes)
	for i := 0; i < len(w.closureTerms); i++ {
		f := w.closureTerms[i]
		if w.calledClosures[f.closure] {
			continue
		}
		args := make([]term, len(f.closure.Params))
		for i := range args {
			args[i] = dynamic
		}
		w.callClosure(f.closure.Span, f, args, false)
	}
	for i := len(w.pendingLayouts) - 1; i >= 0; i-- {
		layout := w.pendingLayouts[i]
		w.viewDirective(s, layout)
	}
	w.htmlOutput()
	if start == a.issues {
		w.valid(src.tree.Span, "template", "checked template")
	}
	// Replaying a cached check must not suppress conservative invalidation
	// of writable bindings in an include's caller.
	if equivalentScopes(entry.parent, parent) {
		a.contexts[key] = append(a.contexts[key], viewContext{input, entry, ancestors, start != a.issues})
	}
}

func camel(n string) string {
	h, rest, found := strings.Cut(n, "-")
	if !found {
		return n
	}
	var b strings.Builder
	b.WriteString(h)
	for p := range strings.SplitSeq(rest, "-") {
		if p != "" {
			c := p[0]
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			b.WriteByte(c)
			b.WriteString(p[1:])
		}
	}
	return b.String()
}

func candidates(name string) []string {
	ns, local, ok := strings.Cut(name, "::")
	if !ok {
		local = ns
		ns = ""
	} else {
		ns += "::"
	}
	base := ns + "components." + local
	own := local[strings.LastIndex(local, ".")+1:]
	if ns == "" {
		return []string{base, base + ".index", base + "." + own}
	}
	return []string{base, ns + local, base + ".index", ns + local + ".index", base + "." + own, ns + local + "." + own}
}
func (a *analyzer) component(name string) (string, bool) {
	if key, ok := a.cfg.Components[name]; ok {
		return key, true
	}
	for _, k := range candidates(name) {
		if _, ok := a.sources[k]; ok {
			return k, false
		}
	}
	return "", false
}
func (a *analyzer) collectReferences(nodes []*ast.Node, incoming map[string]bool) {
	for _, n := range nodes {
		if n.Kind == ast.Component {
			name := n.Name
			if name == "dynamic-component" {
				name = ""
				for _, x := range n.Attributes {
					if x.Name != "component" {
						continue
					}
					if x.Bound {
						name, _ = eval.LiteralString(x.Expr)
					} else if x.Raw != nil && !hasEcho(x.Parts) {
						// Literal attribute spelling is resolved during analysis.
						name = ""
					}
				}
			}
			if name != "" {
				if k, _ := a.component(name); k != "" && a.sources[k] != nil {
					incoming[k] = true
					a.sources[k].components = true
				}
			}
		}
		if n.Kind == ast.Directive && len(n.Args) > 0 {
			i := 0
			switch n.Name {
			case "includewhen", "includeunless":
				i = 1
			case "include", "includeif", "includeisolated", "includefirst", "extends", "extendsfirst", "each", "component", "componentfirst":
			default:
				i = -1
			}
			if i >= 0 && i < len(n.Args) {
				x := n.Args[i]
				xs := []*ast.Expr{x}
				if x.Kind == ast.List {
					xs = x.Args
				}
				for _, candidate := range xs {
					if k, ok := eval.LiteralString(candidate); ok && a.sources[k] != nil {
						incoming[k] = true
						if n.Name == "component" || n.Name == "componentfirst" {
							a.sources[k].components = true
						}
					}
				}
			}
		}
		a.collectReferences(n.Body, incoming)
		for _, b := range n.Branches {
			a.collectReferences(b.Body, incoming)
		}
	}
}
func hasEcho(ps []*ast.Node) bool {
	for _, p := range ps {
		if p.Kind == ast.Echo {
			return true
		}
	}
	return false
}

func (w *walker) nodes(s *scope, nodes []*ast.Node) {
	for _, n := range nodes {
		switch n.Kind {
		case ast.Echo:
			w.echoValues[n.Span.Start] = w.echo(s, n)
		case ast.Code:
			w.steps(s, n.Steps, flow{})
		case ast.Component:
			w.componentTag(s, n)
		case ast.Slot:
			w.attributes(s, n)
			w.nodes(child(s), n.Body)
		case ast.Directive:
			w.directive(s, n)
		}
	}
}

func (w *walker) echo(s *scope, n *ast.Node) term {
	x := n.Args[0]
	v := w.expr(s, x)
	original := v
	v = w.materialize(x.Span, v)
	if v.bad {
		return v
	}
	if n.Name == "raw" && special(v) != "html" {
		w.note(n.Open, OutcomeInvalid, "raw-echo", "raw echo requires an explicitly trusted goblade.HTML value", "Use {{ ... }} for data or pass reviewed markup as goblade.HTML.")
	}
	if !v.isDynamic() && !displayable(v) {
		return w.err(n.Open, "echo-type", "cannot display %s as template text", v)
	}
	return original
}

func (w *walker) directive(s *scope, n *ast.Node) {
	switch n.Name {
	case "props", "aware":
		w.props(s, n)
		return
	case "inject":
		if w.a.cfg.Laravel {
			if len(n.Args) != 2 || n.Args[0].Kind != ast.Ident || n.Args[0].Value == "_" {
				w.err(n.Open, "binding", "@inject requires a local name and a configured alias")
			} else {
				w.requireString(n.Args[1].Span, w.expr(s, n.Args[1]))
				s.set(n.Args[0].Value, dynamic, true)
				w.deferSite(n.Open, "binding-dynamic", "injected value depends on application registration")
			}
			return
		}
	case "unset":
		if n.Args[0].Kind != ast.Ident {
			w.err(n.Open, "binding", "@unset requires a binding name")
		} else {
			s.set(n.Args[0].Value, nilTerm, false)
		}
		return
	case "use":
		name, alias := "", ""
		spelling := func(x *ast.Expr) (string, bool) {
			if x.Kind == ast.Ident {
				return x.Value, true
			}
			return w.expr(s, x).str()
		}
		name, ok := spelling(n.Args[0])
		alias = name
		if len(n.Args) > 1 {
			alias, _ = spelling(n.Args[1])
		}
		if !ok {
			w.deferSite(n.Open, "namespace-dynamic", "helper namespace depends on runtime data")
			return
		}
		if !token.IsIdentifier(alias) || alias == "_" || formatters[name] == nil {
			w.err(n.Open, "namespace", "invalid or unknown helper namespace %q or alias %q", name, alias)
			return
		}
		s.set(alias, term{tag: "namespace", ns: name, fields: namespaceMembers(name)}, true)
		return
	case "for":
		w.loopStatement(s, n.Steps[0], flow{}, func(local *scope, _ flow) {
			w.nodes(child(local), n.Body)
		})
		return
	case "foreach", "forelse":
		v := w.expr(s, n.Args[0])
		key, item, _ := w.iterable(n.Args[0].Span, v, false)
		local := child(s)
		if len(n.Bindings) == 2 {
			local.set(n.Bindings[0], key, true)
		}
		if len(n.Bindings) > 0 {
			local.set(n.Bindings[len(n.Bindings)-1], item, true)
		}
		bindLoop(local, s)
		w.nodes(local, n.Body)
		for _, b := range n.Branches {
			w.nodes(child(s), b.Body)
		}
		return
	case "extends", "extendsfirst":
		w.pendingLayouts = append(w.pendingLayouts, n)
		return
	case "include", "includeif", "includeisolated", "includefirst", "includewhen", "includeunless", "each", "component", "componentfirst":
		w.viewDirective(s, n)
		return
	}
	args := make([]term, 0, len(n.Args))
	for _, x := range n.Args {
		args = append(args, w.expression(s, x, n.Name == "isset" || n.Name == "empty", false))
	}
	switch n.Name {
	case "if", "unless", "while", "checked", "selected", "disabled", "readonly", "required", "bool", "pushif":
		if len(args) > 0 {
			w.condition(n.Args[0].Span, args[0])
		}
	case "break", "continue":
		if len(args) > 0 {
			if _, literal := args[0].count(); !literal || n.Args[0].Kind != ast.Literal && n.Args[0].Kind != ast.Unary {
				w.condition(n.Args[0].Span, args[0])
			}
		}
	case "section", "yield", "stack", "fragment", "push", "prepend", "pushonce", "prependonce", "hassection", "sectionmissing", "hasstack", "region", "slot":
		if len(args) > 0 {
			w.requireString(n.Args[0].Span, args[0])
		}
	case "lang":
		if n.Close == "endlang" {
			w.checkHelperArgs(n.Open, &helper{name: "@lang", params: "R"}, args)
		} else {
			w.checkHelperArgs(n.Open, &helper{name: "@lang", params: coreHelpers["trans"].params}, args)
		}
	case "choice":
		w.checkHelperArgs(n.Open, &helper{name: "@choice", params: coreHelpers["trans_choice"].params}, args)
	case "json", "js":
		w.checkEncoding(n.Open, args, true)
	case "class", "style":
		if len(args) > 0 && !args[0].isDynamic() && !displayable(args[0]) {
			w.iterable(n.Args[0].Span, args[0], false)
		}
	case "csrf", "vitereactrefresh", "method":
		if !w.a.cfg.Laravel {
			w.deferSite(n.Open, "directive-dynamic", "directive requires the Laravel adapter")
		} else if n.Name == "method" {
			if len(args) != 1 {
				w.err(n.Open, "arity", "@method requires one method name")
			} else {
				w.requireString(n.Args[0].Span, args[0])
			}
		}
	case "switch", "isset", "empty", "parent", "once":
		// Parser and the shared IR validate the directive structure.
	default:
		w.deferSite(n.Open, "directive-dynamic", fmt.Sprintf("@%s requires a runtime extension or adapter", n.Name))
	}
	body := child(s)
	if w.a.cfg.Laravel {
		switch n.Name {
		case "error":
			body.set("message", text, true)
		case "context", "session":
			body.set("value", dynamic, true)
		}
	}
	w.nodes(body, n.Body)
	for _, b := range n.Branches {
		for i, x := range b.Args {
			v := w.expr(s, x)
			if i == 0 && (b.Name == "elseif" || b.Name == "elsepushif") {
				w.condition(x.Span, v)
			}
			if b.Name == "case" && len(args) > 0 {
				w.binary(x.Span, "==", args[0], v)
			}
		}
		w.nodes(child(s), b.Body)
	}
}
func bindLoop(s, parent *scope) {
	out := term{tag: "loop", fields: map[string]term{}}
	for _, n := range strings.Fields("Index Iteration Remaining Count Depth") {
		out.fields[n] = integer
	}
	for _, n := range strings.Fields("First Last Even Odd") {
		out.fields[n] = boolean
	}
	if b, ok := parent.exact("loop"); ok {
		out.fields["Parent"] = b.value
	} else {
		out.fields["Parent"] = nilTerm
	}
	s.set("loop", out, false)
}

func (w *walker) requireString(at span.Span, v term) bool {
	if v.bad {
		return false
	}
	if v.isDynamic() {
		return true
	}
	if !stringlike(v) {
		w.err(at, "argument", "expected a string, got %s", v)
		return false
	}
	return true
}
func (w *walker) target(at span.Span, v term, first, optional bool) string {
	if v.bad {
		return ""
	}
	if first {
		if v.items == nil {
			key, _, _ := w.iterable(at, v, false)
			if !key.bad {
				w.deferSite(at, "view-dynamic", "view candidates depend on runtime data")
			}
			return ""
		}
		for _, one := range v.items {
			if !w.requireString(at, one) {
				return ""
			}
			key, ok := one.str()
			if !ok {
				w.deferSite(at, "view-dynamic", "view candidates depend on runtime data")
				return ""
			}
			if !lexer.ValidViewName(key) {
				w.err(at, "unknown-view", "invalid view key %q", key)
				return ""
			}
			if w.a.sources[key] != nil {
				w.valid(at, "view", "resolved view "+key)
				return key
			}
		}
		w.err(at, "unknown-view", "none of the candidate views exists")
		return ""
	}
	if !w.requireString(at, v) {
		return ""
	}
	key, ok := v.str()
	if !ok {
		w.deferSite(at, "view-dynamic", "view target depends on runtime data")
		return ""
	}
	if !lexer.ValidViewName(key) || !optional && w.a.sources[key] == nil {
		w.err(at, "unknown-view", "unknown view %q", key)
		return ""
	}
	w.valid(at, "view", "resolved view "+key)
	if w.a.sources[key] == nil {
		return ""
	}
	return key
}
func (w *walker) data(at span.Span, v term) *scope {
	s := child(nil)
	if v.nilValue || v.bad {
		return s
	}
	if v.fields != nil {
		for n, t := range v.fields {
			s.set(n, t, false)
		}
		if !v.open {
			return s
		}
	}
	k, el, _ := w.iterable(at, v, false)
	if !k.bad && !k.isDynamic() && !stringlike(k) {
		w.err(at, "view-data", "view data must have string keys")
	}
	if !k.bad {
		s.fallback = &el
	}
	return s
}
func (w *walker) viewDirective(s *scope, n *ast.Node) {
	i := 0
	if n.Name == "includewhen" || n.Name == "includeunless" {
		w.condition(n.Args[0].Span, w.expr(s, n.Args[0]))
		i++
	}
	x := n.Args[i]
	target := w.target(x.Span, w.expr(s, x), strings.HasSuffix(n.Name, "first"), n.Name == "includeif")
	data := child(nil)
	parent := s
	if n.Name == "each" {
		if n.Args[1].Kind == ast.List && len(n.Args[1].Args) == 0 {
			target = ""
		}
		key, item, _ := w.iterable(n.Args[1].Span, w.expr(s, n.Args[1]), false)
		name := w.expr(s, n.Args[2])
		if w.requireString(n.Args[2].Span, name) {
			if id, ok := name.str(); ok {
				data.set(id, item, false)
			} else {
				data.fallback = &item
			}
		}
		data.set("key", key, false)
		parent = w.a.globals()
		if len(n.Args) > 3 {
			alt := w.expr(s, n.Args[3])
			if lit, ok := eval.LiteralString(n.Args[3]); ok && strings.HasPrefix(lit, "raw|") {
				w.checkInheritedText(n.Args[3].Span, strings.TrimPrefix(lit, "raw|"), w.insertion(n))
			} else if k := w.target(n.Args[3].Span, alt, false, false); k != "" {
				w.a.view(k, parent, child(nil), w.ancestors, w.insertion(n))
			}
		}
	} else if len(n.Args) > i+1 {
		data = w.data(n.Args[i+1].Span, w.expr(s, n.Args[i+1]))
	}
	if n.Name == "includeisolated" {
		parent = w.a.globals()
	}
	if n.Name == "component" || n.Name == "componentfirst" {
		w.runComponent(s, n, target, data)
		return
	}
	if target != "" {
		w.a.view(target, parent, data, w.ancestors, w.insertion(n))
	}
}

func (w *walker) attributes(s *scope, n *ast.Node) *scope {
	data := child(nil)
	for _, a := range n.Attributes {
		v := boolean
		if a.Expr != nil {
			v = w.expr(s, a.Expr)
			if !a.Bound {
				continue
			} // @class and @style
		} else if a.Raw != nil {
			raw := attributeLiteral(a, w.source.text)
			v = str(raw)
			if hasEcho(a.Parts) {
				var renderedPrefix strings.Builder
				incomplete := false
				quoted := a.Raw.Start > 0 && (w.source.text[a.Raw.Start-1] == '"' || w.source.text[a.Raw.Start-1] == '\'')
				for _, p := range a.Parts {
					switch p.Kind {
					case ast.Text:
						if !incomplete {
							renderedPrefix.WriteString(p.Text)
						}
					case ast.Echo:
						e := w.echo(s, p)
						w.attributeEcho(a.Name, p.Span, p.Name, e, quoted)
						if !incomplete {
							if lit, ok := e.str(); ok {
								renderedPrefix.WriteString(lit)
							} else {
								incomplete = true
							}
						}
					}
				}
				raw = renderedPrefix.String()
				v = text
				if !incomplete {
					v = str(raw)
				}
				if urlAttribute(a.Name) {
					w.url(atValue(a), a.Name, raw, incomplete)
				}
			} else if urlAttribute(a.Name) {
				w.url(atValue(a), a.Name, raw, false)
			}
		}
		if a.Bound && urlAttribute(a.Name) {
			raw, ok := v.str()
			w.url(a.Span, a.Name, raw, !ok)
		}
		if (a.Bound || a.Raw == nil || hasEcho(a.Parts)) && a.Name != "component" {
			v.c = nil
		}
		v.addr = false
		data.set(camel(a.Name), v, false)
	}
	return data
}
func atValue(a ast.Attribute) span.Span {
	if a.Raw != nil {
		return *a.Raw
	}
	return a.Span
}

func (w *walker) componentTag(s *scope, n *ast.Node) {
	data := w.attributes(s, n)
	name := n.Name
	if name == "dynamic-component" {
		p, ok := data.exact("component")
		if !ok {
			w.err(n.Open, "component", "dynamic component requires a component attribute")
			w.nodes(child(s), n.Body)
			return
		}
		delete(data.names, "component")
		if !w.requireString(n.Open, p.value) {
			w.nodes(child(s), n.Body)
			return
		}
		name, ok = p.value.str()
		if !ok {
			w.deferSite(n.Open, "component-dynamic", "component name depends on runtime data")
			w.nodes(child(s), n.Body)
			return
		}
	}
	key, registered := w.a.component(name)
	if key == "" && registered {
		w.deferSite(n.Open, "component-dynamic", "component factory determines the rendered view")
	} else if !lexer.ValidViewName(name) || key == "" || w.a.sources[key] == nil {
		w.err(n.Open, "unknown-component", "unknown component %q", name)
	} else {
		w.valid(n.Open, "component", "resolved component "+name)
	}
	w.runComponent(s, n, key, data)
}
func (w *walker) runComponent(s *scope, n *ast.Node, key string, data *scope) {
	w.nodes(child(s), n.Body)
	if key == "" || w.a.sources[key] == nil {
		return
	}
	frame := map[string]term{}
	for k, v := range data.names {
		frame[k] = v.value
	}
	data.set("slot", term{tag: "slot"}, false)
	data.set("attributes", term{tag: "attributes"}, false)
	for _, node := range n.Body {
		if node.Kind != ast.Slot && node.Name != "slot" {
			continue
		}
		name := node.Name
		if len(node.Args) > 0 {
			operand := node.Args[0]
			for operand.Kind == ast.Group {
				operand = operand.X
			}
			name, _ = eval.LiteralString(operand)
		}
		for _, att := range node.Attributes {
			if att.Name == "name" && att.Raw != nil && !att.Bound && !hasEcho(att.Parts) {
				name = attributeLiteral(att, w.source.text)
			}
		}
		if name != "" {
			data.set(camel(name), term{tag: "slot"}, false)
		}
	}
	w.a.view(key, w.a.globals(), data, append([]map[string]term{frame}, w.ancestors...), w.insertion(n))
}

func attributeLiteral(a ast.Attribute, source string) string {
	if !hasEcho(a.Parts) {
		if len(a.Parts) == 1 && a.Parts[0].Kind == ast.Text {
			return a.Parts[0].Text
		}
		if len(a.Parts) > 1 {
			var out strings.Builder
			for _, p := range a.Parts {
				if p.Kind == ast.Text {
					out.WriteString(p.Text)
				}
			}
			return out.String()
		}
	}
	return a.Raw.Slice(source)
}

func (w *walker) props(s *scope, n *ast.Node) {
	x := n.Args[0]
	v := w.expr(s, x)
	if v.bad {
		return
	}
	props := map[string]term{}
	required := map[string]bool{}
	if x.Kind == ast.Map && !v.open {
		maps.Copy(props, v.fields)
	} else if x.Kind == ast.List {
		for _, el := range x.Args {
			name, ok := eval.LiteralString(el)
			if !ok {
				w.deferSite(el.Span, "props-dynamic", "prop name depends on runtime data")
				continue
			}
			props[name] = dynamic
			required[name] = true
		}
	} else {
		k, _, _ := w.iterable(x.Span, v, false)
		if !k.bad {
			w.deferSite(n.Open, "props-dynamic", "prop declarations depend on runtime data")
		}
		return
	}
	declared := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(props)) {
		id := camel(name)
		declared[id] = true
		if !token.IsIdentifier(id) && id != "type" || id == "attributes" || id == "slot" {
			w.err(n.Open, "props", "invalid prop name %q", name)
			continue
		}
		b, found := s.find(id)
		if n.Name == "aware" {
			found = false
			for _, frame := range w.ancestors {
				if val, ok := frame[id]; ok {
					b = binding{value: val}
					found = true
					break
				}
			}
		}
		v := props[name]
		if found && !(b.value.nilValue && n.Name == "props" && !required[name]) {
			if b.value.isDynamic() && !required[name] {
				v = dynamic
			} else {
				v = b.value
			}
		} else if required[name] {
			if len(w.ancestors) > 0 || s.fallback == nil && w.a.cfg.Bindings[w.source.key] != nil {
				v = w.err(n.Open, "required-prop", "missing required prop %q", name)
			} else {
				v = w.deferSite(n.Open, "props-dynamic", "required prop "+name+" needs a caller")
			}
		}
		s.set(id, v, true)
		if !v.bad && !v.isDynamic() {
			w.valid(n.Open, "prop", "checked prop "+id)
		}
	}
	if n.Name == "props" && len(w.ancestors) > 0 {
		for id, v := range w.ancestors[0] {
			if !declared[id] && id != "attributes" && id != "slot" && (displayable(v) || v.isDynamic()) {
				delete(s.names, id)
			}
		}
	}
}
