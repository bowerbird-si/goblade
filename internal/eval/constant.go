package eval

import (
	"fmt"
	"go/constant"
	"go/token"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/value"
)

var (
	intType    = reflect.TypeFor[int]()
	floatType  = reflect.TypeFor[float64]()
	stringType = reflect.TypeFor[string]()
	boolType   = reflect.TypeFor[bool]()
)

// datum carries an untyped Go constant until its surrounding operation supplies
// a type. Missing is distinct from a resolved nil, including on safe paths.
type datum struct {
	v       value.Value
	c       constant.Value
	missing bool
	place   *binding
}

func data(x any) datum { return datum{v: value.Wrap(x)} }

func (d datum) materialize(t reflect.Type) (value.Value, error) {
	if d.c == nil {
		return d.v, nil
	}
	if t == nil || t.Kind() == reflect.Interface {
		switch d.c.Kind() {
		case constant.Bool:
			return value.Wrap(constant.BoolVal(d.c)), nil
		case constant.Int:
			if n, ok := constant.Int64Val(d.c); ok && int64(int(n)) == n {
				return value.Wrap(int(n)), nil
			}
			t = intType
		case constant.Float:
			if f, _ := constant.Float64Val(d.c); !math.IsInf(f, 0) {
				return value.Wrap(f), nil
			}
			t = floatType
		case constant.String:
			return value.Wrap(constant.StringVal(d.c)), nil
		}
	}
	return fit(d.c, t)
}

func fit(c constant.Value, t reflect.Type) (value.Value, error) {
	switch t {
	case boolType:
		if c.Kind() == constant.Bool {
			return value.Wrap(constant.BoolVal(c)), nil
		}
		return value.Value{}, typeError("untyped %s constant is not representable as %s", c.Kind(), t)
	case stringType:
		if c.Kind() == constant.String {
			return value.Wrap(constant.StringVal(c)), nil
		}
		return value.Value{}, typeError("untyped %s constant is not representable as %s", c.Kind(), t)
	case intType:
		if n, ok := constant.Int64Val(constant.ToInt(c)); ok && int64(int(n)) == n {
			return value.Wrap(int(n)), nil
		}
		return value.Value{}, typeError("untyped %s constant is not representable as %s", c.Kind(), t)
	case floatType:
		if f, _ := constant.Float64Val(constant.ToFloat(c)); numeric(c.Kind()) && !math.IsInf(f, 0) {
			return value.Wrap(f), nil
		}
		return value.Value{}, typeError("untyped %s constant is not representable as %s", c.Kind(), t)
	}
	switch t.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
	default:
		return value.Value{}, typeError("untyped %s constant is not representable as %s", c.Kind(), t)
	}
	r := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.Bool:
		if c.Kind() == constant.Bool {
			r.SetBool(constant.BoolVal(c))
			return value.Wrap(r.Interface()), nil
		}
	case reflect.String:
		if c.Kind() == constant.String {
			r.SetString(constant.StringVal(c))
			return value.Wrap(r.Interface()), nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n, ok := constant.Int64Val(constant.ToInt(c)); ok && !r.OverflowInt(n) {
			r.SetInt(n)
			return value.Wrap(r.Interface()), nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if n, ok := constant.Uint64Val(constant.ToInt(c)); ok && !r.OverflowUint(n) {
			r.SetUint(n)
			return value.Wrap(r.Interface()), nil
		}
	case reflect.Float32:
		if f, _ := constant.Float32Val(constant.ToFloat(c)); numeric(c.Kind()) && !math.IsInf(float64(f), 0) {
			r.SetFloat(float64(f))
			return value.Wrap(r.Interface()), nil
		}
	case reflect.Float64:
		if f, _ := constant.Float64Val(constant.ToFloat(c)); numeric(c.Kind()) && !math.IsInf(f, 0) {
			r.SetFloat(f)
			return value.Wrap(r.Interface()), nil
		}
	}
	return value.Value{}, typeError("untyped %s constant is not representable as %s", c.Kind(), t)
}

func numeric(k constant.Kind) bool { return k == constant.Int || k == constant.Float }

func numberToken(s string) token.Token {
	digits := strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if len(digits) != len(s) {
		if strings.ContainsAny(digits, ".pP") {
			return token.FLOAT
		}
	} else if strings.ContainsAny(s, ".eE") {
		return token.FLOAT
	}
	return token.INT
}

const constantBits = 16 << 10

func (s *Scope) literal(spelling string) (datum, error) {
	switch spelling {
	case "nil":
		return datum{}, nil
	case "true", "false":
		return datum{c: constant.MakeBool(spelling == "true")}, nil
	case "":
		return datum{}, typeError("empty literal")
	}
	if err := s.state.Budget.ChargeWork(len(spelling)); err != nil {
		return datum{}, err
	}
	switch spelling[0] {
	case '\'', '"', '`':
		t, err := unquote(spelling)
		if err != nil {
			return datum{}, err
		}
		return datum{c: constant.MakeString(t)}, nil
	}
	if len(spelling) > constantBits/4 {
		return datum{}, &budget.Error{Kind: budget.KindLimit, Resource: "numeric constant size"}
	}
	kind := numberToken(spelling)
	if kind == token.FLOAT {
		exponents := "eE"
		if strings.HasPrefix(spelling, "0x") || strings.HasPrefix(spelling, "0X") {
			exponents = "pP"
		}
		if i := strings.IndexAny(spelling, exponents); i >= 0 {
			digits := strings.ReplaceAll(spelling[i+1:], "_", "")
			exp, err := strconv.ParseInt(digits, 10, 32)
			if err != nil || exp < -constantBits || exp > constantBits {
				return datum{}, &budget.Error{Kind: budget.KindLimit, Resource: "numeric constant exponent"}
			}
		}
	}
	c := constant.MakeFromLiteral(spelling, kind, 0)
	if c.Kind() == constant.Unknown {
		return datum{}, typeError("invalid or unrepresentable numeric literal")
	}
	return datum{c: c}, nil
}

func unquote(s string) (string, error) {
	if s[0] != '\'' {
		return strconv.Unquote(s)
	}
	if len(s) < 2 || s[len(s)-1] != '\'' {
		return "", strconv.ErrSyntax
	}
	body := s[1 : len(s)-1]
	if !strings.ContainsRune(body, '\\') {
		return body, nil
	}
	var out strings.Builder
	out.Grow(len(body))
	for body != "" {
		r, wide, tail, err := strconv.UnquoteChar(body, '\'')
		if err != nil {
			return "", err
		}
		if wide {
			out.WriteRune(r)
		} else {
			out.WriteByte(byte(r))
		}
		body = tail
	}
	return out.String(), nil
}

func magnitude(c constant.Value) int {
	switch n := constant.Val(c).(type) {
	case *big.Int:
		return n.BitLen()
	case *big.Rat:
		return n.Num().BitLen() + n.Denom().BitLen()
	case *big.Float:
		return int(n.Prec())
	default:
		return 64
	}
}

func constBinary(a, b constant.Value, op string, meter *budget.Budget) (datum, error) {
	ka, kb := a.Kind(), b.Kind()
	if ka == constant.String && kb == constant.String {
		switch op {
		case "+", "==", "!=", "<", "<=", ">", ">=":
		default:
			return datum{}, typeError("operator %s does not accept strings", op)
		}
		// Flatten at each dispatch so length/compare do not allocate another
		// copy of a deferred go/constant string tree.
		return typedBinary(data(constant.StringVal(a)), data(constant.StringVal(b)), op, meter, op == "+")
	}
	if err := meter.ChargeWork(1); err != nil {
		return datum{}, err
	}
	num := numeric(ka) && numeric(kb)
	if num {
		ma, mb := magnitude(a), magnitude(b)
		if ma+mb > constantBits {
			return datum{}, &budget.Error{Kind: budget.KindLimit, Resource: "numeric constant size"}
		}
		if units := (ma * mb) / 4096; units > 1 {
			if err := meter.ChargeWork(units); err != nil {
				return datum{}, err
			}
		}
	}
	switch op {
	case "==", "!=", "<", "<=", ">", ">=":
		if !num && !(ka == constant.Bool && kb == constant.Bool && (op == "==" || op == "!=")) {
			return datum{}, typeError("operator %s does not accept %s and %s", op, ka, kb)
		}
		t := mapToken(op)
		return datum{c: constant.MakeBool(constant.Compare(a, t, b))}, nil
	case "+", "-", "*", "/", "%":
		if !num || op == "%" && (ka != constant.Int || kb != constant.Int) {
			return datum{}, typeError("operator %s does not accept %s and %s", op, ka, kb)
		}
		if (op == "/" || op == "%") && constant.Sign(b) == 0 {
			return datum{}, typeError("division by zero")
		}
		t := mapToken(op)
		if op == "/" && ka == constant.Int && kb == constant.Int {
			t = token.QUO_ASSIGN // go/constant's integer quotient
		}
		c := constant.BinaryOp(a, t, b)
		if c.Kind() == constant.Unknown {
			return datum{}, typeError("unrepresentable result of %s", op)
		}
		return datum{c: c}, nil
	default:
		return datum{}, fmt.Errorf("unknown operator %q", op)
	}
}

func mapToken(op string) token.Token {
	switch op {
	case "+":
		return token.ADD
	case "-":
		return token.SUB
	case "*":
		return token.MUL
	case "/":
		return token.QUO
	case "%":
		return token.REM
	case "==":
		return token.EQL
	case "!=":
		return token.NEQ
	case "<":
		return token.LSS
	case "<=":
		return token.LEQ
	case ">":
		return token.GTR
	case ">=":
		return token.GEQ
	}
	return token.ILLEGAL
}

// LiteralString decodes string operands without evaluating expressions.
func LiteralString(x *ast.Expr) (string, bool) {
	if x == nil || x.Kind != ast.Literal || x.Value == "" || !strings.ContainsRune("\"'`", rune(x.Value[0])) {
		return "", false
	}
	out, err := unquote(x.Value)
	return out, err == nil
}
