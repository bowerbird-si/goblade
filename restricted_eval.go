package goblade

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/encode"
)

type rValKind uint8

const (
	rValNil rValKind = iota
	rValBool
	rValInt
	rValFloat
	rValString
	rValArray
	rValObject
)

type rVal struct {
	kind    rValKind
	missing bool
	b       bool
	i       int64
	f       float64
	s       string
	arr     []any
	obj     map[string]any
}

type rBinding struct {
	name string
	val  rVal
}

type restrictedEval struct {
	c          restrictedCeilings
	data       map[string]any
	work       restrictedMeter
	alloc      restrictedMeter
	output     restrictedMeter
	iterations int
	expansion  int
	depth      int
	scopes     [32]rBinding
	scopeLen   int
	buf        strings.Builder
	bufCap     int
}

func evalRestricted(art *restrictedCompiled, data map[string]any, c restrictedCeilings) (string, *restrictedFail) {
	ev := restrictedEval{
		c:      c,
		data:   data,
		work:   newRestrictedMeter(c.evalWork),
		alloc:  newRestrictedMeter(c.evalAlloc),
		output: newRestrictedMeter(int64(c.evalOutputBytes)),
	}
	if fail := ev.execNodes(art.nodes); fail != nil {
		return "", fail
	}
	return ev.buf.String(), nil
}

func (ev *restrictedEval) chargeWork(n int, off int) *restrictedFail {
	if !ev.work.chargeInt(n) {
		return failAt(ErrLimit, "restricted.limit-eval-work", off)
	}
	return nil
}

func (ev *restrictedEval) chargeOutput(n int, off int) *restrictedFail {
	if n == 0 {
		return nil
	}
	if !ev.output.chargeInt(n) {
		return failAt(ErrLimit, "restricted.limit-output-bytes", off)
	}
	if !ev.work.chargeInt(n) {
		return failAt(ErrLimit, "restricted.limit-eval-work", off)
	}
	need := ev.buf.Len() + n
	if need > ev.bufCap {
		nextCap := max(ev.bufCap*2, need)
		if nextCap < 64 {
			nextCap = 64
		}
		if nextCap > ev.c.evalOutputBytes {
			nextCap = ev.c.evalOutputBytes
		}
		if !ev.alloc.chargeInt(nextCap) {
			return failAt(ErrLimit, "restricted.limit-eval-alloc", off)
		}
		ev.buf.Grow(nextCap - ev.buf.Len())
		ev.bufCap = ev.buf.Cap()
	}
	return nil
}

func (ev *restrictedEval) writeRawLiteral(s string, off int) *restrictedFail {
	if len(s) == 0 {
		return nil
	}
	if fail := ev.chargeOutput(len(s), off); fail != nil {
		return fail
	}
	ev.buf.WriteString(s)
	return nil
}

type restrictedEscapeWriter struct {
	ev   *restrictedEval
	off  int
	fail *restrictedFail
}

func (w *restrictedEscapeWriter) Write(p []byte) (int, error) {
	if w.fail != nil {
		return 0, ErrLimit
	}
	if fail := w.ev.chargeOutput(len(p), w.off); fail != nil {
		w.fail = fail
		return 0, fail.kind
	}
	w.ev.buf.Write(p)
	return len(p), nil
}

func (w *restrictedEscapeWriter) WriteString(s string) (int, error) {
	if w.fail != nil {
		return 0, ErrLimit
	}
	if fail := w.ev.chargeOutput(len(s), w.off); fail != nil {
		w.fail = fail
		return 0, fail.kind
	}
	w.ev.buf.WriteString(s)
	return len(s), nil
}

func (ev *restrictedEval) writeEscapedString(s string, off int) *restrictedFail {
	if len(s) == 0 {
		return nil
	}
	if fail := ev.chargeWork(len(s), off); fail != nil {
		return fail
	}
	w := restrictedEscapeWriter{ev: ev, off: off}
	_, _ = encode.EscapeTo(&w, s, true) // Always double-encode in restricted mode.
	return w.fail
}

func (ev *restrictedEval) enter(off int) *restrictedFail {
	ev.depth++
	if ev.depth > ev.c.evalDepth {
		return failAt(ErrLimit, "restricted.limit-eval-depth", off)
	}
	return nil
}

func (ev *restrictedEval) leave() {
	ev.depth--
}

func (ev *restrictedEval) execNodes(nodes []rNode) *restrictedFail {
	for i := range nodes {
		n := &nodes[i]
		if fail := ev.chargeWork(1, n.offset); fail != nil {
			return fail
		}
		switch n.kind {
		case rNodeText:
			if fail := ev.writeRawLiteral(n.text, n.offset); fail != nil {
				return fail
			}

		case rNodeEcho:
			v, fail := ev.evalExpr(n.expr, false)
			if fail != nil {
				return fail
			}
			if fail := ev.writeEchoValue(v, n.offset); fail != nil {
				return fail
			}

		case rNodeFlag:
			v, fail := ev.evalExpr(n.expr, false)
			if fail != nil {
				return fail
			}
			if v.kind != rValBool {
				return failAt(ErrRender, "restricted.expected-bool", n.expr.offset)
			}
			if n.text == "bool" {
				if v.b {
					if fail := ev.writeRawLiteral("true", n.offset); fail != nil {
						return fail
					}
				} else {
					if fail := ev.writeRawLiteral("false", n.offset); fail != nil {
						return fail
					}
				}
			} else if v.b {
				if fail := ev.writeRawLiteral(n.text, n.offset); fail != nil {
					return fail
				}
			}

		case rNodeCond:
			if fail := ev.enter(n.offset); fail != nil {
				return fail
			}
			var runBody []rNode
			for bi := range n.branches {
				br := &n.branches[bi]
				if br.test == nil {
					runBody = br.body
					break
				}
				v, fail := ev.evalExpr(br.test, false)
				if fail != nil {
					ev.leave()
					return fail
				}
				if v.kind != rValBool {
					ev.leave()
					return failAt(ErrRender, "restricted.expected-bool", br.test.offset)
				}
				matched := v.b
				if br.unless {
					matched = !matched
				}
				if matched {
					runBody = br.body
					break
				}
			}
			var fail *restrictedFail
			if len(runBody) > 0 {
				fail = ev.execNodes(runBody)
			}
			ev.leave()
			if fail != nil {
				return fail
			}

		case rNodeLoop:
			iter, fail := ev.evalExpr(n.expr, false)
			if fail != nil {
				return fail
			}
			if iter.kind != rValArray {
				return failAt(ErrRender, "restricted.loop-iterable", n.expr.offset)
			}
			if len(iter.arr) == 0 {
				if n.isElse && len(n.empty) > 0 {
					if fail := ev.enter(n.offset); fail != nil {
						return fail
					}
					fail = ev.execNodes(n.empty)
					ev.leave()
					if fail != nil {
						return fail
					}
				}
				continue
			}
			if fail := ev.enter(n.offset); fail != nil {
				return fail
			}
			if ev.scopeLen >= len(ev.scopes) || ev.scopeLen >= ev.c.evalDepth {
				ev.leave()
				return failAt(ErrLimit, "restricted.limit-eval-depth", n.offset)
			}
			slotIdx := ev.scopeLen
			ev.scopeLen++
			ev.scopes[slotIdx].name = n.binding
			for _, rawElem := range iter.arr {
				ev.iterations++
				if ev.iterations > ev.c.evalIterations {
					ev.scopeLen--
					ev.leave()
					return failAt(ErrLimit, "restricted.limit-iterations", n.offset)
				}
				ev.expansion++
				if ev.expansion > ev.c.evalExpansion {
					ev.scopeLen--
					ev.leave()
					return failAt(ErrLimit, "restricted.limit-expansion", n.offset)
				}
				if fail := ev.chargeWork(1, n.offset); fail != nil {
					ev.scopeLen--
					ev.leave()
					return fail
				}
				elemVal, fail := ev.classifyValue(rawElem, n.offset)
				if fail != nil {
					ev.scopeLen--
					ev.leave()
					return fail
				}
				ev.scopes[slotIdx].val = elemVal
				if fail := ev.execNodes(n.body); fail != nil {
					ev.scopeLen--
					ev.leave()
					return fail
				}
			}
			ev.scopes[slotIdx] = rBinding{}
			ev.scopeLen--
			ev.leave()

		default:
			return failAt(ErrPolicy, "restricted.node", n.offset)
		}
	}
	return nil
}

func (ev *restrictedEval) writeEchoValue(v rVal, off int) *restrictedFail {
	switch v.kind {
	case rValNil:
		return nil
	case rValBool:
		if v.b {
			return ev.writeRawLiteral("true", off)
		}
		return ev.writeRawLiteral("false", off)
	case rValInt:
		var numBuf [32]byte
		out := strconv.AppendInt(numBuf[:0], v.i, 10)
		return ev.writeRawLiteral(string(out), off)
	case rValFloat:
		var numBuf [64]byte
		out := strconv.AppendFloat(numBuf[:0], v.f, 'g', -1, 64)
		return ev.writeRawLiteral(string(out), off)
	case rValString:
		return ev.writeEscapedString(v.s, off)
	default:
		return failAt(ErrRender, "restricted.echo-non-scalar", off)
	}
}

func (ev *restrictedEval) classifyValue(raw any, off int) (rVal, *restrictedFail) {
	switch x := raw.(type) {
	case nil:
		return rVal{kind: rValNil}, nil
	case bool:
		return rVal{kind: rValBool, b: x}, nil
	case int:
		return rVal{kind: rValInt, i: int64(x)}, nil
	case int8:
		return rVal{kind: rValInt, i: int64(x)}, nil
	case int16:
		return rVal{kind: rValInt, i: int64(x)}, nil
	case int32:
		return rVal{kind: rValInt, i: int64(x)}, nil
	case int64:
		return rVal{kind: rValInt, i: x}, nil
	case uint:
		if uint64(x) > math.MaxInt64 {
			return rVal{}, failAt(ErrRender, "restricted.number-out-of-range", off)
		}
		return rVal{kind: rValInt, i: int64(x)}, nil
	case uint8:
		return rVal{kind: rValInt, i: int64(x)}, nil
	case uint16:
		return rVal{kind: rValInt, i: int64(x)}, nil
	case uint32:
		return rVal{kind: rValInt, i: int64(x)}, nil
	case uint64:
		if x > math.MaxInt64 {
			return rVal{}, failAt(ErrRender, "restricted.number-out-of-range", off)
		}
		return rVal{kind: rValInt, i: int64(x)}, nil
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return rVal{}, failAt(ErrRender, "restricted.number-non-finite", off)
		}
		return rVal{kind: rValFloat, f: f}, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return rVal{}, failAt(ErrRender, "restricted.number-non-finite", off)
		}
		return rVal{kind: rValFloat, f: x}, nil
	case json.Number:
		if len(x) > ev.c.maxJSONNumberBytes {
			return rVal{}, failAt(ErrLimit, "restricted.limit-number-bytes", off)
		}
		if fail := ev.chargeWork(len(x)+1, off); fail != nil {
			return rVal{}, fail
		}
		n, fail := parseStrictJSONNumber(string(x))
		if fail != nil {
			return rVal{}, failAt(fail.kind, fail.reason, off)
		}
		if n.kind == rNumInt {
			return rVal{kind: rValInt, i: n.i}, nil
		}
		return rVal{kind: rValFloat, f: n.f}, nil
	case string:
		return rVal{kind: rValString, s: x}, nil
	case []any:
		return rVal{kind: rValArray, arr: x}, nil
	case map[string]any:
		return rVal{kind: rValObject, obj: x}, nil
	default:
		return rVal{}, failAt(ErrRender, "restricted.data-type", off)
	}
}

func (ev *restrictedEval) evalExpr(x *rExpr, probe bool) (rVal, *restrictedFail) {
	if fail := ev.enter(x.offset); fail != nil {
		return rVal{}, fail
	}
	defer ev.leave()

	if fail := ev.chargeWork(1, x.offset); fail != nil {
		return rVal{}, fail
	}

	switch x.kind {
	case rExprNil:
		return rVal{kind: rValNil}, nil
	case rExprBool:
		return rVal{kind: rValBool, b: x.boolVal}, nil
	case rExprInt:
		return rVal{kind: rValInt, i: x.intVal}, nil
	case rExprFloat:
		return rVal{kind: rValFloat, f: x.floatVal}, nil
	case rExprString:
		return rVal{kind: rValString, s: x.strVal}, nil

	case rExprIdent:
		if fail := ev.chargeWork(len(x.strVal)+1, x.offset); fail != nil {
			return rVal{}, fail
		}
		for i := ev.scopeLen - 1; i >= 0; i-- {
			step := 1
			if len(ev.scopes[i].name) == len(x.strVal) {
				step = len(x.strVal) + 1
			}
			if fail := ev.chargeWork(step, x.offset); fail != nil {
				return rVal{}, fail
			}
			if ev.scopes[i].name == x.strVal {
				return ev.scopes[i].val, nil
			}
		}
		if ev.data != nil {
			if raw, ok := ev.data[x.strVal]; ok {
				return ev.classifyValue(raw, x.offset)
			}
		}
		if probe {
			return rVal{kind: rValNil, missing: true}, nil
		}
		return rVal{}, failAt(ErrRender, "restricted.missing-key", x.offset)

	case rExprSelect:
		safe := probe || x.optional
		recv, fail := ev.evalExpr(x.x, safe)
		if fail != nil {
			return rVal{}, fail
		}
		if recv.missing || recv.kind == rValNil {
			if safe {
				return rVal{kind: rValNil, missing: true}, nil
			}
			return rVal{}, failAt(ErrRender, "restricted.select-receiver", x.offset)
		}
		if recv.kind != rValObject {
			return rVal{}, failAt(ErrRender, "restricted.select-receiver", x.offset)
		}
		if fail := ev.chargeWork(len(x.strVal)+1, x.offset); fail != nil {
			return rVal{}, fail
		}
		raw, ok := recv.obj[x.strVal]
		if !ok {
			if safe {
				return rVal{kind: rValNil, missing: true}, nil
			}
			return rVal{}, failAt(ErrRender, "restricted.missing-key", x.offset)
		}
		return ev.classifyValue(raw, x.offset)

	case rExprIndex:
		safe := probe || x.optional
		recv, fail := ev.evalExpr(x.x, safe)
		if fail != nil {
			return rVal{}, fail
		}
		if recv.missing || recv.kind == rValNil {
			if safe {
				return rVal{kind: rValNil, missing: true}, nil
			}
			return rVal{}, failAt(ErrRender, "restricted.index-receiver", x.offset)
		}
		key, fail := ev.evalExpr(x.y, false)
		if fail != nil {
			return rVal{}, fail
		}
		switch recv.kind {
		case rValArray:
			if key.kind != rValInt || key.i < 0 {
				return rVal{}, failAt(ErrRender, "restricted.index-key", x.y.offset)
			}
			if key.i >= int64(len(recv.arr)) {
				if safe {
					return rVal{kind: rValNil, missing: true}, nil
				}
				return rVal{}, failAt(ErrRender, "restricted.index-out-of-bounds", x.offset)
			}
			return ev.classifyValue(recv.arr[key.i], x.offset)

		case rValObject:
			if key.kind != rValString {
				return rVal{}, failAt(ErrRender, "restricted.index-key", x.y.offset)
			}
			if fail := ev.chargeWork(len(key.s)+1, x.offset); fail != nil {
				return rVal{}, fail
			}
			raw, ok := recv.obj[key.s]
			if !ok {
				if safe {
					return rVal{kind: rValNil, missing: true}, nil
				}
				return rVal{}, failAt(ErrRender, "restricted.missing-key", x.offset)
			}
			return ev.classifyValue(raw, x.offset)

		default:
			return rVal{}, failAt(ErrRender, "restricted.index-receiver", x.offset)
		}

	case rExprNot:
		v, fail := ev.evalExpr(x.x, false)
		if fail != nil {
			return rVal{}, fail
		}
		if v.kind != rValBool {
			return rVal{}, failAt(ErrRender, "restricted.expected-bool", x.x.offset)
		}
		return rVal{kind: rValBool, b: !v.b}, nil

	case rExprBinary:
		switch x.strVal {
		case "??":
			lhs, fail := ev.evalExpr(x.x, true)
			if fail != nil {
				return rVal{}, fail
			}
			if !lhs.missing && lhs.kind != rValNil {
				return lhs, nil
			}
			return ev.evalExpr(x.y, probe)

		case "&&", "||":
			lhs, fail := ev.evalExpr(x.x, false)
			if fail != nil {
				return rVal{}, fail
			}
			if lhs.kind != rValBool {
				return rVal{}, failAt(ErrRender, "restricted.expected-bool", x.x.offset)
			}
			if (x.strVal == "&&" && !lhs.b) || (x.strVal == "||" && lhs.b) {
				return rVal{kind: rValBool, b: lhs.b}, nil
			}
			rhs, fail := ev.evalExpr(x.y, false)
			if fail != nil {
				return rVal{}, fail
			}
			if rhs.kind != rValBool {
				return rVal{}, failAt(ErrRender, "restricted.expected-bool", x.y.offset)
			}
			return rVal{kind: rValBool, b: rhs.b}, nil

		case "==", "!=":
			lhs, fail := ev.evalExpr(x.x, false)
			if fail != nil {
				return rVal{}, fail
			}
			rhs, fail := ev.evalExpr(x.y, false)
			if fail != nil {
				return rVal{}, fail
			}
			eq, fail := ev.equalScalars(lhs, rhs, x.offset)
			if fail != nil {
				return rVal{}, fail
			}
			if x.strVal == "!=" {
				eq = !eq
			}
			return rVal{kind: rValBool, b: eq}, nil

		default:
			return rVal{}, failAt(ErrPolicy, "restricted.binary-op", x.offset)
		}

	default:
		return rVal{}, failAt(ErrPolicy, "restricted.expr", x.offset)
	}
}

func (ev *restrictedEval) equalScalars(a, b rVal, off int) (bool, *restrictedFail) {
	switch a.kind {
	case rValNil:
		if b.kind != rValNil {
			return false, failAt(ErrRender, "restricted.compare-type", off)
		}
		return true, nil

	case rValBool:
		if b.kind != rValBool {
			return false, failAt(ErrRender, "restricted.compare-type", off)
		}
		return a.b == b.b, nil

	case rValString:
		if b.kind != rValString {
			return false, failAt(ErrRender, "restricted.compare-type", off)
		}
		// Charge string bytes before comparing, including equal-length unequal strings.
		charge := 1
		if len(a.s) == len(b.s) {
			charge = len(a.s) + 1
		}
		if fail := ev.chargeWork(charge, off); fail != nil {
			return false, fail
		}
		return a.s == b.s, nil

	case rValInt:
		switch b.kind {
		case rValInt:
			return a.i == b.i, nil
		case rValFloat:
			return equalIntFloat(a.i, b.f), nil
		default:
			return false, failAt(ErrRender, "restricted.compare-type", off)
		}

	case rValFloat:
		switch b.kind {
		case rValFloat:
			return a.f == b.f, nil
		case rValInt:
			return equalIntFloat(b.i, a.f), nil
		default:
			return false, failAt(ErrRender, "restricted.compare-type", off)
		}

	default:
		return false, failAt(ErrRender, "restricted.compare-type", off)
	}
}

// equalIntFloat compares an exact int64 against a finite float64 without
// rounding the int64 to float64.
func equalIntFloat(i int64, f float64) bool {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return false
	}
	if math.Trunc(f) != f {
		return false
	}
	// Exact IEEE-754 bounds for int64: [-2^63, 2^63).
	if f < -9223372036854775808.0 || f >= 9223372036854775808.0 {
		return false
	}
	return i == int64(f)
}
