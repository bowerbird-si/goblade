package conformance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/collections"
	"github.com/bowerbird-si/laravel-go-format/carbon"
)

func readData(t *testing.T, c fixture, setup fixtureSetup) map[string]any {
	t.Helper()
	raw := readFile(t, c.dir+"/data.json")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	reader := fixtureDecoder{d, budget.New(budget.Limits{})}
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
	}
	return out
}

type destination struct{ Name string }

func (d destination) Title(suffix string) string { return d.Name + suffix }

type fixtureDecoder struct {
	*json.Decoder
	b *budget.Budget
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
		case "$errors", "$paginator":
			return nil, fmt.Errorf("Laravel adapter data %q needs a classified case", fields[0].Key)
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
