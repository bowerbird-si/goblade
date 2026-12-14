//go:build !goblade_no_format

package eval_test

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/value"
	"github.com/bowerbird-si/laravel-go-format/js"
	"github.com/bowerbird-si/laravel-go-format/php"
)

func formattingScope(data map[string]any, b *budget.Budget) *eval.Scope {
	return eval.NewScope(data, eval.Options{Budget: b, Namespaces: eval.DefaultNamespaces(), Repanic: true, StrictMissingKeys: true})
}

func TestFormatBridgeHelpers(t *testing.T) {
	s := formattingScope(map[string]any{
		"payload": map[string]any{"tag": "<b>"},
		"large":   int64(9007199254740993),
	}, nil)
	jsWant, err := js.From(map[string]any{"tag": "<b>"}, php.JSONNone, 512)
	if err != nil {
		t.Fatal(err)
	}
	type formatCase struct {
		source string
		want   any
	}
	cases := []formatCase{
		{`php.number_format(large, 0, ".", "_")`, "9_007_199_254_740_993"},
		{`php.number_format(1234.5, 2)`, "1,234.50"},
		{`php.sprintf("%04d %s", 7, "ok")`, "0007 ok"},
		{`php.round(2.5, 0, 3)`, float64(2)},
		{`php.ceil(-1.5)`, float64(-1)}, {`php.floor(-1.5)`, float64(-2)}, {`php.abs(-5)`, int64(5)},
		{`php.intval("12 ok")`, int64(12)}, {`php.floatval("1.5 ok")`, 1.5}, {`php.strval(false)`, ""},
		{`php.boolval("0")`, false}, {`php.echo(true)`, "1"},
		{`php.trim("  a  ")`, "a"}, {`php.ltrim("..a.", ".")`, "a."}, {`php.rtrim("..a.", ".")`, "..a"},
		{`php.strtolower("ÉOK")`, "Éok"}, {`php.strtoupper("éok")`, "éOK"},
		{`php.strlen("猫")`, 3}, {`php.mb_strlen("猫")`, 1},
		{`php.substr("abc", -2, 1)`, "b"}, {`php.mb_substr("a猫b", 1, 1)`, "猫"},
		{`php.strpos("a猫", "猫")`, 1}, {`php.mb_strpos("猫a", "a")`, 1}, {`php.strpos("abc", "z")`, false},
		{`php.str_contains("a", "")`, true}, {`php.str_starts_with("ab", "a")`, true},
		{`php.str_ends_with("ab", "b")`, true}, {`php.str_replace("cat", "dog", "cat!")`, "dog!"},
		{`php.str_ireplace(["a","b"], ["b","c"], "A!")`, "c!"},
		{`php.str_repeat("ab", 2)`, "abab"}, {`php.str_pad("a", 4, "-", 2)`, "-a--"},
		{`php.mb_str_pad("猫", 3, "字")`, "猫字字"}, {`php.explode(",", "a,b,c", -1)`, []string{"a", "b"}},
		{`php.implode(["a", "b"])`, "ab"}, {`php.join(",", ["a", "b"])`, "a,b"},
		{`php.json_encode({a: "<b>"}, 1)`, `{"a":"\u003Cb\u003E"}`},
		{`php.htmlspecialchars("<b>")`, "&lt;b&gt;"}, {`php.strip_tags("<b>a</b>")`, "a"},
		{`php.nl2br("a\nb", false)`, "a<br>\nb"}, {`php.rawurlencode("a b")`, "a%20b"},
		{`php.urlencode("a b")`, "a+b"}, {`php.base64_encode("abc")`, "YWJj"}, {`php.base64_decode("YWJj", true)`, "abc"},
		{`php.ucfirst("foo")`, "Foo"}, {`php.lcfirst("FOO")`, "fOO"}, {`php.ucwords("a-b", "-")`, "A-B"},
		{`php.wordwrap("aa bb", 2, "|")`, "aa|bb"}, {`php.strtr("aabb", {aa: "c", b: "d"})`, "cdd"},
		{`php.strtr("aabb", "ab", "cd")`, "ccdd"},
		{`php.preg_split("/,+/", "a,,b")`, []string{"a", "b"}},
		{`php.strtotime("tomorrow", 0)`, int64(86400)},
		{`str.slug("Hello World")`, "hello-world"}, {`str.camel("hello world")`, "helloWorld"},
		{`str.snake("HelloWorld", "/")`, "hello/world"}, {`str.kebab("HelloWorld")`, "hello-world"},
		{`str.studly("hello_world")`, "HelloWorld"}, {`str.title("hello world")`, "Hello World"},
		{`str.headline("hello_world")`, "Hello World"}, {`str.lower("É")`, "é"}, {`str.upper("é")`, "É"},
		{`str.ucfirst("foo")`, "Foo"}, {`str.lcfirst("Foo")`, "foo"},
		{`str.limit("hello world", 4, "!")`, "hell!"}, {`str.words("one two three", 2)`, "one two..."},
		{`str.excerpt("a café in town", "café")`, "a café in town"}, {`str.length("猫")`, 1},
		{`str.substr("猫abc", 1, 2)`, "ab"}, {`str.contains("Hello", "he", true)`, true},
		{`str.startsWith("abc", "b", "a")`, true}, {`str.endsWith("abc", "b", "c")`, true},
		{`str.before("a/b/c", "/")`, "a"}, {`str.beforeLast("a/b/c", "/")`, "a/b"},
		{`str.after("a/b/c", "/")`, "b/c"}, {`str.afterLast("a/b/c", "/")`, "c"},
		{`str.between("[a]", "[", "]")`, "a"}, {`str.replace("a", "-", "aba")`, "-b-"},
		{`str.replaceFirst("a", "-", "aba")`, "-ba"}, {`str.replaceLast("a", "-", "aba")`, "ab-"},
		{`str.remove("a", "aba")`, "b"}, {`str.padBoth("猫", 4, "-")`, "-猫--"},
		{`str.padLeft("猫", 3, "-")`, "--猫"}, {`str.padRight("猫", 3, "-")`, "猫--"},
		{`str.repeat("a", 3)`, "aaa"}, {`str.reverse("a猫")`, "猫a"}, {`str.squish("a  b")`, "a b"},
		{`str.trim("..a..", ".")`, "a"}, {`str.ltrim(" a ")`, "a "}, {`str.rtrim(" a ")`, " a"},
		{`str.mask("abcd", "*", 1, 2)`, "a**d"}, {`str.wrap("x", "[", "]")`, "[x]"},
		{`str.unwrap("[x]", "[", "]")`, "x"}, {`str.plural("child", 2)`, "children"},
		{`str.singular("children")`, "child"}, {`str.ascii("café")`, "cafe"},
		{`str.is("a*", "abc")`, true}, {`str.match("/[ab]/", "ca")`, "a"},
		{`str.matchAll("/[ab]/", "abc")`, []string{"a", "b"}}, {`str.replaceMatches("/(a)/", "$1-", "cat")`, "ca-t"},
		{`len(str.uuid())`, 36}, {`len(str.ulid())`, 26}, {`len(str.random(4))`, 4}, {`len(str.password(4))`, 4},
		{`number.format(1234.5, 2)`, "1,234.50"}, {`number.percentage(50, 1)`, "50.0%"},
		{`number.currency(5, "USD")`, "$5.00"}, {`number.fileSize(2560, 1)`, "2.5 KB"},
		{`number.abbreviate(1200, 1)`, "1.2K"}, {`number.forHumans(1200, 1)`, "1.2 thousand"},
		{`number.ordinal(12)`, "12th"}, {`number.spell(12)`, "twelve"}, {`number.spellOrdinal(12)`, "twelfth"},
		{`number.clamp(120, 0, 100)`, int64(100)}, {`number.trim(12.0)`, int64(12)},
		{`number.pairs(10, 5)[1][1]`, int64(9)}, {`number.parseInt("1,234")`, int64(1234)},
		{`number.parseFloat("1,234.5")`, 1234.5},
		{`carbon.format(carbon.parse("2024-01-02"), "Y/m/d")`, "2024/01/02"},
		{`carbon.isoFormat(carbon.parse("2024-01-02"), "YYYY-MM-DD")`, "2024-01-02"},
		{`carbon.toDateString(carbon.addDays(carbon.fromUnix(0), 2))`, "1970-01-03"},
		{`carbon.toDateString(carbon.subDays(carbon.fromUnix(0), 2))`, "1969-12-30"},
		{`carbon.timestamp(carbon.addMinutes(carbon.addHours(carbon.fromUnix(0), 1), 2))`, int64(3720)},
		{`carbon.toDateString(carbon.addMonths(carbon.addYears(carbon.fromUnix(0), 1), 2))`, "1971-03-01"},
		{`carbon.toDateTimeString(carbon.startOfDay(carbon.fromUnix(3720)))`, "1970-01-01 00:00:00"},
		{`carbon.toDateTimeString(carbon.endOfDay(carbon.fromUnix(3720)))`, "1970-01-01 23:59:59"},
		{`carbon.toIso8601String(carbon.fromUnix(0))`, "1970-01-01T00:00:00+00:00"},
		{`carbon.diffForHumans(carbon.fromUnix(0), carbon.fromUnix(86400))`, "1 day before"},
		{`carbon.isPast(carbon.fromUnix(0))`, true}, {`carbon.isFuture(carbon.now())`, false},
		{`carbon.isToday(carbon.now())`, true},
		{`arr.accessible({x:1})`, true}, {`arr.get({x:{y:1}}, "x.y")`, 1},
		{`arr.get({"x.y":3,x:{y:1}}, "x.y")`, 3}, {`arr.join(["a","b","c"], ", ", " and ")`, "a, b and c"},
		{`arr.first([1, 2])`, 1}, {`js.from(payload)`, jsWant}, {`js("ok")`, "'ok'"},
	}
	if strconv.IntSize == 64 {
		cases = append(cases, formatCase{`php.number_format(9007199254740993, 0, ".", "_")`, "9_007_199_254_740_993"})
	}
	for _, tt := range cases {
		t.Run(tt.source, func(t *testing.T) {
			got, err := s.EvalWithRecover(parse(t, tt.source))
			if err != nil || !reflect.DeepEqual(got.Unwrap(), tt.want) {
				t.Fatalf("got %#v (%v), want %#v", got.Unwrap(), err, tt.want)
			}
		})
	}
}

func TestFormatBridgeLimits(t *testing.T) {
	for _, tt := range []struct {
		name, source string
		limits       budget.Limits
		preOutput    int
	}{
		{"output headroom", `php.str_repeat("abc", 2)`, budget.Limits{MaxOutputBytes: 8}, 3},
		{"precision", `php.number_format(1, 4000000)`, budget.Limits{MaxWork: 64}, 0},
		{"sprintf width", `php.sprintf("%4000000s", "x")`, budget.Limits{MaxWork: 64}, 0},
		{"pad", `str.padLeft("x", 4000000, "猫")`, budget.Limits{MaxWork: 64}, 0},
		{"repeat", `str.repeat("x", 4000000)`, budget.Limits{MaxWork: 64}, 0},
		{"regex replacement", `str.replaceMatches("/x/", replacement, "xxx")`, budget.Limits{MaxWork: 64}, 0},
		{"split items", `php.preg_split("/,/", "a,b,c,d")`, budget.Limits{MaxExpansion: 3}, 0},
		{"pairs items", `number.pairs(4000000, 1)`, budget.Limits{MaxWork: 64}, 0},
		{"arr input", `arr.join(items, "-")`, budget.Limits{MaxExpansion: 16}, 0},
		{"json output", `php.json_encode("abcdef")`, budget.Limits{MaxOutputBytes: 7}, 0},
		{"js wrapper", `js.from([1, 2])`, budget.Limits{MaxOutputBytes: 16}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := budget.New(tt.limits)
			if err := b.ChargeOutput(tt.preOutput); err != nil {
				t.Fatal(err)
			}
			s := formattingScope(map[string]any{"items": make([]string, 100), "replacement": strings.Repeat("x", 100)}, b)
			_, err := s.EvalWithRecover(parse(t, tt.source))
			var lim *budget.Error
			if !errors.Is(err, goblade.ErrLimit) || !errors.As(err, &lim) {
				t.Fatalf("got %v, want typed ErrLimit", err)
			}
		})
	}
	b := budget.New(budget.Limits{MaxOutputBytes: 6})
	s := formattingScope(nil, b)
	x := parse(t, `php.str_repeat("ab", 3)`)
	if out, err := s.EvalWithRecover(x); out.Unwrap() != "ababab" || err != nil || b.RemainingOutput() != 6 {
		t.Fatalf("intermediate spent output: %v, %v, remaining %d", out.Unwrap(), err, b.RemainingOutput())
	}
	if out, err := s.Echo(x, false); out != "ababab" || err != nil || b.RemainingOutput() != 0 {
		t.Fatalf("echo did not spend output once: %q, %v, remaining %d", out, err, b.RemainingOutput())
	}
}

func TestFormatBridgeRejectsBeforeLargeAllocation(t *testing.T) {
	data := map[string]any{"large": strings.Repeat(" ", 2<<20), "items": make([]string, 200_000)}
	for _, source := range []string{
		`php.trim(large)`, `php.sprintf("%4000000s", "x")`, `str.random(4000000)`,
		`php.number_format(1, 4000000)`, `str.repeat("x", 4000000)`, `str.padBoth("x", 4000000)`,
		`arr.join(items, "")`, `js.from(large)`,
	} {
		t.Run(source, func(t *testing.T) {
			x := parse(t, source)
			ns := eval.DefaultNamespaces()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for range 4 {
				s := eval.NewScope(data, eval.Options{Budget: budget.New(budget.Limits{MaxWork: 64}), Namespaces: ns, Repanic: true})
				if _, err := s.EvalWithRecover(x); !errors.Is(err, goblade.ErrLimit) {
					t.Fatalf("got %v, want ErrLimit", err)
				}
			}
			runtime.ReadMemStats(&after)
			if n := after.TotalAlloc - before.TotalAlloc; n >= 512<<10 {
				t.Fatalf("allocated %d bytes before rejecting", n)
			}
		})
	}
}

func TestFormatBridgeTrustAndErrors(t *testing.T) {
	s := formattingScope(map[string]any{"trusted": goblade.TrustedHTML("<b>ok</b>")}, nil)
	for _, source := range []string{
		`str.markdown("**ok**")`, `str.inlineMarkdown("**ok**")`, `php.echo(trusted)`,
		`php.nl2br("a\nb")`, `php.htmlspecialchars("<b>")`, `js.from("<b>")`,
	} {
		x := parse(t, source)
		got, err := s.EvalWithRecover(x)
		if got.Kind() != value.KindString || err != nil {
			t.Fatalf("%s promoted text or failed: %#v, %v", source, got, err)
		}
	}
	x := parse(t, `str.markdown("**ok**")`)
	if out, err := s.Echo(x, false); out != "&lt;p&gt;&lt;strong&gt;ok&lt;/strong&gt;&lt;/p&gt;\n" || err != nil {
		t.Fatalf("unsafe Markdown echo: %q, %v", out, err)
	}
	for _, tt := range []struct {
		source string
		kind   error
	}{
		{`php.str_repeat("x")`, goblade.ErrType},
		{`str.lower(7)`, goblade.ErrType},
		{`php.str_repeat("x", -1)`, goblade.ErrRender},
		{`str.match("/[/", "x")`, goblade.ErrRender},
		{`php.strpos("x", "x", 100)`, goblade.ErrRender},
		{`php.noSuchHelper()`, goblade.ErrMissingKey},
	} {
		if _, err := s.EvalWithRecover(parse(t, tt.source)); !errors.Is(err, tt.kind) {
			t.Fatalf("%s: got %v, want %v", tt.source, err, tt.kind)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := eval.DefaultNamespaces()["str"]["random"](ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("helper ignored cancellation: %v", err)
	}
}

func TestFormatBridgeCoreDoesNotImportLaravel(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", ".", "./internal/...")
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for path := range strings.SplitSeq(string(out), "\n") {
		if path == "go.laravel.com" || strings.HasPrefix(path, "go.laravel.com/") {
			t.Errorf("framework dependency in core: %s", path)
		}
	}
}
