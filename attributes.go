package goblade

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/encode"
)

var (
	// ErrInvalidAttributeName indicates a name that cannot appear in HTML syntax.
	ErrInvalidAttributeName = errors.New("goblade: invalid attribute name")
	// ErrAttributeArrayAsText indicates that an array cannot be printed as an attribute.
	ErrAttributeArrayAsText = errors.New("goblade: an array cannot be printed as an HTML attribute")
	// ErrInvalidAttributeValue indicates an unsupported or excessively nested value.
	ErrInvalidAttributeValue = errors.New("goblade: invalid attribute value")
)

// AttributeValue accepts nil, bool, string, built-in integers and floats, HTML,
// StringableAttribute, EscapableAttribute, nested Attributes, and values from Prepends.
type AttributeValue = any

// Attribute is one name-value pair, for example Attribute{Name: "id", Value: "save"}.
type Attribute struct {
	Name  string         // Name is the attribute key.
	Value AttributeValue // Value is the supplied value.
}

// Attributes is a PHP-style ordered array of attribute values. For example,
// Attributes{{Name: "id", Value: "save"}} preserves that entry in first position.
type Attributes []Attribute

// StringableAttribute is an object's untrusted string representation. Bind it
// with InsertBound to apply Laravel's stringable-object escaping rules.
type StringableAttribute string

// EscapableAttribute is an object representation that escapes on binding.
type EscapableAttribute struct {
	Text   string // Text is the unescaped string representation.
	Escape bool   // Escape requests escaping when converted to text.
}

// CSSEntry is a class or style entry. A numeric key uses Text unconditionally.
// A named key is included when Enabled is true.
type CSSEntry = encode.CSSEntry

type prependedAttribute struct{ value AttributeValue }

// AttributeBag stores ordered component attributes. The zero value is empty.
// Operations return new bags, leaving the original and its copies unchanged.
type AttributeBag struct {
	attributes Attributes
}

// NewAttributeBag creates a bag from raw attribute entries. Values retain their
// current escaping. For dynamic values, prefer InsertBound. Duplicate names
// replace the original value without changing its position.
func NewAttributeBag(entries ...Attribute) (AttributeBag, error) {
	if len(entries) > maxAttributeNodes {
		return AttributeBag{}, ErrInvalidAttributeValue
	}
	out := newAttributeBuilder(len(entries))
	copy := attributeCopier{remaining: maxAttributeNodes}
	for _, e := range entries {
		if err := validateAttributeName(e.Name); err != nil {
			return AttributeBag{}, err
		}
		v, _, err := copy.value(e.Value, encode.DefaultDepth)
		if err != nil {
			return AttributeBag{}, err
		}
		out.put(Attribute{e.Name, v})
	}
	return AttributeBag{out.entries}, nil
}

// InsertLiteral adds or replaces an already-compiled attribute. For example,
// InsertLiteral("title", "A &amp; B") keeps the compiler's entity intact.
func (b AttributeBag) InsertLiteral(name, value string) (AttributeBag, error) {
	return b.WithRaw(name, value)
}

// InsertBound adds or replaces an evaluated attribute. Plain text and
// stringable objects are escaped once at binding, while HTML is already trusted.
func (b AttributeBag) InsertBound(name string, value AttributeValue) (AttributeBag, error) {
	if err := validateAttributeName(name); err != nil {
		return AttributeBag{}, err
	}
	v, err := copyAttributeValue(value, encode.DefaultDepth)
	if err != nil {
		return AttributeBag{}, err
	}
	return b.withOwned(name, sanitizeBound(v)), nil
}

// WithRaw adds or replaces an attribute without pre-escaping its value.
// HTML() still applies the safety rules for a double-quoted attribute.
func (b AttributeBag) WithRaw(name string, value AttributeValue) (AttributeBag, error) {
	if err := validateAttributeName(name); err != nil {
		return AttributeBag{}, err
	}
	v, err := copyAttributeValue(value, encode.DefaultDepth)
	if err != nil {
		return AttributeBag{}, err
	}
	return b.withOwned(name, v), nil
}

func (b AttributeBag) withOwned(name string, value AttributeValue) AttributeBag {
	entries := slices.Clone(b.attributes)
	if i := attributeIndex(entries, name); i >= 0 {
		entries[i].Value = value
	} else {
		entries = append(entries, Attribute{name, value})
	}
	return AttributeBag{entries}
}

// Forward forwards a parent bag, using the receiver's values as unescaped defaults.
func (b AttributeBag) Forward(parent AttributeBag) (AttributeBag, error) {
	return parent.Merge(b.attributes, false)
}

// Merge merges ordered defaults, optionally escaping their scalar values.
// The receiver takes precedence except for class, style and prepended values.
func (b AttributeBag) Merge(defaults Attributes, escape bool) (AttributeBag, error) {
	if len(defaults) > maxAttributeNodes {
		return AttributeBag{}, ErrInvalidAttributeValue
	}
	var defBuf [4]Attribute
	var defEntries Attributes
	if len(defaults) <= len(defBuf) {
		defEntries = defBuf[:0]
	} else {
		defEntries = make(Attributes, 0, len(defaults))
	}
	defBuilder := attributeBuilder{entries: defEntries}
	if len(defaults) > 8 {
		defBuilder.index = make(map[string]int, len(defaults))
	}
	copier := attributeCopier{remaining: maxAttributeNodes}
	for _, e := range defaults {
		if err := validateAttributeName(e.Name); err != nil {
			return AttributeBag{}, err
		}
		v, _, err := copier.value(e.Value, encode.DefaultDepth)
		if err != nil {
			return AttributeBag{}, err
		}
		defBuilder.put(Attribute{e.Name, v})
	}
	for i, e := range defBuilder.entries {
		v, err := escapeAttributeDefault(e.Value, escape)
		if err != nil {
			return AttributeBag{}, err
		}
		defBuilder.entries[i].Value = v
	}

	result := newAttributeBuilder(len(defBuilder.entries) + len(b.attributes))
	var defaultIndex map[string]AttributeValue
	if len(defBuilder.entries) > 8 {
		defaultIndex = make(map[string]AttributeValue, len(defBuilder.entries))
	}
	n := 0
	add := func(e Attribute) {
		if _, ok := encode.IntegerKey(e.Name); ok {
			e.Name = strconv.Itoa(n)
			n++
		}
		result.put(e)
	}
	for _, e := range defBuilder.entries {
		if defaultIndex != nil {
			defaultIndex[e.Name] = e.Value
		}
		add(e)
	}
	var ordBuf [4]Attribute
	ordinary := ordBuf[:0]
	for _, e := range b.attributes {
		var def AttributeValue
		if defaultIndex != nil {
			def = defaultIndex[e.Name]
		} else {
			for _, de := range defBuilder.entries {
				if de.Name == e.Name {
					def = de.Value
					break
				}
			}
		}
		prepend, prepends := def.(prependedAttribute)
		if !prepends && e.Name != "class" && e.Name != "style" {
			ordinary = append(ordinary, e)
			continue
		}
		if prepends {
			var err error
			def, err = escapeAttributeDefault(prepend.value, escape)
			if err != nil {
				return AttributeBag{}, err
			}
		}
		joined, err := appendAttribute(e.Name, def, e.Value)
		if err != nil {
			return AttributeBag{}, err
		}
		add(Attribute{e.Name, joined})
	}
	for _, entry := range ordinary {
		add(entry)
	}
	return AttributeBag{result.entries}, nil
}

// Class adds conditional classes. For an unconditional class, use a numeric
// key and set its Text, for example CSSEntry{Key: "0", Text: "active"}.
func (b AttributeBag) Class(entries ...CSSEntry) (AttributeBag, error) {
	return b.Merge(Attributes{{"class", encode.ClassList(entries...)}}, true)
}

// Style adds conditional declarations, each with a final semicolon.
func (b AttributeBag) Style(entries ...CSSEntry) (AttributeBag, error) {
	return b.Merge(Attributes{{"style", encode.StyleList(entries...)}}, true)
}

// Only retains attributes with the given exact names in bag order.
func (b AttributeBag) Only(keys ...string) AttributeBag {
	return b.selectEntries(func(e Attribute) bool { return slices.Contains(keys, e.Name) })
}

// Except excludes names or dotted paths. A literal name takes precedence over
// a dotted path with the same spelling.
func (b AttributeBag) Except(keys ...string) AttributeBag {
	entries := b.attributes
	for _, key := range keys {
		if i := attributeIndex(entries, key); i >= 0 {
			entries = slices.Delete(slices.Clone(entries), i, i+1)
		} else {
			entries = removeAttributePath(entries, strings.Split(key, "."))
		}
	}
	return AttributeBag{entries}
}

func removeAttributePath(entries Attributes, path []string) Attributes {
	i := attributeIndex(entries, path[0])
	if i < 0 {
		return entries
	}
	if len(path) == 1 {
		return slices.Delete(slices.Clone(entries), i, i+1)
	}
	if child, ok := entries[i].Value.(Attributes); ok {
		entries = slices.Clone(entries)
		entries[i].Value = removeAttributePath(child, path[1:])
	}
	return entries
}

// Filter retains entries whose value and name pass the predicate. Nested
// values passed to the predicate are copies.
func (b AttributeBag) Filter(predicate func(value AttributeValue, name string) bool) AttributeBag {
	detached := b.All()
	var entries Attributes
	for i, e := range detached {
		if predicate(e.Value, e.Name) {
			entries = append(entries, b.attributes[i])
		}
	}
	return AttributeBag{entries}
}

func (b AttributeBag) selectEntries(predicate func(Attribute) bool) AttributeBag {
	var entries Attributes
	for _, e := range b.attributes {
		if predicate(e) {
			entries = append(entries, e)
		}
	}
	return AttributeBag{entries}
}

// WhereStartsWith retains names starting with any of the nonempty prefixes.
func (b AttributeBag) WhereStartsWith(prefixes ...string) AttributeBag {
	return b.selectEntries(func(e Attribute) bool { return attributeStartsWith(e.Name, prefixes) })
}

// WhereDoesntStartWith excludes names starting with any nonempty prefix.
func (b AttributeBag) WhereDoesntStartWith(prefixes ...string) AttributeBag {
	return b.selectEntries(func(e Attribute) bool { return !attributeStartsWith(e.Name, prefixes) })
}

// ThatStartWith is an alias for WhereStartsWith.
func (b AttributeBag) ThatStartWith(prefixes ...string) AttributeBag {
	return b.WhereStartsWith(prefixes...)
}

// OnlyProps retains declared prop names and their Laravel kebab-case spellings.
func (b AttributeBag) OnlyProps(names ...string) AttributeBag {
	return b.Only(ExtractPropNames(names...)...)
}

// ExceptProps excludes declared prop names and their Laravel kebab-case spellings.
func (b AttributeBag) ExceptProps(names ...string) AttributeBag {
	return b.Except(ExtractPropNames(names...)...)
}

func propKebab(name string) string {
	plain := true
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 0x80 || (c >= 'A' && c <= 'Z') || c <= ' ' {
			plain = false
			break
		}
	}
	if plain {
		return name
	}
	var kebab strings.Builder
	kebab.Grow(len(name) + 4)
	wordStart := true
	for _, r := range name {
		if unicode.IsSpace(r) {
			wordStart = wordStart || strings.ContainsRune(" \t\r\n\v\f", r)
			continue
		}
		if wordStart && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		if kebab.Len() > 0 && r >= 'A' && r <= 'Z' {
			kebab.WriteByte('-')
		}
		kebab.WriteRune(unicode.ToLower(r))
		wordStart = false
	}
	return kebab.String()
}

// ExtractPropNames returns each prop name followed by its Laravel kebab case.
// For example, "itemCount" expands to "itemCount", "item-count".
func ExtractPropNames(names ...string) []string {
	out := make([]string, 0, len(names)*2)
	for _, name := range names {
		out = append(out, name, propKebab(name))
	}
	return out
}

// Prepends marks a default to place before the supplied value on Merge.
func (b AttributeBag) Prepends(value AttributeValue) AttributeValue {
	return prependedAttribute{value}
}

// Get returns the non-null value at the exact name. For path existence,
// including null values, use Has.
func (b AttributeBag) Get(name string) (AttributeValue, bool) {
	i := attributeIndex(b.attributes, name)
	if i < 0 || b.attributes[i].Value == nil {
		return nil, false
	}
	return cloneAttributeValue(b.attributes[i].Value), true
}

// Has reports whether every key or dotted path exists, including null values.
func (b AttributeBag) Has(keys ...string) bool {
	for _, key := range keys {
		if !b.hasPath(key) {
			return false
		}
	}
	return true
}

// HasAny reports whether at least one key or dotted path exists.
func (b AttributeBag) HasAny(keys ...string) bool {
	for _, key := range keys {
		if b.hasPath(key) {
			return true
		}
	}
	return false
}

// Missing reports whether at least one key or dotted path is absent.
func (b AttributeBag) Missing(keys ...string) bool { return !b.Has(keys...) }

func (b AttributeBag) hasPath(path string) bool {
	entries := b.attributes
	if attributeIndex(entries, path) >= 0 {
		return true
	}
	for {
		key, rest, more := strings.Cut(path, ".")
		i := attributeIndex(entries, key)
		if i < 0 {
			return false
		}
		if !more {
			return true
		}
		entries, _ = entries[i].Value.(Attributes)
		path = rest
	}
}

// First returns the first value and true, or nil and false if the bag is empty
// or starts with null.
func (b AttributeBag) First() (AttributeValue, bool) {
	if len(b.attributes) == 0 || b.attributes[0].Value == nil {
		return nil, false
	}
	return cloneAttributeValue(b.attributes[0].Value), true
}

// IsEmpty reports whether any attributes are rendered, with an error for arrays.
func (b AttributeBag) IsEmpty() (bool, error) {
	s, err := b.render(true)
	return s == "", err
}

// IsNotEmpty reports whether the bag renders any attributes.
func (b AttributeBag) IsNotEmpty() (bool, error) {
	empty, err := b.IsEmpty()
	return !empty, err
}

// When runs callback when condition is true, or the optional fallback when
// false. A nil callback result leaves the bag unchanged.
func (b AttributeBag) When(condition bool, callback func(AttributeBag, bool) any, otherwise ...func(AttributeBag, bool) any) any {
	return b.conditional(condition, condition, callback, otherwise)
}

// Unless runs callback when condition is false, or the optional fallback when true.
func (b AttributeBag) Unless(condition bool, callback func(AttributeBag, bool) any, otherwise ...func(AttributeBag, bool) any) any {
	return b.conditional(!condition, condition, callback, otherwise)
}

func (b AttributeBag) conditional(selected, condition bool, callback func(AttributeBag, bool) any, otherwise []func(AttributeBag, bool) any) any {
	if !selected {
		callback = nil
		if len(otherwise) > 0 {
			callback = otherwise[0]
		}
	}
	if callback != nil {
		if v := callback(b, condition); v != nil {
			return v
		}
	}
	return b
}

// All returns a detached copy in bag order, optionally restricted to names.
// Shared subgraphs stay shared inside the detached copy.
func (b AttributeBag) All(keys ...string) Attributes {
	if keys != nil {
		b = b.Only(keys...)
	}
	copy := attributeCopier{trusted: true}
	entries, _, _ := copy.value(b.attributes, encode.DefaultDepth+1)
	return entries.(Attributes)
}

// HTML returns the bag as trusted markup with safely quoted attribute values.
// It returns empty markup on error. Use RenderHTML to receive an error instead.
func (b AttributeBag) HTML() HTML {
	h, _ := b.RenderHTML()
	return h
}

// RenderHTML serializes safely quoted attributes, preserving existing HTML 4
// entities. It does not validate the semantics of names or values, such as URLs
// or JavaScript event handlers.
func (b AttributeBag) RenderHTML() (HTML, error) {
	s, err := b.render(true)
	return TrustedHTML(s), err
}

// String returns Laravel's untrusted attribute serialization for compatibility,
// or empty text if a value cannot be rendered. Use HTML or RenderHTML to obtain
// safe markup. A literal quote in Laravel's output is backslash-prefixed,
// which does not escape that delimiter in HTML.
func (b AttributeBag) String() string {
	s, _ := b.render(false)
	return s
}

// MarshalJSON serializes the underlying PHP array with Blade's default JSON flags.
func (b AttributeBag) MarshalJSON() ([]byte, error) {
	remaining := maxAttributeNodes
	value, err := attributeJSON(b.attributes, &remaining)
	if err != nil {
		return nil, err
	}
	s, err := encode.EncodeJSON(value, encode.BladeDefault, encode.DefaultDepth, encode.UnlimitedOutput)
	if err != nil {
		return nil, err
	}
	return []byte(s), nil
}

// JSON has no reference syntax. Bound the number of expanded nodes before
// converting a shared attribute graph to the encoder's tree representation.
func attributeJSON(v AttributeValue, remaining *int) (encode.JSONValue, error) {
	if *remaining == 0 {
		return nil, ErrInvalidAttributeValue
	}
	(*remaining)--
	switch v := v.(type) {
	case Attributes:
		if len(v) > *remaining {
			return nil, ErrInvalidAttributeValue
		}
		entries := make(encode.Array, 0, len(v))
		for _, e := range v {
			child, err := attributeJSON(e.Value, remaining)
			if err != nil {
				return nil, err
			}
			entries = append(entries, encode.Entry{Key: e.Name, Value: child})
		}
		return entries, nil
	case HTML, StringableAttribute, EscapableAttribute:
		return encode.Object{}, nil
	case prependedAttribute:
		child, err := attributeJSON(v.value, remaining)
		return encode.Object{{Key: "value", Value: child}}, err
	default:
		return v, nil
	}
}

func (b AttributeBag) render(safe bool) (string, error) {
	var out strings.Builder
	for _, e := range b.attributes {
		var text string
		switch v := e.Value.(type) {
		case nil:
			continue
		case bool:
			if !v {
				continue
			}
			if e.Name != "x-data" && !strings.HasPrefix(e.Name, "wire:") {
				text = e.Name
			}
		default:
			var err error
			text, err = attributeText(v)
			if err != nil {
				return "", err
			}
		}
		if out.Len() != 0 {
			out.WriteByte(' ')
		}
		out.WriteString(e.Name)
		out.WriteString("=\"")
		text = strings.Trim(text, " \t\n\r\x00\v")
		if safe {
			out.WriteString(encode.EscapeAttribute(text))
		} else {
			out.WriteString(strings.ReplaceAll(text, "\"", "\\\""))
		}
		out.WriteByte('"')
	}
	return out.String(), nil
}

func validateAttributeName(name string) error {
	if name == "" || !utf8.ValidString(name) {
		return fmt.Errorf("%w: %q", ErrInvalidAttributeName, name)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= ' ' || c == 0x7f || strings.ContainsRune("/=\"'<>", rune(c)) {
			return fmt.Errorf("%w: %q", ErrInvalidAttributeName, name)
		}
	}
	return nil
}

func attributeStartsWith(name string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func attributeIndex(entries Attributes, name string) int {
	return slices.IndexFunc(entries, func(e Attribute) bool { return e.Name == name })
}

type attributeBuilder struct {
	entries Attributes
	index   map[string]int
}

func newAttributeBuilder(size int) attributeBuilder {
	if size <= 8 {
		return attributeBuilder{entries: make(Attributes, 0, size)}
	}
	return attributeBuilder{make(Attributes, 0, size), make(map[string]int, size)}
}

func (b *attributeBuilder) put(e Attribute) {
	if b.index != nil {
		if i, ok := b.index[e.Name]; ok {
			b.entries[i] = e
			return
		}
		b.index[e.Name] = len(b.entries)
		b.entries = append(b.entries, e)
		return
	}
	for i := range b.entries {
		if b.entries[i].Name == e.Name {
			b.entries[i] = e
			return
		}
	}
	if len(b.entries) == 8 {
		b.index = make(map[string]int, 16)
		for i, item := range b.entries {
			b.index[item.Name] = i
		}
		b.index[e.Name] = len(b.entries)
	}
	b.entries = append(b.entries, e)
}

// Limit both wide inputs and the number of references visited while admitting
// caller-owned values. Already-owned values only need a detached graph copy,
// with no expansion of shared subgraphs.
const maxAttributeNodes = 100_000

type attributeSliceID struct {
	first *Attribute
	len   int
}

type attributeCopy struct {
	entries Attributes
	height  int
	active  bool
}

type attributeCopier struct {
	remaining int
	trusted   bool
	slices    map[attributeSliceID]attributeCopy
}

func cloneAttributeValue(v AttributeValue) AttributeValue {
	copy := attributeCopier{trusted: true}
	copied, _, _ := copy.value(v, encode.DefaultDepth)
	return copied
}

func copyAttributeValue(v AttributeValue, depth int) (AttributeValue, error) {
	copy := attributeCopier{remaining: maxAttributeNodes}
	copied, _, err := copy.value(v, depth)
	return copied, err
}

func (c *attributeCopier) value(v AttributeValue, depth int) (AttributeValue, int, error) {
	if !c.trusted {
		if c.remaining == 0 {
			return nil, 0, ErrInvalidAttributeValue
		}
		c.remaining--
	}
	switch v := v.(type) {
	case nil, bool, string, HTML, StringableAttribute, EscapableAttribute, int64, uint64, float64:
		return v, 0, nil
	case int:
		return int64(v), 0, nil
	case int8:
		return int64(v), 0, nil
	case int16:
		return int64(v), 0, nil
	case int32:
		return int64(v), 0, nil
	case uint:
		return uint64(v), 0, nil
	case uint8:
		return uint64(v), 0, nil
	case uint16:
		return uint64(v), 0, nil
	case uint32:
		return uint64(v), 0, nil
	case uintptr:
		return uint64(v), 0, nil
	case float32:
		return float64(v), 0, nil
	case Attributes:
		if depth <= 0 {
			break
		}
		if len(v) == 0 {
			return Attributes{}, 1, nil
		}
		id := attributeSliceID{&v[0], len(v)}
		if cached, ok := c.slices[id]; ok {
			if cached.active || cached.height > depth {
				break
			}
			return cached.entries, cached.height, nil
		}
		if !c.trusted && len(v) > c.remaining {
			break
		}
		if c.slices == nil {
			c.slices = make(map[attributeSliceID]attributeCopy)
		}
		c.slices[id] = attributeCopy{active: true}
		out := newAttributeBuilder(len(v))
		height := 1
		for _, e := range v {
			child, h, err := c.value(e.Value, depth-1)
			if err != nil {
				return nil, 0, err
			}
			height = max(height, h+1)
			out.put(Attribute{e.Name, child})
		}
		c.slices[id] = attributeCopy{entries: out.entries, height: height}
		return out.entries, height, nil
	case prependedAttribute:
		if depth > 0 {
			child, height, err := c.value(v.value, depth-1)
			return prependedAttribute{child}, height + 1, err
		}
	}
	return nil, 0, fmt.Errorf("%w: %T", ErrInvalidAttributeValue, v)
}

func sanitizeBound(v AttributeValue) AttributeValue {
	switch v := v.(type) {
	case string:
		return encode.Escape(v, true)
	case StringableAttribute:
		return encode.Escape(string(v), true)
	case HTML:
		return v.String()
	case EscapableAttribute:
		v.Escape = true
		return v
	case prependedAttribute:
		return prependedAttribute{sanitizeBound(v.value)}
	default:
		return v
	}
}

func escapeAttributeDefault(v AttributeValue, escape bool) (AttributeValue, error) {
	if escape {
		switch v.(type) {
		case string, int64, uint64, float64, Attributes:
			s, err := attributeText(v)
			if err != nil {
				return nil, err
			}
			return encode.Escape(s, true), nil
		}
	}
	return v, nil
}

func appendAttribute(name string, def, value AttributeValue) (string, error) {
	var first, second string
	var err error
	includeFirst := truthy(def)
	includeSecond := name == "style" || truthy(value)
	if style, ok := def.(string); name == "style" && ok && style != "" {
		first, includeFirst = encode.FinishStyle(style), true
	} else if includeFirst {
		first, err = attributeText(def)
		if err != nil {
			return "", err
		}
	}
	if includeSecond {
		second, err = attributeText(value)
		if err != nil {
			return "", err
		}
		if name == "style" {
			second = encode.FinishStyle(second)
		}
	}
	switch {
	case includeFirst && includeSecond && first != second:
		return first + " " + second, nil
	case includeFirst:
		return first, nil
	default:
		return second, nil
	}
}

func truthy(v AttributeValue) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case int64:
		return v != 0
	case uint64:
		return v != 0
	case float64:
		return v != 0
	case string:
		return v != "" && v != "0"
	case Attributes:
		return len(v) != 0
	default:
		return true // PHP objects remain truthy even when their text is empty.
	}
}

func attributeText(v AttributeValue) (string, error) {
	switch v := v.(type) {
	case nil:
		return "", nil
	case bool:
		if v {
			return "1", nil
		}
		return "", nil
	case string:
		return v, nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case uint64:
		return strconv.FormatUint(v, 10), nil
	case float64:
		return attributeFloat(v), nil
	case HTML:
		return v.String(), nil
	case StringableAttribute:
		return string(v), nil
	case EscapableAttribute:
		if v.Escape {
			return encode.Escape(v.Text, true), nil
		}
		return v.Text, nil
	case prependedAttribute:
		return attributeText(v.value)
	case Attributes:
		return "", ErrAttributeArrayAsText
	default:
		return "", ErrInvalidAttributeValue
	}
}

func attributeFloat(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NAN"
	case math.IsInf(v, 1):
		return "INF"
	case math.IsInf(v, -1):
		return "-INF"
	}
	s := strconv.FormatFloat(v, 'g', 14, 64)
	mantissa, exponent, hasExponent := strings.Cut(s, "e")
	if !hasExponent {
		return s
	}
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	return mantissa + "E" + exponent[:1] + strings.TrimLeft(exponent[1:], "0")
}
