package conformance

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/goblade/pagination"
	"github.com/bowerbird-si/laravel-go-format/carbon"
)

func readData(t *testing.T, c fixture, setup fixtureSetup) map[string]any {
	t.Helper()
	raw := readFile(t, c.dir+"/data.json")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	reader := fixtureDecoder{d, budget.New(budget.Limits{}), cmp.Or(setup.URL, "https://example.test/places")}
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		t.Fatalf("%s: data must be a JSON object", c.id)
	}
	obj, err := reader.object()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Token(); err != io.EOF {
		t.Fatalf("%s: trailing data after fixture object", c.id)
	}
	out := make(map[string]any, len(obj))
	for _, e := range obj {
		out[e.Key.(string)] = e.Value
	}
	if setup.Register == "methods" || c.id == "components/typed-view-model-method" {
		if dest, ok := out["destination"].(*collections.Collection); ok {
			out["destination"] = destination{Name: fixtureField(dest, "name").(string)}
		}
		if city, ok := out["city"].(*collections.Collection); ok {
			out["city"] = fixtureCity{city}
		}
		if mission, ok := out["mission"].(*collections.Collection); ok {
			out["mission"] = fixtureMission{fixtureField(mission, "name").(string)}
		}
		if user, ok := out["user"].(*collections.Collection); ok {
			out["user"] = fixtureUser{fixtureField(user, "admin").(bool)}
		}
		if action, ok := out["action"].(*collections.Collection); ok {
			out["action"] = fixtureAction{action}
		}
	}
	return out
}

type fixtureAction struct{ attrs *collections.Collection }

func (a fixtureAction) GetExtraAttributes() map[string]any {
	out := make(map[string]any)
	if a.attrs != nil {
		for i := range a.attrs.Len() {
			k, v := a.attrs.At(i)
			if s, ok := k.Unwrap().(string); ok {
				out[s] = v.Unwrap()
			}
		}
	}
	return out
}

type destination struct{ Name string }

func (d destination) Title(suffix string) string { return d.Name + suffix }

type fixtureDecoder struct {
	*json.Decoder
	b    *budget.Budget
	path string
}

func (d fixtureDecoder) next() (any, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := tok.(type) {
	case json.Number:
		if i, err := strconv.Atoi(string(x)); err == nil {
			return i, nil
		}
		return x.Float64()
	case json.Delim:
		switch x {
		case '[':
			list := make([]any, 0)
			for d.More() {
				item, err := d.next()
				if err != nil {
					return nil, err
				}
				list = append(list, item)
			}
			_, err := d.Token()
			return list, err
		case '{':
			fields, err := d.object()
			if err != nil {
				return nil, err
			}
			return d.tagged(fields)
		}
		return nil, fmt.Errorf("unexpected JSON delimiter %q", x)
	default:
		return tok, nil
	}
}

func (d fixtureDecoder) object() ([]collections.Entry, error) {
	var fields []collections.Entry
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		v, err := d.next()
		if err != nil {
			return nil, err
		}
		fields = append(fields, collections.Entry{Key: k, Value: v})
	}
	_, err := d.Token()
	return fields, err
}

var oracleTime = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func (d fixtureDecoder) tagged(fields []collections.Entry) (any, error) {
	byKey := make(map[string]any, len(fields))
	for _, e := range fields {
		byKey[e.Key.(string)] = e.Value
	}
	if len(fields) == 1 {
		switch fields[0].Key {
		case "$html":
			if s, ok := byKey["$html"].(string); ok {
				return goblade.TrustedHTML(s), nil
			}
		case "$collection":
			return collections.Collect(byKey["$collection"], d.b)
		case "$object":
			if o, ok := byKey["$object"].(*collections.Collection); ok {
				return fixtureObject{o}, nil
			}
		case "$date":
			return fixtureDate(byKey["$date"])
		case "$paginator":
			return decodePaginator(byKey["$paginator"], d.path)
		case "$errors":
			return oracleErrors(byKey["$errors"])
		}
	}
	switch byKey["t"] {
	case "float":
		if bits, ok := byKey["bits"].(string); ok {
			u, err := strconv.ParseUint(bits, 16, 64)
			return math.Float64frombits(u), err
		}
		if s, ok := byKey["v"].(string); ok {
			return strconv.ParseFloat(s, 64)
		}
	case "int":
		if s, ok := byKey["v"].(string); ok {
			return strconv.Atoi(s)
		}
	case "date":
		return fixtureDate(byKey["v"])
	case "map":
		if rows, ok := byKey["v"].([]any); ok {
			entries := make([]collections.Entry, 0, len(rows))
			for _, row := range rows {
				pair, ok := row.([]any)
				if !ok || len(pair) != 2 {
					return nil, fmt.Errorf("ordered map rows must be pairs")
				}
				entries = append(entries, collections.Entry{Key: pair[0], Value: pair[1]})
			}
			return collections.New(entries, d.b)
		}
	}
	return collections.New(fields, d.b)
}

func fixtureDate(v any) (carbon.DateTime, error) {
	s, ok := v.(string)
	if !ok {
		return carbon.DateTime{}, fmt.Errorf("fixture date must be a string")
	}
	zone := "UTC"
	if before, after, cut := strings.Cut(s, "["); cut {
		s, zone = before, strings.TrimSuffix(after, "]")
	}
	d, err := carbon.Parse(s, zone, carbon.FromTime(oracleTime))
	if err != nil || zone == "UTC" {
		return d, err
	}
	return d.SetTimezone(zone)
}

type fixtureObject struct{ *collections.Collection }

func (fixtureObject) GobladeObject() {}

func fixtureField(c *collections.Collection, name string) any {
	for i := 0; i < c.Len(); i++ {
		k, v := c.At(i)
		if k.Unwrap() == name {
			return v.Unwrap()
		}
	}
	return nil
}

type fixtureCity struct{ scores *collections.Collection }

func (f fixtureCity) ScoreFor(key string) any { return fixtureField(f.scores, key) }

type fixtureMission struct{ name string }

func (f fixtureMission) Label() string { return f.name }

type fixtureUser struct{ admin bool }

func (f fixtureUser) IsAdmin() bool { return f.admin }

// fixturePaginator implements the PHP fixture's view-facing builder on top of
// the real paginator. Query and fragment changes operate on a local copy.
type fixturePaginator struct {
	*pagination.LengthAwareView
	path, fragment string
	side           int
	query          []pagination.Query
	ctx            context.Context
	env            *goblade.Environment
}

func decodePaginator(v any, defaultPath string) (fixturePaginator, error) {
	fields, ok := v.(*collections.Collection)
	if !ok {
		return fixturePaginator{}, fmt.Errorf("invalid paginator data: %T", v)
	}
	items, hasItems := fixtureField(fields, "items").([]any)
	total, hasTotal := fixtureField(fields, "total").(int)
	perPage, hasPerPage := fixtureField(fields, "per_page").(int)
	page, hasPage := fixtureField(fields, "current_page").(int)
	if !hasItems || !hasTotal || !hasPerPage || !hasPage {
		return fixturePaginator{}, fmt.Errorf("invalid paginator fields")
	}
	path, _ := fixtureField(fields, "path").(string)
	base, fragment, _ := strings.Cut(cmp.Or(path, defaultPath), "#")
	p := fixturePaginator{path: base, fragment: fragment, side: 3}
	p.LengthAwareView = pagination.NewLengthAware(items, total, perPage, page)
	return p.rebuild(), nil
}

func (p fixturePaginator) rebuild() fixturePaginator {
	path := p.path
	if p.fragment != "" {
		path += "#" + p.fragment
	}
	p.LengthAwareView = pagination.NewLengthAware(p.Items(), p.Total(), p.PerPage(), p.CurrentPage(),
		pagination.WithPath(path), pagination.WithQuery(p.query...), pagination.WithSide(p.side))
	return p
}

// PHP exposes an integer or null, while the Go paginator uses an optional pointer.
func (p fixturePaginator) FirstItem() any { return itemOffset(p.LengthAwareView.FirstItem()) }
func (p fixturePaginator) LastItem() any  { return itemOffset(p.LengthAwareView.LastItem()) }

func itemOffset(item *int) any {
	if item == nil {
		return nil
	}
	return *item
}

func (p fixturePaginator) OnEachSide(side int) fixturePaginator {
	p.side = side
	p.LengthAwareView = p.LengthAwareView.OnEachSide(side)
	return p
}

type fixtureEntries interface {
	Len() int
	At(int) (value.Value, value.Value)
}

func (p fixturePaginator) Appends(arg any, args ...string) (fixturePaginator, error) {
	p.query = slices.Clone(p.query)
	set := func(key, val string) {
		for i, existing := range p.query {
			if existing.Key == key {
				p.query[i].Value = val
				return
			}
		}
		p.query = append(p.query, pagination.Query{Key: key, Value: val})
	}
	switch x := arg.(type) {
	case string:
		if len(args) != 1 {
			return p, fmt.Errorf("paginator Appends expects a key and value")
		}
		set(x, args[0])
	case fixtureEntries:
		for i := range x.Len() {
			k, v := x.At(i)
			set(fmt.Sprint(k.Unwrap()), fmt.Sprint(v.Unwrap()))
		}
	default:
		return p, fmt.Errorf("invalid paginator query: %T", arg)
	}
	return p.rebuild(), nil
}

func (p fixturePaginator) Fragment(fragment string) fixturePaginator {
	p.fragment = fragment
	return p.rebuild()
}

func (p fixturePaginator) FragmentValue() string { return p.fragment }

func (p fixturePaginator) Links(args ...any) (goblade.HTML, error) {
	var opts []pagination.RenderOption
	if len(args) > 0 {
		name, ok := args[0].(string)
		if !ok {
			return goblade.HTML{}, fmt.Errorf("invalid paginator view: %T", args[0])
		}
		if !strings.Contains(name, "::") {
			name = "fixtureviews::" + name
		}
		opts = append(opts, pagination.Template(name))
	}
	if len(args) > 1 {
		fields, ok := args[1].(fixtureEntries)
		if !ok {
			return goblade.HTML{}, fmt.Errorf("invalid paginator view data: %T", args[1])
		}
		data := make(map[string]any, fields.Len())
		for i := range fields.Len() {
			k, v := fields.At(i)
			data[fmt.Sprint(k.Unwrap())] = v.Unwrap()
		}
		opts = append(opts, pagination.Data(data))
	}
	return p.LengthAwareView.Render(p.ctx, p.env, opts...)
}

func bindPaginators(ctx context.Context, data map[string]any, env *goblade.Environment) {
	for name, binding := range data {
		if p, ok := binding.(fixturePaginator); ok {
			p.ctx, p.env = ctx, env
			data[name] = p
		}
	}
}
