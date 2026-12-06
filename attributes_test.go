package goblade

import (
	"github.com/bowerbird-si/goblade/internal/testfixture"

	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade/internal/encode"
)

func TestLaravelAttributes(t *testing.T) {
	path := testfixture.Path(t, filepath.Join("..", "oxblade", "conformance"), "encode", "attributes.jsonl")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	line, passed := 0, 0
	for scanner.Scan() {
		line++
		var data struct {
			Input    []any
			Op       string
			Args     any
			Expected any
		}
		dec := json.NewDecoder(strings.NewReader(scanner.Text()))
		dec.UseNumber()
		if err := dec.Decode(&data); err != nil {
			t.Fatalf("fixture %d: %v", line, err)
		}
		if t.Run(fmt.Sprintf("%03d/%s", line, data.Op), func(t *testing.T) {
			bag := mustBag(t, oracleAttributes(t, data.Input)...)
			actual, err := runAttributeCase(t, bag, data.Op, data.Args)
			switch {
			case errors.Is(err, ErrAttributeArrayAsText):
				actual = map[string]any{"error": "array"}
			case err != nil:
				t.Fatal(err)
			}
			if got, want := attributeOracleJSON(t, actual), attributeOracleJSON(t, data.Expected); got != want {
				t.Errorf("args %v\n got %s\nwant %s", data.Args, got, want)
			}
		}) {
			passed++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if line != 284 {
		t.Fatalf("read %d fixtures, want 284", line)
	}
	t.Logf("attributes: %d/%d fixtures passed", passed, line)
}

func attributeOracleJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mustBag(t *testing.T, entries ...Attribute) AttributeBag {
	t.Helper()
	bag, err := NewAttributeBag(entries...)
	if err != nil {
		t.Fatal(err)
	}
	return bag
}

func oracleAttribute(t *testing.T, data any) AttributeValue {
	t.Helper()
	switch v := data.(type) {
	case nil, bool, string:
		return v
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			t.Fatal(err)
		}
		return n
	case map[string]any:
		for kind, raw := range v {
			switch kind {
			case "array":
				return oracleAttributes(t, raw.([]any))
			case "float":
				n, err := strconv.ParseUint(raw.(string), 16, 64)
				if err != nil {
					t.Fatal(err)
				}
				return math.Float64frombits(n)
			case "bytes":
				b, err := hex.DecodeString(raw.(string))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			case "html":
				return TrustedHTML(raw.(string))
			case "stringable":
				return StringableAttribute(raw.(string))
			case "escapable":
				fields := raw.([]any)
				return EscapableAttribute{Text: fields[0].(string), Escape: fields[1].(bool)}
			case "prepended":
				return (AttributeBag{}).Prepends(oracleAttribute(t, raw))
			}
		}
	}
	t.Fatalf("unexpected attribute fixture value %#v", data)
	return nil
}

func oracleAttributes(t *testing.T, list []any) Attributes {
	t.Helper()
	entries := make(Attributes, 0, len(list))
	for _, item := range list {
		pair := item.([]any)
		entries = append(entries, Attribute{fmt.Sprint(oracleAttribute(t, pair[0])), oracleAttribute(t, pair[1])})
	}
	return entries
}

func tagValue(value AttributeValue) any {
	switch v := value.(type) {
	case Attributes:
		return map[string]any{"array": tagEntries(v)}
	case HTML:
		return map[string]any{"html": v.String()}
	case StringableAttribute:
		return map[string]any{"stringable": string(v)}
	case EscapableAttribute:
		return map[string]any{"escapable": []any{v.Text, v.Escape}}
	case prependedAttribute:
		return map[string]any{"prepended": tagValue(v.value)}
	case float64:
		return map[string]any{"float": fmt.Sprintf("%016x", math.Float64bits(v))}
	default:
		return v
	}
}

func tagEntries(entries Attributes) [][]any {
	result := make([][]any, 0, len(entries))
	for _, e := range entries {
		var key any = e.Name
		if integer, ok := encode.IntegerKey(e.Name); ok {
			key = integer
		}
		result = append(result, []any{key, tagValue(e.Value)})
	}
	return result
}

func runAttributeCase(t *testing.T, bag AttributeBag, op string, args any) (any, error) {
	t.Helper()
	keys := func() []string {
		items := args.([]any)
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.(string))
		}
		return out
	}
	snapshot := func(b AttributeBag, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		var html map[string]string
		switch _, err := b.RenderHTML(); {
		case errors.Is(err, ErrAttributeArrayAsText):
			html = map[string]string{"error": "array"}
		case err != nil:
			return nil, err
		default:
			html = map[string]string{"output": b.String()}
		}
		return map[string]any{"raw": tagEntries(b.All()), "html": html}, nil
	}
	switch op {
	case "bag":
		return snapshot(bag, nil)
	case "merge":
		list := args.([]any)
		return snapshot(bag.Merge(oracleAttributes(t, list[1].([]any)), list[0].(bool)))
	case "class", "style":
		var css []CSSEntry
		for i, entry := range args.([]any) {
			pair := entry.([]any)
			text := pair[0].(string)
			if len(pair) == 1 {
				css = append(css, CSSEntry{Key: strconv.Itoa(i), Text: text})
			} else {
				css = append(css, CSSEntry{Key: text, Enabled: pair[1].(bool)})
			}
		}
		if op == "class" {
			return snapshot(bag.Class(css...))
		}
		return snapshot(bag.Style(css...))
	case "only":
		return snapshot(bag.Only(keys()...), nil)
	case "except":
		return snapshot(bag.Except(keys()...), nil)
	case "only_props":
		return snapshot(bag.OnlyProps(keys()...), nil)
	case "except_props":
		return snapshot(bag.ExceptProps(keys()...), nil)
	case "where_starts_with":
		return snapshot(bag.WhereStartsWith(keys()...), nil)
	case "where_doesnt_start_with":
		return snapshot(bag.WhereDoesntStartWith(keys()...), nil)
	case "that_start_with":
		return snapshot(bag.ThatStartWith(keys()...), nil)
	case "has":
		return bag.Has(keys()...), nil
	case "has_any":
		return bag.HasAny(keys()...), nil
	case "missing":
		return bag.Missing(keys()...), nil
	case "first":
		v, ok := bag.First()
		if !ok {
			v = "fallback"
		}
		return tagValue(v), nil
	case "get", "offset_get", "offset_exists":
		v, ok := bag.Get(args.(string))
		if op == "offset_exists" {
			return ok, nil
		}
		if !ok && op == "get" {
			v = "fallback"
		}
		return tagValue(v), nil
	case "index_mutation":
		updated, err := bag.WithRaw(args.(string), "&NEW")
		return snapshot(updated.Except("disabled"), err)
	case "is_empty":
		return bag.IsEmpty()
	case "is_not_empty":
		return bag.IsNotEmpty()
	case "all", "get_attributes", "iterator", "json_serialize", "to_array":
		return tagValue(bag.All()), nil
	case "all_for":
		return tagValue(bag.All(keys()...)), nil
	case "json_bytes":
		data, err := bag.MarshalJSON()
		return string(data), err
	case "invoke":
		merged, err := bag.Merge(oracleAttributes(t, args.([]any)), true)
		if err != nil {
			return nil, err
		}
		return merged.render(false)
	case "filter":
		return snapshot(bag.Filter(func(v AttributeValue, key string) bool {
			_, ok := v.(string)
			return ok && strings.Contains(key, "-")
		}), nil)
	case "extract_prop_names":
		var props Attributes
		for i, name := range ExtractPropNames(keys()...) {
			props = append(props, Attribute{strconv.Itoa(i), name})
		}
		return tagValue(props), nil
	case "prepends":
		return tagValue(bag.Prepends(args)), nil
	case "when", "unless", "when_null", "unless_null", "when_scalar", "unless_scalar":
		apply := bag.When
		if strings.HasPrefix(op, "unless") {
			apply = bag.Unless
		}
		var result any
		switch {
		case strings.HasSuffix(op, "_null"):
			result = apply(args.(bool), func(AttributeBag, bool) any { return nil })
		case strings.HasSuffix(op, "_scalar"):
			result = apply(args.(bool), func(AttributeBag, bool) any { return "selected" })
		default:
			list := args.([]any)
			var otherwise []func(AttributeBag, bool) any
			if list[1].(bool) {
				otherwise = append(otherwise, func(b AttributeBag, _ bool) any { return b.Only("style") })
			}
			result = apply(list[0].(bool), func(b AttributeBag, condition bool) any {
				if condition {
					return b.Only("id")
				}
				return b.Only("class")
			}, otherwise...)
		}
		if b, ok := result.(AttributeBag); ok {
			return snapshot(b, nil)
		}
		return result, nil
	case "bound":
		pair := args.([]any)
		return snapshot(bag.InsertBound(pair[0].(string), oracleAttribute(t, pair[1])))
	case "literal":
		return snapshot(bag.InsertLiteral("literal", args.(string)))
	case "literal_echo":
		return snapshot(bag.InsertLiteral("title", "before "+encode.Escape(args.(string), true)+" after"))
	case "bare":
		for _, name := range []string{"required", "wire:model", "x-data"} {
			var err error
			bag, err = bag.InsertBound(name, true)
			if err != nil {
				return nil, err
			}
		}
		return snapshot(bag, nil)
	case "forward":
		local := mustBag(t, oracleAttributes(t, args.([]any))...)
		return snapshot(local.Forward(bag))
	case "set_attributes":
		return snapshot(NewAttributeBag(oracleAttributes(t, args.([]any))...))
	default:
		t.Fatalf("unknown attribute operation %q", op)
		return nil, nil
	}
}

func TestAttributeBagIsolation(t *testing.T) {
	nested := Attributes{{"path", "original"}}
	input := Attributes{{"data", nested}, {"id", "old"}}
	bag := mustBag(t, input...)
	input[1].Value = "input mutated"
	nested[0].Value = "nested input mutated"
	got, _ := bag.Get("data")
	got.(Attributes)[0].Value = "get mutated"
	first, _ := bag.First()
	first.(Attributes)[0].Value = "first mutated"
	all := bag.All()
	all[0].Value.(Attributes)[0].Value = "all mutated"
	bag.Filter(func(v AttributeValue, name string) bool {
		if name == "data" {
			v.(Attributes)[0].Value = "filter mutated"
		}
		return true
	})
	updated, err := bag.InsertBound("id", "new")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := bag.Get("id"); v != "old" {
		t.Fatalf("original value changed: %q", v)
	}
	if v, _ := updated.Get("id"); v != "new" {
		t.Fatalf("updated value not set: %q", v)
	}
	removed := bag.Except("data.path")
	if removed.Has("data.path") || !bag.Has("data.path") {
		t.Fatal("dot removal changed the wrong bag")
	}
	if v, _ := bag.Get("data"); v.(Attributes)[0].Value != "original" {
		t.Fatalf("nested immutable value changed: %v", v)
	}
	cyclic := Attributes{{Name: "self"}}
	cyclic[0].Value = cyclic
	if _, err := NewAttributeBag(Attribute{"data", cyclic}); !errors.Is(err, ErrInvalidAttributeValue) {
		t.Fatalf("cyclic input: got %v, want ErrInvalidAttributeValue", err)
	}
}

func TestAttributeNameValidation(t *testing.T) {
	for _, name := range []string{"", "\x00", "\x7f", "a\fb", "a b", "a\nb", "a\tb", "x=y", "x/y", "x<y", "x>y", "x\"y", "x'y", "\xff"} {
		var bag AttributeBag
		if _, err := bag.InsertBound(name, "value"); !errors.Is(err, ErrInvalidAttributeName) {
			t.Errorf("InsertBound(%q) = %v, want ErrInvalidAttributeName", name, err)
		}
		if _, err := bag.InsertLiteral(name, "value"); !errors.Is(err, ErrInvalidAttributeName) {
			t.Errorf("InsertLiteral(%q) = %v, want ErrInvalidAttributeName", name, err)
		}
		if _, err := bag.Merge(Attributes{{name, "value"}}, false); !errors.Is(err, ErrInvalidAttributeName) {
			t.Errorf("Merge(%q) = %v, want ErrInvalidAttributeName", name, err)
		}
	}
}

func TestAttributeHTMLSafety(t *testing.T) {
	bag := mustBag(t, Attribute{"title", ` " onmouseover="evil &amp; <b> ' `})
	bag, err := bag.InsertBound("data-raw", `&amp; "<b>'`)
	if err != nil {
		t.Fatal(err)
	}
	bag, err = bag.InsertBound("aria-label", TrustedHTML(`" &amp; <i>`))
	if err != nil {
		t.Fatal(err)
	}
	want := `title="&quot; onmouseover=&quot;evil &amp; &lt;b&gt; '" data-raw="&amp;amp; &quot;&lt;b&gt;&#039;" aria-label="&quot; &amp; &lt;i&gt;"`
	if got := bag.HTML().String(); got != want {
		t.Errorf("HTML = %s, want %s", got, want)
	}
}

func ExampleAttributeBag() {
	var bag AttributeBag
	bag, _ = bag.InsertBound("title", "A & B")
	bag, _ = bag.Class(CSSEntry{Key: "0", Text: "button"}, CSSEntry{Key: "active", Enabled: true})
	fmt.Println(bag.HTML().String())
	// Output: class="button active" title="A &amp; B"
}

func TestAttributeCopySharesDAG(t *testing.T) {
	leaf := Attributes{{"name", "original"}}
	graph := leaf
	for range 30 {
		graph = Attributes{{"left", graph}, {"right", graph}}
	}
	b := mustBag(t, Attribute{"data", graph}, Attribute{"also", graph})
	leaf[0].Value = "input mutated"
	all := b.All()
	left := all[0].Value.(Attributes)
	also := all[1].Value.(Attributes)
	if &left[0] != &also[0] || &left[0] == &graph[0] {
		t.Fatal("detached copy did not preserve sharing")
	}
	for range 30 {
		a, sibling := left[0].Value.(Attributes), left[1].Value.(Attributes)
		if &a[0] != &sibling[0] {
			t.Fatal("shared subgraph expanded")
		}
		left = a
	}
	if left[0].Value != "original" {
		t.Fatal("input mutation leaked into bag")
	}
	left[0].Value = "output mutated"
	path := "data." + strings.Repeat("left.", 30) + "name"
	if !b.Has(path) {
		t.Fatal("missing nested path")
	}
	detached, _ := b.Get("data")
	for level := 0; level < 30; level++ {
		detached = detached.(Attributes)[0].Value
	}
	if got := detached.(Attributes)[0].Value; got != "original" {
		t.Fatalf("output mutation leaked into bag: %v", got)
	}
	if b.Except(path).Has(path) || !b.Except(path).Has("also."+strings.Repeat("left.", 30)+"name") {
		t.Fatal("path removal mutated an alias")
	}
	if _, err := b.MarshalJSON(); !errors.Is(err, ErrInvalidAttributeValue) {
		t.Fatalf("JSON expanded the shared graph: %v", err)
	}
}

func TestAttributeCopyCycleAndBudget(t *testing.T) {
	a, b := Attributes{{Name: "child"}}, Attributes{{Name: "back"}}
	a[0].Value, b[0].Value = b, prependedAttribute{a}
	if _, err := copyAttributeValue(a, encode.DefaultDepth); !errors.Is(err, ErrInvalidAttributeValue) {
		t.Fatalf("cycle: %v", err)
	}
	wide := make(Attributes, maxAttributeNodes)
	if _, err := copyAttributeValue(wide, encode.DefaultDepth); !errors.Is(err, ErrInvalidAttributeValue) {
		t.Fatalf("copy budget: %v", err)
	}
	// The same slice may be shallow enough on one path and too deep on another.
	leaf := Attributes{{"value", "x"}}
	x := Attributes{{"shallow", leaf}, {"deep", Attributes{{"child", leaf}}}}
	if _, err := copyAttributeValue(x, 2); !errors.Is(err, ErrInvalidAttributeValue) {
		t.Fatalf("memoized copy bypassed depth check: %v", err)
	}
}
