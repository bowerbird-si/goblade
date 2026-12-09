package migrate

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/migrate/php"
)

type expression struct{ code, kind, path string }

func code(s, k string) expression { return expression{code: s, kind: k} }
func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var directHelpers = words("collect count len isset empty e __ trans trans_choice range route url old config csrf_token")
var stringHelpers = words("e __ trans trans_choice route url csrf_token")
var boolHelpers = words("isset empty is_array is_string is_numeric array_key_exists in_array boolval")
var intHelpers = words("count len strlen mb_strlen mb_strwidth intval")
var phpNames = eval.DefaultNamespaces()
var constant = map[string]string{
	"JSON_HEX_TAG": "1", "JSON_HEX_AMP": "2", "JSON_HEX_APOS": "4", "JSON_HEX_QUOT": "8", "JSON_FORCE_OBJECT": "16",
	"JSON_NUMERIC_CHECK": "32", "JSON_UNESCAPED_SLASHES": "64", "JSON_PRETTY_PRINT": "128", "JSON_UNESCAPED_UNICODE": "256",
	"JSON_PRESERVE_ZERO_FRACTION": "1024", "JSON_INVALID_UTF8_IGNORE": "1048576", "JSON_INVALID_UTF8_SUBSTITUTE": "2097152", "JSON_THROW_ON_ERROR": "4194304",
	"STR_PAD_LEFT": "0", "STR_PAD_RIGHT": "1", "STR_PAD_BOTH": "2", "PHP_ROUND_HALF_UP": "1", "PHP_ROUND_HALF_DOWN": "2", "PHP_ROUND_HALF_EVEN": "3", "PHP_ROUND_HALF_ODD": "4",
	"ENT_QUOTES": "3", "ENT_COMPAT": "2", "ENT_NOQUOTES": "0", "ENT_SUBSTITUTE": "8", "ENT_HTML401": "0", "ENT_HTML5": "48", "PHP_QUERY_RFC1738": "1", "PHP_QUERY_RFC3986": "2",
}

func number(s string) (string, string, error) {
	raw := s
	if strings.Contains(s, "_") {
		for i := range len(s) {
			if s[i] == '_' && (i == 0 || i == len(s)-1 || !hex(s[i-1]) || !hex(s[i+1])) {
				return "", "", fmt.Errorf("invalid PHP number %q", raw)
			}
		}
		s = strings.ReplaceAll(s, "_", "")
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "0x") || strings.HasPrefix(lower, "0o") || strings.HasPrefix(lower, "0b") || !strings.ContainsAny(lower, ".e") {
		i, e := strconv.ParseInt(s, 0, 64)
		if e != nil {
			return "", "", fmt.Errorf("unsupported PHP integer %q", raw)
		}
		return strconv.FormatInt(i, 10), "int", nil
	}
	f, e := strconv.ParseFloat(s, 64)
	if e != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return "", "", fmt.Errorf("unsupported PHP float %q", raw)
	}
	if strings.HasPrefix(s, ".") {
		s = "0" + s
	}
	if strings.HasSuffix(s, ".") {
		s += "0"
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, ".e", ".0e"), ".E", ".0E")
	return s, "float", nil
}
func hex(b byte) bool { return strings.ContainsRune("0123456789abcdefABCDEF", rune(b)) }
func strval(e expression) string {
	if e.kind == "string" {
		return e.code
	}
	return "php.strval(" + e.code + ")"
}
func truth(e expression) string {
	switch e.kind {
	case "bool":
		return e.code
	case "nil":
		return "false"
	case "collection", "date", "html", "attributes":
		return "(func(_) => true)(" + e.code + ")"
	}
	return "php.boolval(" + e.code + ")"
}
func echo(e expression) string {
	switch e.kind {
	case "collection":
		return "php.json_encode(" + e.code + ")"
	case "list", "map":
		return "php.echo(" + e.code + ")"
	case "string", "int", "nil", "html", "attributes", "native":
		return e.code
	default:
		return "php.blade_echo(" + e.code + ")"
	}
}
func dotted(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func (m *migration) typed(s, k, p string) expression {
	if hint := m.cfg.Types[p]; hint != "" {
		k = hint
	}
	if hint := m.cfg.Shared[p]; hint != "" {
		k = hint
	}
	return expression{s, k, p}
}
func (m *migration) expr(n *php.Node) (expression, error) {
	errAt := func(format string, a ...any) (expression, error) {
		return expression{}, &php.Error{Offset: n.At, Detail: fmt.Sprintf(format, a...)}
	}
	child := func(i int) (expression, error) { return m.expr(n.Args[i]) }
	switch n.Kind {
	case "var":
		if n.Text == "this" || words("_GET _POST _REQUEST _SERVER _ENV _FILES _COOKIE _SESSION GLOBALS")[n.Text] {
			return errAt("unsupported PHP global $%s", n.Text)
		}
		name := variable(n.Text)
		m.use(n.Text)
		return m.typed(name, m.bindings[n.Text], n.Text), nil
	case "literal":
		if strings.EqualFold(n.Text, "null") {
			return code("nil", "nil"), nil
		}
		return code(strings.ToLower(n.Text), "bool"), nil
	case "number":
		s, k, e := number(n.Text)
		return code(s, k), e
	case "string", "here":
		parts, e := php.DecodeString(n.Text, n.Kind == "here", true)
		if e != nil {
			return errAt("%v", e)
		}
		if len(parts) == 1 {
			return code(strconv.Quote(parts[0]), "string"), nil
		}
		var terms []string
		for i, p := range parts {
			if i%2 == 0 {
				if p != "" {
					terms = append(terms, strconv.Quote(p))
				}
			} else {
				a, e := m.expr(&php.Node{Kind: "var", Text: p, At: n.At})
				if e != nil {
					return a, e
				}
				terms = append(terms, strval(a))
			}
		}
		return code("("+strings.Join(terms, " + ")+")", "string"), nil
	case "name":
		if s, ok := constant[n.Text]; ok {
			return code(s, "int"), nil
		}
		return errAt("unsupported PHP constant %s", n.Text)
	case "group":
		a, e := child(0)
		a.code = "(" + a.code + ")"
		return a, e
	case "cast", "unary":
		a, e := child(0)
		if e != nil {
			return a, e
		}
		if n.Kind == "cast" {
			switch strings.ToLower(n.Text) {
			case "string":
				return code(strval(a), "string"), nil
			case "bool", "boolean":
				return code(truth(a), "bool"), nil
			case "int", "integer":
				return code("php.intval("+a.code+")", "int"), nil
			case "float", "double":
				return code("php.floatval("+a.code+")", "float"), nil
			default:
				return errAt("unsupported PHP cast %s", n.Text)
			}
		}
		switch n.Text {
		case "!":
			return code("!"+truth(a), "bool"), nil
		case "-", "+":
			if a.kind == "int" || a.kind == "float" {
				return code("("+n.Text+a.code+")", a.kind), nil
			}
			// PHP unary +/- coerces numeric strings; Go unary +/- rejects strings.
			return code("php.arithmetic("+strconv.Quote(n.Text)+", 0, "+a.code+")", ""), nil
		default:
			return errAt("unsupported PHP unary operator %s", n.Text)
		}
	case "array":
		return m.array(n)
	case "index":
		a, e := child(0)
		if e != nil {
			return a, e
		}
		b, e := child(1)
		if e != nil {
			return b, e
		}
		// PHP string offsets are bytes, not Go's integer result from string indexing.
		if (a.kind == "map" && b.kind == "string" || a.kind == "list" && b.kind == "int") && n.Args[1].Kind != "unary" {
			return code(a.code+"["+b.code+"]", ""), nil
		}
		return code("php.offset_get("+a.code+", "+b.code+")", ""), nil
	case "member":
		if n.Text == "::" {
			return errAt("unsupported PHP static member %s", n.Args[1].Text)
		}
		a, e := child(0)
		if e != nil {
			return a, e
		}
		key := n.Args[1].Text
		if a.path == "loop" || strings.HasPrefix(a.path, "loop.parent") {
			k := map[string]string{"index": "int", "iteration": "int", "remaining": "int", "count": "int", "depth": "int", "first": "bool", "last": "bool", "even": "bool", "odd": "bool", "parent": "loop"}[key]
			if k != "" {
				dot := "."
				if n.Text == "?->" {
					dot = "?."
				}
				return expression{a.code + dot + exported(key), k, a.path + "." + key}, nil
			}
		}
		p := ""
		if a.path != "" {
			p = a.path + "." + key
			m.use(p)
		}
		if key == "attributes" && n.Text == "->" {
			return m.typed("php.blade_attributes("+a.code+")", "", p), nil
		}
		find := "."
		if n.Text == "?->" {
			find = "?."
		}
		if words("true false nil in")[key] {
			if find == "?." {
				return errAt("unsupported nullsafe property %s", key)
			}
			return m.typed(a.code+"["+strconv.Quote(key)+"]", "", p), nil
		}
		return m.typed(a.code+find+key, "", p), nil
	case "call":
		return m.call(n)
	case "closure":
		params := n.Args[:len(n.Args)-1]
		pop := m.localScope(params)
		defer pop()
		names := make([]string, len(params))
		for i, p := range params {
			names[i] = variable(p.Text)
		}
		b, e := child(len(params))
		return code("func("+strings.Join(names, ", ")+") => "+b.code, "callable"), e
	case "ternary", "elvis":
		a, e := child(0)
		if e != nil {
			return a, e
		}
		b, e := child(1)
		if e != nil {
			return b, e
		}
		if n.Kind == "elvis" {
			if a.kind == "" {
				return errAt("PHP short ternary on an untyped value needs a scalar or collection type hint")
			}
			return code("(func(__blade_value) => ("+truth(code("__blade_value", a.kind))+" ? php.dynamic(__blade_value) : "+b.code+"))("+a.code+")", same(a, b)), nil
		}
		c, e := child(2)
		if e != nil {
			return c, e
		}
		k := same(b, c)
		// Convert the selected branch at echo time when an expression mixes
		// collections with scalar values. Other contexts need their original type.
		if b.kind != c.kind {
			b.code = "php.dynamic(" + b.code + ")"
		}
		return code("("+truth(a)+" ? "+b.code+" : "+c.code+")", k), nil
	case "binary":
		return m.binary(n)
	}
	return errAt("unsupported PHP expression")
}
func same(a, b expression) string {
	if a.kind == b.kind {
		return a.kind
	}
	if a.kind == "nil" {
		return b.kind
	}
	if b.kind == "nil" {
		return a.kind
	}
	return ""
}
func (m *migration) binary(n *php.Node) (expression, error) {
	a, e := m.expr(n.Args[0])
	if e != nil {
		return a, e
	}
	b, e := m.expr(n.Args[1])
	if e != nil {
		return b, e
	}
	op := strings.ToLower(n.Text)
	x, y, k := a.code, b.code, same(a, b)
	switch op {
	case ".":
		x, y, op, k = strval(a), strval(b), "+", "string"
	case "&&", "and", "||", "or", "xor":
		x, y, k = truth(a), truth(b), "bool"
		switch op {
		case "and":
			op = "&&"
		case "or":
			op = "||"
		case "xor":
			op = "!="
		}
	case "==", "!=", "<>":
		s := "php.loose_eq(" + x + ", " + y + ")"
		if op != "==" {
			s = "!" + s
		}
		return code(s, "bool"), nil
	case "===", "!==":
		if a.kind != b.kind && scalar(a.kind) && scalar(b.kind) {
			return code(strconv.FormatBool(op == "!=="), "bool"), nil
		}
		if a.code == "nil" || b.code == "nil" {
			if a.code == "nil" && b.code == "nil" {
				return code(strconv.FormatBool(op == "==="), "bool"), nil
			}
			check := x
			if a.code == "nil" {
				check = y
			}
			s := "isset(" + check + ")"
			if op == "===" {
				s = "!" + s
			}
			return code(s, "bool"), nil
		}
		if a.kind == "" || b.kind == "" || !scalar(a.kind) || a.kind == "int" || a.kind == "float" {
			s := "php.strict_eq(" + x + ", " + y + ")"
			if op == "!==" {
				s = "!" + s
			}
			return code(s, "bool"), nil
		}
		op = strings.TrimSuffix(op, "=")
		k = "bool"
	case "??":
		if n.Args[0].Kind == "index" {
			v, err := m.probe(n.Args[0], "coalesce")
			if err != nil {
				return v, err
			}
			x = v.code
		}
		if a.kind == "" {
			k = b.kind
		}
		if a.kind != b.kind {
			y = "php.dynamic(" + y + ")"
		}
	case "<", ">", "<=", ">=":
		if a.kind == "int" || a.kind == "float" || b.kind == "int" || b.kind == "float" {
			x, y = "php.floatval("+x+")", "php.floatval("+y+")"
		} else if a.kind == "string" && b.kind == "string" {
			return expression{}, fmt.Errorf("PHP string ordering needs review")
		} else if a.kind == "" || b.kind == "" {
			return expression{}, fmt.Errorf("PHP ordering on untyped operands needs type hints")
		}
		k = "bool"
	case "/":
		x, y, k = "php.floatval("+x+")", "php.floatval("+y+")", "float"
	case "+", "-", "*", "%":
		if a.kind == "list" || a.kind == "map" || b.kind == "list" || b.kind == "map" {
			return expression{}, fmt.Errorf("PHP array arithmetic needs review")
		}
		return code("php.arithmetic("+strconv.Quote(op)+", "+x+", "+y+")", ""), nil
	case "|", "&", "^", "<<", ">>":
		l, le := strconv.ParseInt(x, 10, 64)
		r, re := strconv.ParseInt(y, 10, 64)
		if le != nil || re != nil || (op == "<<" || op == ">>") && (r < 0 || r > 63) {
			return expression{}, fmt.Errorf("dynamic PHP bitwise expression")
		}
		switch op {
		case "|":
			l |= r
		case "&":
			l &= r
		case "^":
			l ^= r
		case "<<":
			l <<= r
		case ">>":
			l >>= r
		}
		return code(strconv.FormatInt(l, 10), "int"), nil
	default:
		return expression{}, fmt.Errorf("unsupported PHP operator %s", op)
	}
	return code("("+x+" "+op+" "+y+")", k), nil
}
func scalar(k string) bool {
	return k == "int" || k == "float" || k == "string" || k == "bool" || k == "nil"
}

func (m *migration) array(n *php.Node) (expression, error) {
	var out []string
	keyed := false
	for _, a := range n.Args {
		keyed = keyed || a.Kind == "pair"
	}
	var index int64
	seenInt := false
	for _, a := range n.Args {
		if a.Kind != "pair" {
			v, e := m.expr(a)
			if e != nil {
				return v, e
			}
			if keyed {
				v.code = "[" + strconv.FormatInt(index, 10) + "]: " + v.code
				index++
				seenInt = true
			}
			out = append(out, v.code)
			continue
		}
		key, e := m.expr(a.Args[0])
		if e != nil {
			return key, e
		}
		val, e := m.expr(a.Args[1])
		if e != nil {
			return val, e
		}
		display := ""
		switch key.kind {
		case "string":
			lit, e := strconv.Unquote(key.code)
			if e != nil {
				return expression{}, fmt.Errorf("dynamic PHP array key")
			}
			if i, e := strconv.ParseInt(lit, 10, 64); e == nil && strconv.FormatInt(i, 10) == lit {
				key = code(lit, "int")
			} else if php.Identifier(lit) && !words("nil true false in")[lit] {
				display = lit
			} else {
				display = key.code
			}
		case "bool":
			key = code(map[string]string{"true": "1", "false": "0"}[key.code], "int")
		case "nil":
			display = `""`
		}
		if display == "" {
			raw := strings.Trim(key.code, "()")
			i, e := strconv.ParseInt(raw, 10, 64)
			if e != nil && key.kind == "float" {
				if f, fe := strconv.ParseFloat(raw, 64); fe == nil && f >= math.MinInt64 && f < math.MaxInt64 {
					i, e = int64(f), nil
				}
			}
			if e != nil || i == math.MaxInt64 {
				return expression{}, fmt.Errorf("dynamic or overflowing PHP array key")
			}
			if !seenInt || i >= index {
				index = i + 1
			}
			seenInt = true
			display = "[" + strconv.FormatInt(i, 10) + "]"
		}
		out = append(out, display+": "+val.code)
	}
	if keyed {
		return code("{"+strings.Join(out, ", ")+"}", "map"), nil
	}
	return code("["+strings.Join(out, ", ")+"]", "list"), nil
}

var collectionsAllowed = words("all avg average chunk collapse collect combine concat contains contains_strict count count_by diff diff_assoc diff_keys doesnt_contain doesnt_contain_strict duplicates every except filter first first_where flat_map flatten flip for_page get group_by has has_any implode intersect is_empty is_not_empty join key_by keys last map map_spread map_to_groups map_with_keys max median merge min mode nth only pad partition pluck prepend push put random reduce reject reverse search select shift skip slice sort sort_by sort_by_desc sort_desc sort_keys split sum take to_array to_json to_pretty_json union unique unique_strict values where where_between where_in where_in_strict where_not_in where_not_null where_null where_strict wrap zip")
var nativeMethods = words("first has any get all count is_empty is_not_empty has_any merge class style except only filter where_starts_with where_doesnt_start_with prepends to_html to_json is_active is_first is_last is_current current_page last_page has_more_pages items total links with_query_string on_each_side appends fragment get_attributes")
var mutating = words("delete update save create insert attach detach sync increment decrement destroy logout login attempt put push pop shift forget splice")
var authCalls = words("id check guest user")

func facadeCollection(ns, method string) bool {
	name := dotted(method)
	if ns == "collection" {
		return words("make wrap range times empty collect")[name]
	}
	return collectionsAllowed[name] || words("accessible add array arrayable boolean divide dot exists float forget from integer is_assoc is_list prepend_keys_with pull query set sort_recursive sort_recursive_desc string to_css_classes to_css_styles undot where_not_null")[name]
}

func (m *migration) call(n *php.Node) (expression, error) {
	f := n.Args[0]
	var args []expression
	for _, arg := range n.Args[1:] {
		a, e := m.expr(arg)
		if e != nil {
			return a, e
		}
		args = append(args, a)
	}
	emit := func(name, k string) expression {
		arr := make([]string, len(args))
		for i, a := range args {
			arr[i] = a.code
		}
		return code(name+"("+strings.Join(arr, ", ")+")", k)
	}
	switch f.Kind {
	case "name":
		name := strings.ToLower(strings.TrimPrefix(f.Text, "\\"))
		if mapped := m.cfg.Helpers[name]; mapped != "" {
			return emit(mapped, "native"), nil
		}
		if name == "route" && len(args) >= 2 && (len(args) != 2 || args[1].kind != "map") {
			return expression{}, fmt.Errorf("PHP route parameters need explicit names or a configured Go helper")
		}
		if name == "auth" && len(args) == 0 {
			return emit("auth", "auth"), nil
		}
		if name == "csrf_field" && len(args) == 0 {
			return code("csrf_field()", "html"), nil
		}
		if name == "method_field" && len(args) == 1 {
			return emit("method_field", "html"), nil
		}
		if name == "in_array" && len(args) >= 2 && len(args) <= 3 {
			if len(args) == 3 {
				if args[2].code == "true" {
					name = "containsStrict"
				} else if args[2].code == "false" {
					name = "contains"
				} else {
					return expression{}, fmt.Errorf("dynamic in_array strictness")
				}
			} else {
				name = "contains"
			}
			return code("collect("+args[1].code+")."+name+"("+args[0].code+")", "bool"), nil
		}
		if name == "empty" && len(args) == 1 {
			if n.Args[1].Kind == "index" {
				return m.probe(n.Args[1], "empty")
			}
			return code("!"+truth(args[0]), "bool"), nil
		}
		if name == "isset" {
			for i, arg := range n.Args[1:] {
				if arg.Kind == "index" {
					v, e := m.probe(arg, "coalesce")
					if e != nil {
						return v, e
					}
					args[i] = v
				}
			}
		}
		if name == "now" {
			return emit("carbon.now", "date"), nil
		}
		if name == "today" {
			return emit("carbon.today", "date"), nil
		}
		if name == "class_basename" {
			return emit("str.classBasename", "string"), nil
		}
		if name == "data_get" {
			if len(args) < 2 || len(args) > 3 {
				return expression{}, fmt.Errorf("data_get expects 2 or 3 arguments")
			}
			keyNode := n.Args[2]
			if keyNode.Kind == "array" {
				return expression{}, fmt.Errorf("data_get array path requires manual review")
			}
			if keyNode.Kind == "string" {
				parts, err := php.DecodeString(keyNode.Text, false, true)
				if err != nil || len(parts) != 1 || strings.Contains(parts[0], "*") {
					return expression{}, fmt.Errorf("data_get wildcard or interpolated path requires manual review")
				}
			}
			if len(args) == 3 && args[2].kind == "collection" {
				return expression{}, fmt.Errorf("data_get Collection default has PHP object truthiness and JSON string conversion")
			}
			return emit("arr.get", ""), nil
		}
		if name == "is_null" && len(args) == 1 {
			return code("!isset("+args[0].code+")", "bool"), nil
		}
		if directHelpers[name] {
			k := "native"
			switch {
			case boolHelpers[name]:
				k = "bool"
			case stringHelpers[name]:
				k = "string"
			case intHelpers[name]:
				k = "int"
			case name == "collect":
				return emit("php.collect", "collection"), nil
			case name == "range":
				k = "list"
			case name == "old" || name == "config":
				k = ""
			}
			return emit(name, k), nil
		}
		if _, ok := phpNames["php"][name]; ok {
			k := "native"
			switch {
			case boolHelpers[name]:
				k = "bool"
			case intHelpers[name]:
				k = "int"
			case words("round floor ceil floatval abs")[name]:
				k = "float"
			case words("array_keys array_values array_filter array_slice array_column array_fill explode mb_str_split")[name]:
				k = "list"
			case name == "json_decode":
				k = ""
			}
			return emit("php."+name, k), nil
		}
		return expression{}, fmt.Errorf("unknown PHP function %s", f.Text)
	case "member":
		receiver, member := f.Args[0], f.Args[1].Text
		method := dotted(member)
		if f.Text == "::" && receiver.Kind == "name" {
			class := strings.TrimPrefix(receiver.Text, "\\")
			namespace := m.cfg.Classes[class]
			if namespace != "" {
				return emit(namespace+"."+member, "native"), nil
			}
			namespace = map[string]string{
				"Str": "str", "Illuminate\\Support\\Str": "str", "Arr": "arr", "Illuminate\\Support\\Arr": "arr",
				"Number": "number", "Illuminate\\Support\\Number": "number", "Carbon": "carbon", "Carbon\\Carbon": "carbon", "CarbonImmutable": "carbon", "Carbon\\CarbonImmutable": "carbon", "Illuminate\\Support\\Carbon": "carbon",
				"Js": "js", "Illuminate\\Support\\Js": "js", "Collection": "collection", "Illuminate\\Support\\Collection": "collection",
			}[class]
			if namespace == "arr" || namespace == "collection" {
				if !facadeCollection(namespace, member) {
					return expression{}, fmt.Errorf("unsupported %s helper %s", class, member)
				}
			} else if _, ok := phpNames[namespace][member]; !ok {
				return expression{}, fmt.Errorf("unsupported static PHP call %s::%s", class, member)
			}
			k := "native"
			switch namespace {
			case "js":
				k = "javascript"
			case "collection":
				switch method {
				case "empty":
					return emit("php.collection_empty", "collection"), nil
				case "wrap":
					return emit("php.collection_wrap", "collection"), nil
				case "make", "collect":
					return emit("php.collect", "collection"), nil
				}
				k = "collection"
			case "carbon":
				if words("now today tomorrow yesterday parse create createFromFormat instance")[member] {
					k = "date"
				}
			case "arr":
				if words("has hasAll hasAny isList isAssoc exists")[member] {
					k = "bool"
				}
			}
			return emit(namespace+"."+member, k), nil
		}
		if f.Text == "::" {
			return expression{}, fmt.Errorf("dynamic PHP static call")
		}
		if f.Text == "?->" {
			return expression{}, fmt.Errorf("nullsafe PHP method call requires an explicit Go guard")
		}
		a, e := m.expr(receiver)
		if e != nil {
			return a, e
		}
		if a.kind == "auth" {
			if !authCalls[method] || len(args) > 0 {
				return expression{}, fmt.Errorf("unsupported auth method %s", member)
			}
			if method == "user" {
				return code("auth_user", "native"), nil
			}
			k := "bool"
			if method == "id" {
				k = "string"
			}
			return emit(a.code+"."+member, k), nil
		}
		if a.kind == "collection" && collectionsAllowed[method] {
			if mutating[method] {
				return expression{}, fmt.Errorf("mutating PHP collection method %s", member)
			}
			k := "collection"
			if words("count avg average max min median mode sum search get first first_where last join implode to_json to_pretty_json")[method] {
				k = ""
			}
			if method == "join" || method == "implode" {
				args = append([]expression{a}, args...)
				return emit("php.collection_"+method, ""), nil
			}
			if words("to_json to_pretty_json")[method] {
				k = "string"
			}
			if method == "count" {
				k = "int"
			}
			if words("only except")[method] {
				return emit("arr."+member, "collection"), fmt.Errorf("PHP Collection.%s differs from Goblade for nested keys; use an explicit Go helper", member)
			}
			if words("all to_array")[method] {
				k = "list"
			}
			if words("contains contains_strict doesnt_contain doesnt_contain_strict every has has_any is_empty is_not_empty")[method] {
				k = "bool"
			}
			return emit(a.code+"."+member, k), nil
		}
		if a.path == "errors" && words("has any first get all count")[method] {
			k := map[string]string{"has": "bool", "any": "bool", "first": "string", "get": "list", "all": "list", "count": "int"}[method]
			return emit(a.code+"."+method, k), nil
		}
		if method == "attributes" && len(args) == 0 && a.path != "" {
			k := ""
			if a.path == "slot" || a.kind == "html" {
				k = "attributes"
			}
			return emit(a.code+".Attributes", k), nil
		}
		if (a.path == "attributes" || a.path == "slot" || a.path == "errors" || strings.HasPrefix(a.path, "errors.") || a.kind == "attributes" || a.kind == "html") && nativeMethods[method] {
			k := "native"
			if words("merge class style except only filter where_starts_with where_doesnt_start_with prepends to_html")[method] {
				k = "html"
			}
			if words("has any is_empty is_not_empty has_any")[method] {
				k = "bool"
			}
			methodName := map[string]string{"to_html": "HTML", "where_doesnt_start_with": "WhereDoesntStartWith", "where_starts_with": "WhereStartsWith", "get_attributes": "All", "is_not_empty": "IsNotEmpty", "is_empty": "IsEmpty", "has_any": "HasAny"}[method]
			if methodName == "" {
				methodName = exported(member)
			}
			if k == "html" && method != "to_html" {
				k = "attributes"
			}
			return emit(a.code+"."+methodName, k), nil
		}
		if a.kind == "date" {
			if _, ok := phpNames["carbon"][member]; ok {
				args = append([]expression{a}, args...)
				return emit("carbon."+member, "native"), nil
			}
		}
		return expression{}, fmt.Errorf("unsupported PHP method %s; move application work into Go", member)
	}
	return expression{}, fmt.Errorf("dynamic PHP function call")
}

func (m *migration) probe(n *php.Node, mode string) (expression, error) {
	if n.Kind != "index" {
		return m.expr(n)
	}
	a, err := m.probe(n.Args[0], "coalesce")
	if err != nil {
		return a, err
	}
	b, err := m.expr(n.Args[1])
	if err != nil {
		return b, err
	}
	k := ""
	if mode == "isset" || mode == "empty" {
		k = "bool"
	}

	return code("php.offset_"+mode+"("+a.code+", "+b.code+")", k), nil
}
