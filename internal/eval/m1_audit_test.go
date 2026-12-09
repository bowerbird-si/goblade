//go:build !goblade_no_format

package eval_test

import (
	"errors"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"github.com/bowerbird-si/laravel-go-format/php"
)

func TestStringDoublingUsesDefaultOutputCeiling(t *testing.T) {
	b := budget.New(budget.Limits{})
	s := formattingScope(nil, b)
	src := `s := "x"; for i := 0; i < 24; i++ { s = s + s }`
	err := s.Exec(statements(t, src))
	var lim *budget.Error
	if !errors.Is(err, goblade.ErrLimit) || !errors.As(err, &lim) || lim.Resource != "output bytes" {
		t.Fatalf("got %v, want output ErrLimit", err)
	}
	size := budget.DefaultLimits().MaxOutputBytes
	want(t, s, "len(s)", size)
	if b.RemainingOutput() != size || b.RemainingWork() >= budget.DefaultMaxWork {
		t.Fatalf("intermediate concatenation spent output or failed to charge default work: output=%d work=%d", b.RemainingOutput(), b.RemainingWork())
	}
}

type evilInt int
type evilUint uint
type evilFloat float64
type evilBool bool
type evilString string
type evilBytes []byte

func (evilInt) AsPhpValue() php.PhpValue    { panic("application int hook") }
func (evilUint) AsPhpValue() php.PhpValue   { panic("application uint hook") }
func (evilFloat) AsPhpValue() php.PhpValue  { panic("application float hook") }
func (evilBool) AsPhpValue() php.PhpValue   { panic("application bool hook") }
func (evilString) AsPhpValue() php.PhpValue { panic("application string hook") }
func (evilBytes) AsPhpValue() php.PhpValue  { panic("application bytes hook") }

func TestFormattingDoesNotCallNamedScalarHooks(t *testing.T) {
	s := formattingScope(map[string]any{
		"n": evilInt(1234), "flags": evilInt(php.ENT_QUOTES), "u": evilUint(7),
		"f": evilFloat(1.5), "b": evilBool(false), "strval": evilString("text"),
		"bytes": evilBytes("bytes"),
	}, nil)
	for _, tc := range []struct {
		src  string
		want any
	}{
		{`php.intval(n)`, int64(1234)},
		{`php.number_format(n, 2)`, "1,234.00"},
		{`php.htmlspecialchars("<'&amp;>", flags, nil, b)`, "&lt;&#039;&amp;&gt;"},
		{`php.intval(u)`, int64(7)},
		{`php.floatval(f)`, 1.5},
		{`php.boolval(b)`, false},
		{`php.strval(strval)`, "text"},
		{`php.strval(bytes)`, "bytes"},
		{`php.sprintf("%d %s", n, strval)`, "1234 text"},
		{`php.json_encode({x:n})`, `{"x":1234}`},
	} {
		want(t, s, tc.src, tc.want)
	}
}

func TestAttributeBagMethodsAreExplicitAndMetered(t *testing.T) {
	bag, err := goblade.NewAttributeBag(
		goblade.Attribute{Name: "id", Value: strings.Repeat("&", 128)},
		goblade.Attribute{Name: "nested", Value: goblade.Attributes{{Name: "null", Value: nil}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	// Render only a scalar bag for the size/work tests.
	renderable, err := goblade.NewAttributeBag(goblade.Attribute{Name: "id", Value: strings.Repeat("&", 128)})
	if err != nil {
		t.Fatal(err)
	}
	for i, receiver := range []any{bag, &bag} {
		s := formattingScope(map[string]any{"bag": receiver}, nil)
		for _, method := range []string{"String()", "MarshalJSON()", "GobladeAttributeLen()", "GobladeAttributeAt(0)"} {
			fails(t, s, "bag."+method, goblade.ErrMissingKey)
		}
		want(t, s, `bag.Get("id")`, strings.Repeat("&", 128))
		want(t, s, `bag.Has("nested.null")`, true)
		want(t, s, `bag.HasAny("missing", "id")`, true)
		want(t, s, `bag.Missing("missing", "id")`, true)

		r := []any{renderable, &renderable}[i]
		for _, limits := range []budget.Limits{{MaxOutputBytes: 64}, {MaxWork: 64}} {
			s := formattingScope(map[string]any{"bag": r}, budget.New(limits))
			fails(t, s, "bag.HTML()", goblade.ErrLimit)
			fails(t, s, "bag.RenderHTML()", goblade.ErrLimit)
			fails(t, s, "bag.IsEmpty()", goblade.ErrLimit)
		}
		want(t, formattingScope(map[string]any{"bag": r}, nil), "bag.HTML()", renderable.HTML())
	}
	want(t, formattingScope(map[string]any{"bag": (*goblade.AttributeBag)(nil)}, nil), "bag?.HTML() ?? 'none'", "none")
}

func TestPHPReplaceChargesEmptyNeedles(t *testing.T) {
	input := map[string]any{"needles": make([]string, 128), "subjects": make([]string, 128)}
	for _, fn := range []string{"php.str_replace", "php.str_ireplace"} {
		s := formattingScope(input, budget.New(budget.Limits{MaxWork: 4096}))
		// All input projection fits, as does a single subject's replacement.
		want(t, s, fn+`(needles, "", "unchanged")`, "unchanged")
		s = formattingScope(input, budget.New(budget.Limits{MaxWork: 4096}))
		fails(t, s, fn+`(needles, "", subjects)`, goblade.ErrLimit)
		want(t, formattingScope(input, nil), "len("+fn+`(needles, "", subjects))`, 128)
	}
}

func TestFormattingActualMarkdownAndRegexGrowth(t *testing.T) {
	paragraph := strings.Repeat("ordinary prose ", 4096/15+1)[:4096]
	large := paragraph + strings.Repeat("x", (64<<10)-len(paragraph))
	s := formattingScope(map[string]any{"input": paragraph, "large": large, "subject": strings.Repeat("a", 16<<10)}, nil)
	want(t, s, "str.markdown(input)", "<p>"+paragraph+"</p>\n")
	want(t, s, "str.markdown(large)", "<p>"+large+"</p>\n")
	want(t, s, "str.inlineMarkdown(input)", paragraph+"\n")
	want(t, s, `str.matchAll("/z/", subject)`, []string{})

	refs := strings.Repeat("[x] ", 2048) + "\n\n[x]: https://example.test/" + strings.Repeat("a", 8192)
	for _, fn := range []string{"str.markdown", "str.inlineMarkdown"} {
		fails(t, formattingScope(map[string]any{"md": refs}, nil), fn+"(md)", goblade.ErrLimit)
		fails(t, formattingScope(nil, budget.New(budget.Limits{MaxOutputBytes: 6})), fn+`("&&")`, goblade.ErrLimit)
	}
	fails(t, formattingScope(nil, budget.New(budget.Limits{MaxExpansion: 2})), `str.matchAll("/a/", "aaa")`, goblade.ErrLimit)
}

func TestJSONBridgeWithMaxIntDataDepth(t *testing.T) {
	s := formattingScope(nil, budget.New(budget.Limits{MaxDataDepth: math.MaxInt}))
	want(t, s, `php.json_encode({a:[1]})`, `{"a":[1]}`)
	want(t, s, `js.from([1])`, `JSON.parse('[1]')`)
}

func TestAggregateSelectionAndConstantRejectionDoNotCopy(t *testing.T) {
	type largeArray [1 << 20]byte
	type largeStruct struct {
		Blob largeArray
	}
	host := new(struct {
		Array  largeArray
		Struct largeStruct
	})
	host.Array[0], host.Struct.Blob[0] = 4, 7
	s := formattingScope(map[string]any{
		"host":       host,
		"withArray":  func(largeArray) bool { return true },
		"withStruct": func(largeStruct) bool { return true },
	}, nil)
	for _, tc := range []struct {
		src  string
		want any
	}{
		{"len(host.Array)", 1 << 20},
		{"host.Array[0]", byte(4)},
		{"host.Struct.Blob[0]", byte(7)},
		{"withArray(0)", nil},
		{"withStruct(0)", nil},
	} {
		t.Run(tc.src, func(t *testing.T) {
			x := parse(t, tc.src)
			check := func() {
				got, err := s.EvalWithRecover(x)
				if tc.want == nil {
					if !errors.Is(err, goblade.ErrType) {
						t.Fatalf("got %v, want constant-fitting type error", err)
					}
				} else if err != nil || got.Unwrap() != tc.want {
					t.Fatalf("got %v, %v, want %v", got.Unwrap(), err, tc.want)
				}
			}
			check() // warm reflection descriptors
			const trials = 32
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for range trials {
				check()
			}
			runtime.ReadMemStats(&after)
			if bytes := (after.TotalAlloc - before.TotalAlloc) / trials; bytes > 16<<10 {
				t.Fatalf("allocated %d bytes per evaluation of a 1 MiB aggregate", bytes)
			}
		})
	}
}

func TestAggregateAssignmentSnapshotsValue(t *testing.T) {
	type row struct{ N int }
	type holder struct {
		Row  row
		Rows []row
		Arr  [2]int
	}
	h := &holder{Row: row{N: 1}, Rows: []row{{N: 10}}, Arr: [2]int{3, 4}}
	mutate := func() int {
		h.Row.N = 2
		h.Rows[0].N = 20
		h.Arr[0] = 99
		return 0
	}
	readRow := func(r row) int { return r.N }
	readArr := func(a [2]int) int { return a[0] }

	s := formattingScope(map[string]any{
		"h":       h,
		"mutate":  mutate,
		"readRow": readRow,
		"readArr": readArr,
	}, nil)
	steps := statements(t, `
		saved := h.Row
		savedArr := h.Arr
		fromRange := 0
		for _, item := range h.Rows {
			_ = mutate()
			fromRange = readRow(item)
		}
		gotRow := readRow(saved)
		gotArr := readArr(savedArr)
	`)
	if err := s.Exec(steps); err != nil {
		t.Fatalf("exec failed: %v", err)
	}
	for name, want := range map[string]int{"gotRow": 1, "gotArr": 3, "fromRange": 10} {
		got, ok := s.Lookup(name)
		if !ok || got.Unwrap() != want {
			t.Fatalf("%s = %v (%t), want %d", name, got.Unwrap(), ok, want)
		}
	}

	// Assigning a large addressable aggregate under a tight output limit fails
	// before copying the aggregate onto the heap.
	type bigHost struct{ Big [1 << 20]byte }
	bh := &bigHost{}
	tight := formattingScope(map[string]any{"bh": bh}, budget.New(budget.Limits{MaxOutputBytes: 1024}))
	bigSteps := statements(t, `copied := bh.Big`)
	if err := tight.Exec(bigSteps); !errors.Is(err, goblade.ErrLimit) {
		t.Fatalf("oversized snapshot err = %v, want ErrLimit", err)
	}
}
