package goblade

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type restrictedNumKind uint8

const (
	rNumInvalid restrictedNumKind = iota
	rNumInt
	rNumFloat
)

type restrictedNum struct {
	kind restrictedNumKind
	i    int64
	f    float64
}

// parseStrictJSONNumber validates strict RFC 8259 JSON number grammar and classifies
// integers as exact int64 (never falling back to float64 on overflow) and decimals/exponents
// as finite float64.
func parseStrictJSONNumber(s string) (restrictedNum, *restrictedFail) {
	if len(s) == 0 {
		return restrictedNum{}, failNoSite(ErrRender, "restricted.number-invalid")
	}
	i := 0
	if s[i] == '-' {
		i++
		if i >= len(s) {
			return restrictedNum{}, failNoSite(ErrRender, "restricted.number-invalid")
		}
	}
	if s[i] == '0' {
		i++
		if i < len(s) && s[i] >= '0' && s[i] <= '9' {
			return restrictedNum{}, failNoSite(ErrRender, "restricted.number-invalid")
		}
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return restrictedNum{}, failNoSite(ErrRender, "restricted.number-invalid")
	}

	isFloat := false
	if i < len(s) && s[i] == '.' {
		isFloat = true
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return restrictedNum{}, failNoSite(ErrRender, "restricted.number-invalid")
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		isFloat = true
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return restrictedNum{}, failNoSite(ErrRender, "restricted.number-invalid")
		}
	}
	if i != len(s) {
		return restrictedNum{}, failNoSite(ErrRender, "restricted.number-invalid")
	}

	if !isFloat {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return restrictedNum{}, failNoSite(ErrRender, "restricted.number-out-of-range")
		}
		return restrictedNum{kind: rNumInt, i: v}, nil
	}

	f, err := strconv.ParseFloat(s, 64)
	if err != nil && (!errors.Is(err, strconv.ErrRange) || math.IsInf(f, 0) || math.IsNaN(f)) {
		return restrictedNum{}, failNoSite(ErrRender, "restricted.number-out-of-range")
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return restrictedNum{}, failNoSite(ErrRender, "restricted.number-non-finite")
	}
	return restrictedNum{kind: rNumFloat, f: f}, nil
}

type ancestorKey struct {
	ptr     uintptr
	length  int
	isSlice bool
}

type preflightState struct {
	work        *restrictedMeter
	alloc       *restrictedMeter
	c           restrictedCeilings
	values      int
	scalarBytes int
	ancestors   []ancestorKey
}

func (p *preflightState) addValue() *restrictedFail {
	p.values++
	if p.values > p.c.maxJSONValues {
		return failNoSite(ErrLimit, "restricted.limit-json-values")
	}
	if !p.work.charge(1) {
		return failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	return nil
}

func (p *preflightState) addStringBytes(s string) *restrictedFail {
	if len(s) > p.c.maxJSONStringBytes {
		return failNoSite(ErrLimit, "restricted.limit-json-string-bytes")
	}
	if p.scalarBytes > p.c.maxJSONScalarBytes-len(s) {
		return failNoSite(ErrLimit, "restricted.limit-json-scalar-bytes")
	}
	p.scalarBytes += len(s)
	if !p.work.chargeInt(len(s) + 1) {
		return failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	return nil
}

func (p *preflightState) hasAncestor(key ancestorKey) bool {
	if key.ptr == 0 {
		return false
	}
	for _, a := range p.ancestors {
		if a == key {
			return true
		}
	}
	return false
}

func preflightMap(data map[string]any, pWork, pAlloc *restrictedMeter, c restrictedCeilings) *restrictedFail {
	var ancBuf [32]ancestorKey
	st := preflightState{
		work:      pWork,
		alloc:     pAlloc,
		c:         c,
		ancestors: ancBuf[:0],
	}
	if c.maxJSONDepth < 1 {
		return failNoSite(ErrLimit, "restricted.limit-json-depth")
	}
	if fail := st.addValue(); fail != nil {
		return fail
	}
	if data == nil {
		return nil
	}
	return st.walkMap(data, 1)
}

func (p *preflightState) walkMap(m map[string]any, depth int) *restrictedFail {
	if len(m) > p.c.maxJSONWidth {
		return failNoSite(ErrLimit, "restricted.limit-json-width")
	}
	if !p.alloc.charge(64) {
		return failNoSite(ErrLimit, "restricted.limit-prep-alloc")
	}
	key := ancestorKey{ptr: reflect.ValueOf(m).Pointer()}
	if p.hasAncestor(key) {
		return failNoSite(ErrRender, "restricted.data-cycle")
	}
	p.ancestors = append(p.ancestors, key)
	defer func() { p.ancestors = p.ancestors[:len(p.ancestors)-1] }()

	for k, v := range m {
		if fail := p.addStringBytes(k); fail != nil {
			return fail
		}
		if fail := p.walkValue(v, depth); fail != nil {
			return fail
		}
	}
	return nil
}

func (p *preflightState) walkSlice(s []any, depth int) *restrictedFail {
	if len(s) > p.c.maxJSONWidth {
		return failNoSite(ErrLimit, "restricted.limit-json-width")
	}
	if !p.alloc.charge(64) {
		return failNoSite(ErrLimit, "restricted.limit-prep-alloc")
	}
	if len(s) == 0 {
		return nil
	}
	key := ancestorKey{ptr: reflect.ValueOf(s).Pointer(), length: len(s), isSlice: true}
	if p.hasAncestor(key) {
		return failNoSite(ErrRender, "restricted.data-cycle")
	}
	p.ancestors = append(p.ancestors, key)
	defer func() { p.ancestors = p.ancestors[:len(p.ancestors)-1] }()

	for _, elem := range s {
		if fail := p.walkValue(elem, depth); fail != nil {
			return fail
		}
	}
	return nil
}

func (p *preflightState) walkValue(v any, parentDepth int) *restrictedFail {
	if fail := p.addValue(); fail != nil {
		return fail
	}
	switch x := v.(type) {
	case nil, bool, int, int8, int16, int32, int64:
		return nil
	case uint:
		if uint64(x) > math.MaxInt64 {
			return failNoSite(ErrRender, "restricted.number-out-of-range")
		}
		return nil
	case uint8, uint16, uint32:
		return nil
	case uint64:
		if x > math.MaxInt64 {
			return failNoSite(ErrRender, "restricted.number-out-of-range")
		}
		return nil
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return failNoSite(ErrRender, "restricted.number-non-finite")
		}
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return failNoSite(ErrRender, "restricted.number-non-finite")
		}
		return nil
	case json.Number:
		if len(x) > p.c.maxJSONNumberBytes {
			return failNoSite(ErrLimit, "restricted.limit-number-bytes")
		}
		if !p.work.chargeInt(len(x) + 1) {
			return failNoSite(ErrLimit, "restricted.limit-prep-work")
		}
		_, fail := parseStrictJSONNumber(string(x))
		return fail
	case string:
		return p.addStringBytes(x)
	case []any:
		nextDepth := parentDepth + 1
		if nextDepth > p.c.maxJSONDepth {
			return failNoSite(ErrLimit, "restricted.limit-json-depth")
		}
		return p.walkSlice(x, nextDepth)
	case map[string]any:
		nextDepth := parentDepth + 1
		if nextDepth > p.c.maxJSONDepth {
			return failNoSite(ErrLimit, "restricted.limit-json-depth")
		}
		return p.walkMap(x, nextDepth)
	default:
		return failNoSite(ErrRender, "restricted.data-type")
	}
}

// decodeStrictJSONObject parses a raw JSON object under restricted preparation limits
// without losing int64 precision or allocating unbounded trees.
func decodeStrictJSONObject(raw []byte, pWork, pAlloc *restrictedMeter, c restrictedCeilings) (map[string]any, *restrictedFail) {
	if len(raw) > c.maxRawJSONBytes {
		return nil, failNoSite(ErrLimit, "restricted.limit-json-bytes")
	}
	if !pWork.chargeInt(len(raw) + 1) {
		return nil, failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	if !utf8.Valid(raw) {
		return nil, failNoSite(ErrRender, "restricted.json-invalid-utf8")
	}
	if c.maxJSONDepth < 1 {
		return nil, failNoSite(ErrLimit, "restricted.limit-json-depth")
	}
	d := strictJSONDecoder{
		raw:   raw,
		work:  pWork,
		alloc: pAlloc,
		c:     c,
	}
	d.skipWS()
	if d.pos >= len(d.raw) || d.raw[d.pos] != '{' {
		return nil, failNoSite(ErrRender, "restricted.data-root")
	}
	obj, fail := d.parseObject(1)
	if fail != nil {
		return nil, fail
	}
	d.skipWS()
	if d.pos != len(d.raw) {
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	}
	return obj, nil
}

type strictJSONDecoder struct {
	raw         []byte
	pos         int
	work        *restrictedMeter
	alloc       *restrictedMeter
	c           restrictedCeilings
	values      int
	scalarBytes int
}

func (d *strictJSONDecoder) addValue() *restrictedFail {
	d.values++
	if d.values > d.c.maxJSONValues {
		return failNoSite(ErrLimit, "restricted.limit-json-values")
	}
	if !d.work.charge(1) {
		return failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	return nil
}

func (d *strictJSONDecoder) skipWS() {
	for d.pos < len(d.raw) {
		switch d.raw[d.pos] {
		case ' ', '\t', '\n', '\r':
			d.pos++
		default:
			return
		}
	}
}

func (d *strictJSONDecoder) parseObject(depth int) (map[string]any, *restrictedFail) {
	if depth > d.c.maxJSONDepth {
		return nil, failNoSite(ErrLimit, "restricted.limit-json-depth")
	}
	if fail := d.addValue(); fail != nil {
		return nil, fail
	}
	if !d.alloc.charge(64) {
		return nil, failNoSite(ErrLimit, "restricted.limit-prep-alloc")
	}
	d.pos++ // '{'
	d.skipWS()
	out := make(map[string]any)
	if d.pos < len(d.raw) && d.raw[d.pos] == '}' {
		d.pos++
		return out, nil
	}
	entries := 0
	for {
		entries++
		if entries > d.c.maxJSONWidth {
			return nil, failNoSite(ErrLimit, "restricted.limit-json-width")
		}
		if d.pos >= len(d.raw) || d.raw[d.pos] != '"' {
			return nil, failNoSite(ErrRender, "restricted.json-syntax")
		}
		key, fail := d.parseString()
		if fail != nil {
			return nil, fail
		}
		d.skipWS()
		if d.pos >= len(d.raw) || d.raw[d.pos] != ':' {
			return nil, failNoSite(ErrRender, "restricted.json-syntax")
		}
		d.pos++
		d.skipWS()
		val, fail := d.parseValue(depth)
		if fail != nil {
			return nil, fail
		}
		if !d.alloc.charge(64) {
			return nil, failNoSite(ErrLimit, "restricted.limit-prep-alloc")
		}
		out[key] = val
		d.skipWS()
		if d.pos >= len(d.raw) {
			return nil, failNoSite(ErrRender, "restricted.json-syntax")
		}
		if d.raw[d.pos] == ',' {
			d.pos++
			d.skipWS()
			continue
		}
		if d.raw[d.pos] == '}' {
			d.pos++
			return out, nil
		}
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	}
}

func (d *strictJSONDecoder) parseArray(depth int) ([]any, *restrictedFail) {
	if depth > d.c.maxJSONDepth {
		return nil, failNoSite(ErrLimit, "restricted.limit-json-depth")
	}
	if fail := d.addValue(); fail != nil {
		return nil, fail
	}
	if !d.alloc.charge(64) {
		return nil, failNoSite(ErrLimit, "restricted.limit-prep-alloc")
	}
	d.pos++ // '['
	d.skipWS()
	out := make([]any, 0)
	if d.pos < len(d.raw) && d.raw[d.pos] == ']' {
		d.pos++
		return out, nil
	}
	for {
		if len(out)+1 > d.c.maxJSONWidth {
			return nil, failNoSite(ErrLimit, "restricted.limit-json-width")
		}
		val, fail := d.parseValue(depth)
		if fail != nil {
			return nil, fail
		}
		if !d.alloc.charge(16) {
			return nil, failNoSite(ErrLimit, "restricted.limit-prep-alloc")
		}
		out = append(out, val)
		d.skipWS()
		if d.pos >= len(d.raw) {
			return nil, failNoSite(ErrRender, "restricted.json-syntax")
		}
		if d.raw[d.pos] == ',' {
			d.pos++
			d.skipWS()
			continue
		}
		if d.raw[d.pos] == ']' {
			d.pos++
			return out, nil
		}
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	}
}

func (d *strictJSONDecoder) parseValue(parentDepth int) (any, *restrictedFail) {
	if d.pos >= len(d.raw) {
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	}
	switch d.raw[d.pos] {
	case '{':
		return d.parseObject(parentDepth + 1)
	case '[':
		return d.parseArray(parentDepth + 1)
	case '"':
		if fail := d.addValue(); fail != nil {
			return nil, fail
		}
		return d.parseString()
	case 't':
		if fail := d.addValue(); fail != nil {
			return nil, fail
		}
		if d.pos+4 <= len(d.raw) && string(d.raw[d.pos:d.pos+4]) == "true" {
			d.pos += 4
			return true, nil
		}
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	case 'f':
		if fail := d.addValue(); fail != nil {
			return nil, fail
		}
		if d.pos+5 <= len(d.raw) && string(d.raw[d.pos:d.pos+5]) == "false" {
			d.pos += 5
			return false, nil
		}
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	case 'n':
		if fail := d.addValue(); fail != nil {
			return nil, fail
		}
		if d.pos+4 <= len(d.raw) && string(d.raw[d.pos:d.pos+4]) == "null" {
			d.pos += 4
			return nil, nil
		}
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if fail := d.addValue(); fail != nil {
			return nil, fail
		}
		return d.parseNumber()
	default:
		return nil, failNoSite(ErrRender, "restricted.json-syntax")
	}
}

func (d *strictJSONDecoder) parseNumber() (any, *restrictedFail) {
	start := d.pos
	for d.pos < len(d.raw) {
		b := d.raw[d.pos]
		if (b >= '0' && b <= '9') || b == '-' || b == '+' || b == '.' || b == 'e' || b == 'E' {
			if d.pos-start >= d.c.maxJSONNumberBytes {
				return nil, failNoSite(ErrLimit, "restricted.limit-number-bytes")
			}
			d.pos++
			continue
		}
		break
	}
	tok := string(d.raw[start:d.pos])
	if !d.work.chargeInt(len(tok) + 1) {
		return nil, failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	n, fail := parseStrictJSONNumber(tok)
	if fail != nil {
		return nil, fail
	}
	if n.kind == rNumInt {
		return n.i, nil
	}
	return n.f, nil
}

func (d *strictJSONDecoder) parseString() (string, *restrictedFail) {
	d.pos++ // opening '"'
	start := d.pos
	hasEscape := false
	for d.pos < len(d.raw) {
		b := d.raw[d.pos]
		if b == '"' {
			rawSlice := d.raw[start:d.pos]
			d.pos++
			if !hasEscape {
				if len(rawSlice) > d.c.maxJSONStringBytes {
					return "", failNoSite(ErrLimit, "restricted.limit-json-string-bytes")
				}
				if d.scalarBytes > d.c.maxJSONScalarBytes-len(rawSlice) {
					return "", failNoSite(ErrLimit, "restricted.limit-json-scalar-bytes")
				}
				d.scalarBytes += len(rawSlice)
				if !d.work.chargeInt(len(rawSlice) + 1) {
					return "", failNoSite(ErrLimit, "restricted.limit-prep-work")
				}
				if !d.alloc.chargeInt(len(rawSlice) + 16) {
					return "", failNoSite(ErrLimit, "restricted.limit-prep-alloc")
				}
				return string(rawSlice), nil
			}
			return d.unescapeJSONString(rawSlice)
		}
		if b == '\\' {
			hasEscape = true
			d.pos += 2
			if d.pos > len(d.raw) {
				return "", failNoSite(ErrRender, "restricted.json-syntax")
			}
			continue
		}
		if b < 0x20 {
			return "", failNoSite(ErrRender, "restricted.json-syntax")
		}
		d.pos++
	}
	return "", failNoSite(ErrRender, "restricted.json-syntax")
}

func (d *strictJSONDecoder) unescapeJSONString(raw []byte) (string, *restrictedFail) {
	if !d.work.chargeInt(len(raw) + 1) {
		return "", failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	var out strings.Builder
	bufCap := 0
	ensureCap := func(add int) *restrictedFail {
		need := out.Len() + add
		if need <= bufCap {
			return nil
		}
		nextCap := max(bufCap*2, need)
		if nextCap < 32 {
			nextCap = 32
		}
		if nextCap > d.c.maxJSONStringBytes {
			nextCap = d.c.maxJSONStringBytes
		}
		if !d.alloc.chargeInt(nextCap) {
			return failNoSite(ErrLimit, "restricted.limit-prep-alloc")
		}
		out.Grow(nextCap - out.Len())
		bufCap = out.Cap()
		return nil
	}
	writeByte := func(b byte) *restrictedFail {
		if out.Len()+1 > d.c.maxJSONStringBytes {
			return failNoSite(ErrLimit, "restricted.limit-json-string-bytes")
		}
		if d.scalarBytes+out.Len()+1 > d.c.maxJSONScalarBytes {
			return failNoSite(ErrLimit, "restricted.limit-json-scalar-bytes")
		}
		if fail := ensureCap(1); fail != nil {
			return fail
		}
		out.WriteByte(b)
		return nil
	}
	writeRune := func(r rune) *restrictedFail {
		n := utf8.RuneLen(r)
		if n < 0 {
			return failNoSite(ErrRender, "restricted.json-syntax")
		}
		if out.Len()+n > d.c.maxJSONStringBytes {
			return failNoSite(ErrLimit, "restricted.limit-json-string-bytes")
		}
		if d.scalarBytes+out.Len()+n > d.c.maxJSONScalarBytes {
			return failNoSite(ErrLimit, "restricted.limit-json-scalar-bytes")
		}
		if fail := ensureCap(n); fail != nil {
			return fail
		}
		out.WriteRune(r)
		return nil
	}

	for i := 0; i < len(raw); {
		b := raw[i]
		if b != '\\' {
			if b < 0x20 {
				return "", failNoSite(ErrRender, "restricted.json-syntax")
			}
			if fail := writeByte(b); fail != nil {
				return "", fail
			}
			i++
			continue
		}
		i++
		if i >= len(raw) {
			return "", failNoSite(ErrRender, "restricted.json-syntax")
		}
		switch raw[i] {
		case '"', '\\', '/':
			if fail := writeByte(raw[i]); fail != nil {
				return "", fail
			}
			i++
		case 'b':
			if fail := writeByte('\b'); fail != nil {
				return "", fail
			}
			i++
		case 'f':
			if fail := writeByte('\f'); fail != nil {
				return "", fail
			}
			i++
		case 'n':
			if fail := writeByte('\n'); fail != nil {
				return "", fail
			}
			i++
		case 'r':
			if fail := writeByte('\r'); fail != nil {
				return "", fail
			}
			i++
		case 't':
			if fail := writeByte('\t'); fail != nil {
				return "", fail
			}
			i++
		case 'u':
			if i+5 > len(raw) {
				return "", failNoSite(ErrRender, "restricted.json-syntax")
			}
			r1, ok := parseHex4(raw[i+1 : i+5])
			if !ok {
				return "", failNoSite(ErrRender, "restricted.json-syntax")
			}
			i += 5
			if utf16.IsSurrogate(r1) {
				if r1 >= 0xdc00 {
					return "", failNoSite(ErrRender, "restricted.json-syntax")
				}
				if i+6 > len(raw) || raw[i] != '\\' || raw[i+1] != 'u' {
					return "", failNoSite(ErrRender, "restricted.json-syntax")
				}
				r2, ok := parseHex4(raw[i+2 : i+6])
				if !ok || r2 < 0xdc00 || r2 > 0xdfff {
					return "", failNoSite(ErrRender, "restricted.json-syntax")
				}
				i += 6
				r1 = utf16.DecodeRune(r1, r2)
			}
			if fail := writeRune(r1); fail != nil {
				return "", fail
			}
		default:
			return "", failNoSite(ErrRender, "restricted.json-syntax")
		}
	}
	res := out.String()
	d.scalarBytes += len(res)
	return res, nil
}

func parseHex4(b []byte) (rune, bool) {
	if len(b) != 4 {
		return 0, false
	}
	var v rune
	for _, c := range b {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			v |= rune(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			v |= rune(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return v, true
}
