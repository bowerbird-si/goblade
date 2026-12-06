// Package bladetest records Blade responses for assertions without retaining
// the request, response, or original view model. Create a Recorder, install
// its Context on the request, then call Assert(t, recorder, response).
package bladetest

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"weak"

	blade "github.com/bowerbird-si/goblade/laravel"
	"go.laravel.com/web"
)

const (
	maxRecords   = 32
	maxOutput    = 256 << 10
	maxDataBytes = 32 << 10
	maxDataNodes = 1024
	maxDataDepth = 16
	maxLabel     = 1024
)

// Recorder records successful adapter renders, keyed by the exact response.
// For example, var recorder bladetest.Recorder is ready to use. It retains
// up to 32 captures and can be shared by concurrent requests.
type Recorder struct {
	mu      sync.Mutex
	entries map[weak.Pointer[web.Response]]RecordedView
	order   []weak.Pointer[web.Response]
}

// RecordedView is an owned snapshot for one exact *web.Response. Data contains
// JSON-like scalar, map and slice values, without methods or original pointers.
// An incomplete data snapshot is omitted and an oversized output is clipped.
type RecordedView struct {
	Name, Fragment, Output                                           string
	FragmentSelected                                                 bool
	Data                                                             map[string]any
	NameTruncated, FragmentTruncated, DataTruncated, OutputTruncated bool
}

// Context instruments one request or a scope of requests, for example
// r.WithContext(recorder.Context(r.Context())). The HTTP response is unchanged.
func (r *Recorder) Context(ctx context.Context) context.Context {
	return blade.WithObserver(ctx, r.record)
}

// View retrieves an independent snapshot only for response itself, for example
// recorder.View(response). A copied response or another response never matches.
func (r *Recorder) View(response *web.Response) (RecordedView, bool) {
	if response == nil {
		return RecordedView{}, false
	}
	r.mu.Lock()
	v, ok := r.entries[weak.Make(response)]
	r.mu.Unlock()
	if v.Data != nil {
		v.Data = cloneSnapshot(v.Data).(map[string]any)
	}
	return v, ok
}

func (r *Recorder) record(res *web.Response, name, fragment string, selected bool, data map[string]any, output string) {
	v := RecordedView{FragmentSelected: selected}
	v.Name, v.NameTruncated = clipped(name, maxLabel)
	v.Fragment, v.FragmentTruncated = clipped(fragment, maxLabel)
	v.Output, v.OutputTruncated = clipped(output, maxOutput)
	v.Data, v.DataTruncated = snapshot(data)
	key := weak.Make(res)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries == nil {
		r.entries = make(map[weak.Pointer[web.Response]]RecordedView)
	}
	if _, exists := r.entries[key]; !exists {
		if len(r.order) == maxRecords {
			delete(r.entries, r.order[0])
			copy(r.order, r.order[1:])
			r.order = r.order[:len(r.order)-1]
		}
		r.order = append(r.order, key)
	}
	r.entries[key] = v
}

func clipped(s string, limit int) (string, bool) {
	return strings.Clone(s[:min(len(s), limit)]), len(s) > limit
}

// Snapshot is deliberately not a JSON marshal. Arbitrary methods, cyclic
// data, and very large strings must never run or allocate before checking
// the recorder's own bounds.
func snapshot(m map[string]any) (map[string]any, bool) {
	b := captureBudget{bytes: maxDataBytes, nodes: maxDataNodes}
	v, ok := b.copy(reflect.ValueOf(m), 0)
	if !ok {
		return nil, true
	}
	out, _ := v.(map[string]any)
	return out, false
}

type captureBudget struct{ bytes, nodes int }

func (b *captureBudget) string(s string) (string, bool) {
	if len(s) > b.bytes {
		return "", false
	}
	b.bytes -= len(s)
	return strings.Clone(s), true
}

func (b *captureBudget) copy(v reflect.Value, depth int) (any, bool) {
	if b.nodes <= 0 || depth > maxDataDepth {
		return nil, false
	}
	b.nodes--
	switch v.Kind() {
	case reflect.Invalid:
		return nil, true
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return nil, true
		}
		return b.copy(v.Elem(), depth+1)
	case reflect.String:
		return b.string(v.String())
	case reflect.Bool:
		return v.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Int() >= 0 {
			return uint64(v.Int()), true
		}
		return v.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint(), true
	case reflect.Float32, reflect.Float64:
		return v.Float(), true
	case reflect.Array, reflect.Slice:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return nil, true
		}
		if v.Len() > b.nodes {
			return nil, false
		}
		out := make([]any, v.Len())
		for i := range out {
			item, ok := b.copy(v.Index(i), depth+1)
			if !ok {
				return nil, false
			}
			out[i] = item
		}
		return out, true
	case reflect.Map:
		if v.IsNil() {
			return nil, true
		}
		if v.Len() > b.nodes || v.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		out := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			key, ok := b.string(iter.Key().String())
			if !ok {
				return nil, false
			}
			item, ok := b.copy(iter.Value(), depth+1)
			if !ok {
				return nil, false
			}
			out[key] = item
		}
		return out, true
	case reflect.Struct:
		if v.NumField() > b.nodes {
			return nil, false
		}
		out := make(map[string]any)
		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			if !field.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = field.Name
			}
			key, ok := b.string(name)
			if !ok {
				return nil, false
			}
			item, ok := b.copy(v.Field(i), depth+1)
			if !ok {
				return nil, false
			}
			out[key] = item
		}
		return out, true
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		// Leave no callable or runtime object in the owned snapshot.
		return nil, true
	default:
		return nil, false
	}
}

// The input is an immutable tree already bounded at capture time. Copy only
// containers. Strings are immutable and no longer reference caller storage.
func cloneSnapshot(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = cloneSnapshot(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cloneSnapshot(item)
		}
		return out
	default:
		return v
	}
}
