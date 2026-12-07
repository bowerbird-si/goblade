package goblade

import (
	"fmt"
	"go/token"
	"reflect"
	"slices"
	"strings"

	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/render"
	"github.com/bowerbird-si/goblade/internal/value"
)

// Component is a class component instance. Supply View() string or Template()
// string. Optional Mount(*ComponentContext) error runs before ShouldRender,
// and WithAttributes(AttributeBag) may receive the unconsumed attributes.
type Component interface{ ShouldRender() bool }

// ComponentFactory creates a fresh component from tag props, for example by
// reading ctx.Props["title"] and initializing a new instance.
type ComponentFactory func(*ComponentContext) (Component, error)

// ComponentPrefix handles a family of tags. It can skip or render the slot body
// through ctx.RenderSlots, or delegate to another trusted view through RenderView.
type ComponentPrefix func(*ComponentContext) (HTML, error)

// ComponentContext describes one tag invocation. Props uses camel-case names.
type ComponentContext struct {
	*DirectiveContext
	Name        string
	Props       map[string]any
	Attributes  AttributeBag
	renderSlots func() (Slot, map[string]any, error)
}

// RenderSlots renders and returns the default slot and any named slots.
func (c *ComponentContext) RenderSlots() (Slot, map[string]any, error) {
	if c.renderSlots == nil {
		return Slot{}, nil, fmt.Errorf("%w: slot bodies are not available during mount", ErrRender)
	}
	return c.renderSlots()
}

// WithComponent registers a class component, as in WithComponent("button", newButton).
func WithComponent(name string, factory ComponentFactory) Option {
	return func(c *config) {
		if c.components == nil {
			c.components = make(map[string]ComponentFactory)
		}
		c.components[name] = factory
	}
}

// WithComponentPrefix registers a family, as in WithComponentPrefix("livewire", handle).
// The handler receives both <livewire:counter> and <x-livewire-counter>.
func WithComponentPrefix(prefix string, handler ComponentPrefix) Option {
	return func(c *config) {
		if c.prefixes == nil {
			c.prefixes = make(map[string]ComponentPrefix)
		}
		c.prefixes[prefix] = handler
	}
}

// WithTagNamespace aliases an XML-style tag namespace to a component family,
// for example WithTagNamespace("wire", "livewire") maps <wire:counter>.
func WithTagNamespace(namespace, prefix string) Option {
	return func(c *config) {
		if c.namespaces == nil {
			c.namespaces = make(map[string]string)
		}
		c.namespaces[namespace] = prefix
	}
}

type componentFrame struct {
	parent *componentFrame
	data   map[string]any
}

type attributeValue struct {
	name  string
	val   value.Value
	bound bool
}

type attributes struct {
	order  []attributeValue
	inline [4]attributeValue
	index  map[string]int
}

func (a *attributes) put(entry attributeValue) {
	if a.index != nil {
		if i, ok := a.index[entry.name]; ok {
			a.order[i] = entry
			return
		}
		a.index[entry.name] = len(a.order)
		a.order = append(a.order, entry)
		return
	}
	for i := range a.order {
		if a.order[i].name == entry.name {
			a.order[i] = entry
			return
		}
	}
	if a.order == nil {
		a.order = a.inline[:0]
	}
	if len(a.order) == 8 {
		a.index = make(map[string]int, 16)
		for i, e := range a.order {
			a.index[e.name] = i
		}
		a.index[entry.name] = len(a.order)
	}
	a.order = append(a.order, entry)
}

func (a *attributes) get(name string) (attributeValue, bool) {
	if a.index != nil {
		i, ok := a.index[name]
		if !ok {
			return attributeValue{}, false
		}
		return a.order[i], true
	}
	for i := range a.order {
		if a.order[i].name == name {
			return a.order[i], true
		}
	}
	return attributeValue{}, false
}

func (v *viewRun) evalAttributes(out *attributes, attrs []ir.Attribute, s *eval.Scope) error {
	for _, a := range attrs {
		if err := v.b.ChargeExpansion(1); err != nil {
			return err
		}
		if err := v.b.ChargeWork(len(a.Name) + 1); err != nil {
			return err
		}
		name := a.Name
		var data value.Value
		var err error
		bound := a.Bound
		switch {
		case a.Expr != nil:
			data, err = s.EvalWithRecover(a.Expr)
			if err != nil {
				return err
			}
			if name == "" {
				bag, ok := data.Unwrap().(AttributeBag)
				if !ok {
					return badType("attribute forwarding requires an AttributeBag")
				}
				for _, e := range bag.attributes {
					if err = v.b.ChargeExpansion(1); err != nil {
						return err
					}
					if err = v.b.ChargeWork(len(e.Name)); err != nil {
						return err
					}
					out.put(attributeValue{e.Name, value.Wrap(e.Value), false})
				}
				continue
			}
			if lower := strings.ToLower(name); lower == "@class" || lower == "@style" {
				css, err := cssText(data, lower == "@style", v.b)
				if err != nil {
					return err
				}
				name, data, bound = lower[1:], value.Wrap(css), true
			}
		case a.HasValue:
			if len(a.Parts) == 1 && a.Parts[0].Kind == ir.Text {
				data = value.Wrap(a.Parts[0].Text)
			} else {
				c, err := v.capture(s, render.Frame{}, func(f render.Frame) error { return v.machine().Run(a.Parts, f) })
				if err != nil {
					return err
				}
				data = value.Wrap(c.Text)
			}
		default:
			data = value.Wrap(true)
		}
		if err = validateAttributeName(name); err != nil {
			return err
		}
		out.put(attributeValue{name, data, bound})
	}
	return nil
}

func (v *viewRun) bagEntry(name string, x any, bound bool) (Attribute, error) {
	if err := validateAttributeName(name); err != nil {
		return Attribute{}, err
	}
	if err := v.b.ChargeWork(len(name) + 1); err != nil {
		return Attribute{}, err
	}
	switch a := x.(type) {
	case EscapableAttribute, prependedAttribute, Attributes, nil, bool:
		// Shape and bounds of forwarded entries were checked by AttributeBag.
	case HTML:
		x = a.String()
	case StringableAttribute:
		x = string(a)
		if bound {
			x = EscapableAttribute{Text: string(a), Escape: true}
		}
	case string:
		if bound {
			x = EscapableAttribute{Text: a, Escape: true}
		}
	default:
		val := value.Wrap(x)
		switch val.Kind() {
		case value.KindInt:
			x = reflect.ValueOf(x).Int()
		case value.KindUint:
			x = reflect.ValueOf(x).Uint()
		case value.KindFloat:
			x = reflect.ValueOf(x).Float()
		case value.KindBool:
			x = reflect.ValueOf(x).Bool()
		case value.KindString:
			text := reflect.ValueOf(x).String()
			x = text
			if bound {
				x = EscapableAttribute{Text: text, Escape: true}
			}
		default:
			return Attribute{}, fmt.Errorf("%w: attribute %q cannot display %T", ErrRender, name, x)
		}
	}
	return Attribute{name, x}, nil
}

func (v *viewRun) attributeBag(a *attributes, excluded map[string]bool) (AttributeBag, error) {
	if err := budget.CheckSlots(len(a.order), 64); err != nil {
		return AttributeBag{}, err
	}
	if err := v.b.ChargeWork(len(a.order)); err != nil {
		return AttributeBag{}, err
	}
	if len(a.order) == 0 {
		return AttributeBag{}, nil
	}
	out := make(Attributes, 0, len(a.order))
	for _, e := range a.order {
		if excluded[e.name] {
			continue
		}
		item, err := v.bagEntry(e.name, e.val.Unwrap(), e.bound)
		if err != nil {
			return AttributeBag{}, err
		}
		out = append(out, item)
	}
	return AttributeBag{out}, nil
}

func isPlainAttribute(v value.Value) bool {
	switch v.Kind() {
	case value.KindString, value.KindHTML, value.KindBool, value.KindInt, value.KindUint, value.KindFloat:
		return true
	}
	if v.IsNil() {
		return true
	}
	switch v.Unwrap().(type) {
	case EscapableAttribute, prependedAttribute, Attributes:
		return true
	}
	return false
}

func camel(name string) string {
	if !strings.Contains(name, "-") {
		return name
	}
	parts := strings.Split(name, "-")
	var b strings.Builder
	b.WriteString(parts[0])
	for _, p := range parts[1:] {
		if p != "" {
			r := p[0]
			if r >= 'a' && r <= 'z' {
				r -= 'a' - 'A'
			}
			b.WriteByte(r)
			b.WriteString(p[1:])
		}
	}
	return b.String()
}

func (v *viewRun) renderComponent(op *ir.Op, f render.Frame) error {
	return v.renderComponentCandidates(op, f, nil)
}

func (v *viewRun) renderComponentCandidates(op *ir.Op, f render.Frame, candidates []string) error {
	if err := v.enter(); err != nil {
		return err
	}
	defer v.b.PopDepth()
	var a attributes
	if err := v.evalAttributes(&a, op.Attributes, f.Scope); err != nil {
		return err
	}
	var err error
	name := op.Name
	legacy := op.Kind == ir.Directive
	if legacy {
		name, err = v.viewName(f.Scope, op.Args[0], op.Name == "componentfirst")
		if err != nil {
			return err
		}
		data, err := v.dataArg(f.Scope, op.Args, 1)
		if err != nil {
			return err
		}
		for _, k := range sortedMapKeys(data) {
			a.put(attributeValue{k, value.Wrap(data[k]), true})
		}
	}
	var excluded map[string]bool
	if !legacy && name == "dynamic-component" {
		entry, ok := a.get("component")
		if !ok {
			return badType("dynamic component requires component attribute")
		}
		name, err = stringValue(entry.val)
		if err != nil {
			return err
		}
		excluded = map[string]bool{"component": true}
	}
	if err = v.b.ChargeWork(len(name)); err != nil {
		return err
	}
	if err = ValidateComponentName(name); err != nil {
		return err
	}
	props := make(map[string]any, len(a.order)+2)
	for _, e := range a.order {
		if !excluded[e.name] {
			props[camel(e.name)] = e.val.Unwrap()
		}
	}
	factory := v.engine.cfg.components[name]
	prefix, short := v.prefix(name)
	if candidates != nil && v.stats != nil {
		if factory == nil && prefix == nil {
			v.stats.FastOps++
		} else {
			v.stats.FallbackOps++
		}
	}
	var ctx *ComponentContext
	if !legacy && (factory != nil || prefix != nil) {
		ctx = &ComponentContext{DirectiveContext: v.callback(op, f, nil), Name: name}
		defer ctx.gate.close()
		ctx.Props, err = snapshotData(v.b, props)
		if err != nil {
			return err
		}
	} else {
		if err = budget.CheckSlots(len(props), 64); err != nil {
			return err
		}
		if err = v.b.ChargeWork(len(props)); err != nil {
			return err
		}
	}
	var class Component
	if !legacy && factory != nil {
		if excluded == nil {
			excluded = make(map[string]bool)
		}
		class, err = factory(ctx)
		if err != nil {
			return err
		}
		if class == nil || value.Wrap(class).IsNil() {
			return badType("component factory returned nil")
		}
		if err = v.bindComponentProps(class, ctx.Props, excluded); err != nil {
			return err
		}
		if mount, ok := class.(interface{ Mount(*ComponentContext) error }); ok {
			if err = mount.Mount(ctx); err != nil {
				return err
			}
		}
		if !class.ShouldRender() {
			return v.b.CheckCancellation()
		}
		if err := v.b.ChargeExpansion(len(ctx.Props)); err != nil {
			return err
		}
		for _, key := range sortedMapKeys(ctx.Props) {
			if err = v.b.ChargeWork(len(key) + 1); err != nil {
				return err
			}
			props[key] = ctx.Props[key]
		}
		if p, ok := class.(interface{ Props() []string }); ok {
			names := p.Props()
			if err = v.b.ChargeWork(len(names)); err != nil {
				return err
			}
			for _, name := range names {
				if err = v.b.ChargeWork(len(name)); err != nil {
					return err
				}
				for _, k := range ExtractPropNames(name) {
					excluded[k] = true
				}
			}
		}
	}
	frame := &componentFrame{parent: v.component, data: props}
	var bag AttributeBag
	// Anonymous components defer bag materialization until @props can
	// distinguish Go-valued inputs from actual HTML attributes.
	if legacy || class != nil || prefix != nil {
		if !legacy {
			bag, err = v.attributeBag(&a, excluded)
			if err != nil {
				return err
			}
		}
		if ctx != nil {
			ctx.Attributes = bag
		}
	}
	if class == nil && !legacy && prefix != nil {
		ctx.Name = short
		ctx.gate.component = frame
		ctx.renderSlots = func() (out Slot, named map[string]any, err error) {
			g := ctx.gate
			err = g.use(func() error {
				out, named, err = g.v.collectSlots(g.op, g.frame, g.component)
				if err == nil {
					out.html = g.credit(render.Capture{Text: out.String()})
				}
				return err
			})
			return
		}
		h, err := prefix(ctx)
		if err != nil {
			return err
		}
		c, charged := ctx.gate.result(h)
		if err = v.b.CheckCancellation(); err != nil {
			return err
		}
		return f.Output.Append(c, charged)
	}
	var view string
	var inline *string
	switch {
	case legacy:
		view = name
	case class != nil:
		switch x := class.(type) {
		case interface {
			WithAttributes(AttributeBag) AttributeBag
		}:
			bag = x.WithAttributes(bag)
		case interface{ WithAttributes(AttributeBag) }:
			x.WithAttributes(bag)
		}
		if x, ok := class.(interface{ Attributes() AttributeBag }); ok {
			bag = x.Attributes()
		}
		switch x := class.(type) {
		case interface{ View() string }:
			view = x.View()
		case interface{ Template() string }:
			src := x.Template()
			inline = &src
		default:
			return badType("component must implement View() or Template()")
		}
		if err = v.exposeComponent(class, props); err != nil {
			return err
		}
		props["component"] = class
	default:
		view, err = v.anonymous(name, candidates)
		if err != nil {
			return err
		}
	}
	if class != nil {
		f.Scope = f.Scope.Overlay(map[string]any{"component": class})
	}
	slot, named, err := v.collectSlots(op, f, frame)
	if err != nil {
		return err
	}
	for k, s := range named {
		props[k] = s
	}
	props["slot"] = slot
	props["attributes"] = bag
	if class == nil && !legacy {
		// Use a render-local bag backed by the evaluated values. Complex
		// attributes are skipped until explicitly used as component props.
		plainCount, keptCount := 0, 0
		for _, e := range a.order {
			if isPlainAttribute(e.val) {
				plainCount++
				if !excluded[e.name] {
					keptCount++
				}
			}
		}
		if err = budget.CheckSlots(plainCount, 64); err != nil {
			return err
		}
		if err = v.b.ChargeWork(plainCount); err != nil {
			return err
		}
		var out Attributes
		if keptCount > 0 {
			out = make(Attributes, 0, keptCount)
			for _, e := range a.order {
				if excluded[e.name] || !isPlainAttribute(e.val) {
					continue
				}
				item, err := v.bagEntry(e.name, e.val.Unwrap(), e.bound)
				if err != nil {
					return err
				}
				out = append(out, item)
			}
		}
		props["attributes"] = AttributeBag{out}
	}
	if err = v.b.CheckCancellation(); err != nil {
		return err
	}
	scope := v.globals
	var result render.Capture
	if inline != nil {
		result, err = v.inline(*inline, scope.Overlay(props), frame)
	} else {
		result, err = v.view(view, scope, props, frame)
	}
	if err != nil {
		return v.callError(op.Open, err)
	}
	return f.Output.Append(result, true)
}

func (v *viewRun) prefix(name string) (ComponentPrefix, string) {
	if len(v.engine.cfg.prefixes) == 0 {
		return nil, ""
	}
	best := ""
	for p := range v.engine.cfg.prefixes {
		if len(p) > len(best) && strings.HasPrefix(name, p+"-") {
			best = p
		}
	}
	if best == "" {
		return nil, ""
	}
	return v.engine.cfg.prefixes[best], name[len(best)+1:]
}

func (v *viewRun) collectSlots(op *ir.Op, f render.Frame, component *componentFrame) (Slot, map[string]any, error) {
	if err := v.enter(); err != nil {
		return Slot{}, nil, err
	}
	defer v.b.PopDepth()
	if len(op.Body) == 0 {
		return Slot{}, nil, nil
	}
	old, parent := v.slots, v.component
	var slots slotCapture
	v.slots, v.component = &slots, component
	defer func() { v.slots, v.component = old, parent }()
	c, err := v.body(op, f)
	if err != nil {
		return Slot{}, nil, err
	}
	if err = v.b.ChargeWork(len(c.Text)); err != nil {
		return Slot{}, nil, err
	}
	return Slot{html: TrustedHTML(render.TrimSlot(c.Text))}, slots.named, nil
}

func (v *viewRun) anonymous(name string, candidates []string) (string, error) {
	if candidates == nil {
		candidates = ir.ComponentViews(name)
	}
	for _, k := range candidates {
		ok, err := v.exists(k)
		if err != nil {
			return "", err
		}
		if ok {
			return k, nil
		}
	}
	return "", missingView(candidates[0])
}

func (v *viewRun) bindComponentProps(class Component, data map[string]any, excluded map[string]bool) error {
	r := reflect.Indirect(reflect.ValueOf(class))
	if r.Kind() != reflect.Struct || !r.CanSet() {
		return nil
	}
	for i := range r.NumField() {
		field := r.Type().Field(i)
		if err := v.b.ChargeWork(len(field.Name) + 1); err != nil {
			return err
		}
		if !field.IsExported() || field.Tag.Get("blade") == "-" {
			continue
		}
		name := field.Tag.Get("blade")
		if name == "" {
			name = strings.ToLower(field.Name[:1]) + field.Name[1:]
		}
		x, exists := data[camel(name)]
		if !exists {
			continue
		}
		p := r.Field(i)
		if x == nil {
			switch p.Kind() {
			case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func:
				p.SetZero()
			default:
				return badType("nil cannot be assigned to component prop " + name)
			}
		} else {
			rv := reflect.ValueOf(x)
			if !rv.Type().AssignableTo(p.Type()) {
				return badType("wrong type for component prop " + name)
			}
			p.Set(rv)
		}
		for _, k := range ExtractPropNames(name) {
			excluded[k] = true
		}
	}
	return nil
}

func (v *viewRun) exposeComponent(class Component, data map[string]any) error {
	r := reflect.ValueOf(class)
	valueOf := value.Wrap(class)
	target := reflect.Indirect(r)
	if target.Kind() == reflect.Struct {
		for _, field := range reflect.VisibleFields(target.Type()) {
			if err := v.b.ChargeWork(len(field.Name) + 1); err != nil {
				return err
			}
			if !field.IsExported() || field.Tag.Get("blade") == "-" {
				continue
			}
			name := field.Name
			if alias := field.Tag.Get("blade"); alias != "" {
				name = alias
			}
			x, ok, err := value.GetAttr(valueOf, name, v.b, true)
			if err != nil {
				return err
			}
			if ok {
				data[name] = x.Unwrap()
			}
		}
	}
	for i := range r.NumMethod() {
		name := r.Type().Method(i).Name
		if err := v.b.ChargeWork(len(name) + 1); err != nil {
			return err
		}
		if slices.Contains([]string{"View", "Template", "Mount", "ShouldRender", "WithAttributes", "Props"}, name) {
			continue
		}
		if _, exists := data[name]; exists {
			continue
		}
		x, ok, err := value.GetMethod(valueOf, name, v.b)
		if err != nil {
			return err
		}
		if ok {
			data[name] = x.Unwrap()
		}
	}
	return nil
}

func (v *viewRun) componentProps(op *ir.Op, f render.Frame) error {
	x, err := f.Scope.EvalWithRecover(op.Args[0])
	if err != nil {
		return err
	}
	var rowBuf [8]value.Entry
	rows, err := value.IterInto(x, v.b, rowBuf[:0])
	if err != nil {
		return err
	}
	isProps := op.Name == "props"
	var usedMap, declaredMap map[string]bool
	var usedBuf [16]string
	var declBuf [8]string
	usedList := usedBuf[:0]
	declList := declBuf[:0]
	useMaps := isProps && len(rows) > 8
	if useMaps {
		usedMap = make(map[string]bool, len(rows)*2)
		declaredMap = make(map[string]bool, len(rows))
	}
	for _, e := range rows {
		name, err := stringValue(e.Key)
		var def any
		hasDefault := err == nil
		if hasDefault {
			def = e.Value.Unwrap()
		} else {
			name, err = stringValue(e.Value)
			if err != nil {
				return err
			}
		}
		if err = v.b.ChargeWork(len(name)); err != nil {
			return err
		}
		key := camel(name)
		if !(token.IsIdentifier(key) || key == "type") || key == "attributes" || key == "slot" {
			return badType("invalid component prop name")
		}
		var data any
		var found bool
		if !isProps {
			for ancestor := v.component; ancestor != nil; ancestor = ancestor.parent {
				if err = v.b.ChargeWork(1); err != nil {
					return err
				}
				if data, found = ancestor.data[key]; found {
					break
				}
			}
		} else {
			kebab := propKebab(name)
			if useMaps {
				usedMap[name] = true
				usedMap[kebab] = true
				declaredMap[key] = true
			} else {
				usedList = append(usedList, name)
				if kebab != name {
					usedList = append(usedList, kebab)
				}
				declList = append(declList, key)
			}
			if v.component != nil {
				data, found = v.component.data[key]
			} else if existing, exists := f.Scope.Lookup(key); exists {
				data, found = existing.Unwrap(), true
			}
		}
		if (!found || isProps && value.Wrap(data).IsNil()) && hasDefault {
			data, found = def, true
		}
		if found {
			f.Scope.Bind(key, value.Wrap(data))
		}
	}
	if isProps {
		x, _ := f.Scope.Lookup("attributes")
		if bag, ok := x.Unwrap().(AttributeBag); ok {
			if err = v.b.ChargeWork(len(bag.attributes)); err != nil {
				return err
			}
			if len(bag.attributes) == 0 {
				return nil
			}
			var next Attributes
			for _, a := range bag.attributes {
				var isUsed bool
				if useMaps {
					isUsed = usedMap[a.Name]
				} else {
					isUsed = slices.Contains(usedList, a.Name)
				}
				if !isUsed {
					if next == nil {
						next = make(Attributes, 0, len(bag.attributes))
					}
					next = append(next, a)
					key := camel(a.Name)
					var isDeclared bool
					if useMaps {
						isDeclared = declaredMap[key]
					} else {
						isDeclared = slices.Contains(declList, key)
					}
					if !isDeclared && key != "attributes" && key != "slot" {
						if err = v.b.ChargeWork(len(key)); err != nil {
							return err
						}
						f.Scope.Unbind(key)
					}
				}
			}
			f.Scope.Bind("attributes", value.Wrap(AttributeBag{next}))
		}
	}
	return nil
}
