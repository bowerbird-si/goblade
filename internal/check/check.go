// Package check analyzes Goblade sources without executing templates or host callbacks.
package check

import (
	"context"
	"fmt"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/parser"
	"github.com/bowerbird-si/goblade/internal/span"
)

// Outcome describes what static analysis could establish for a site.
type Outcome string

const (
	OutcomeValid   Outcome = "valid"   // The checked shape and types are consistent.
	OutcomeInvalid Outcome = "invalid" // A static error or unsafe output is known.
	OutcomeDynamic Outcome = "dynamic" // A runtime value or registration is needed.
)

// Policy controls reporting and exit status for dynamic sites.
type Policy string

const (
	PolicyWarn   Policy = "warn"   // Report dynamic sites without failing.
	PolicyStrict Policy = "strict" // Report dynamic sites and fail.
	PolicyIgnore Policy = "ignore" // Suppress dynamic diagnostics.
)

// Config supplies sources and optional host types. For a filesystem-only check,
// use Config{Views: "resources/blade"}. Check never executes application code.
type Config struct {
	Dir            string                           // Go package loading directory and base for relative Views.
	Views          string                           // View directory, or empty when Sources is supplied.
	PrependViews   []string                         // Optional prepended view directories; the last entry has highest precedence.
	Sources        map[string]string                // In-memory sources keyed by logical view name.
	Packages       []string                         // Go package patterns. Nil disables discovery.
	ViewTypes      map[string]types.Type            // Per-view struct, pointer to struct or string-keyed map.
	Bindings       map[string]map[string]types.Type // Explicit per-view bindings override discovered types.
	Globals        map[string]types.Type            // Shared bindings visible to all views.
	Directives     map[string]string                // Custom opener to closing marker, or "" for inline.
	Components     map[string]string                // Registered component name to view key, or "" for an opaque factory.
	Laravel        bool                             // Enable the Laravel adapter's static helper surface.
	Policy         Policy                           // Zero means PolicyWarn.
	MaxSourceBytes int                              // Zero uses the renderer's default source limit.
	MaxParseDepth  int                              // Zero uses the renderer's default parse limit.
}

// Diagnostic locates a check in a half-open byte range and one-based source coordinates.
type Diagnostic struct {
	Outcome Outcome `json:"outcome"`
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Help    string  `json:"help,omitempty"`
	View    string  `json:"view,omitempty"`
	File    string  `json:"file"`
	Line    int     `json:"line"`
	Column  int     `json:"column"`
	Start   int     `json:"start"`
	End     int     `json:"end"`
}

// Result reports all checked sites (including valid sites) and the worst outcome.
type Result struct {
	Outcome     Outcome      `json:"outcome"`
	Failed      bool         `json:"failed"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

type source struct {
	key, file, text      string
	lines, continuations []int
	tree                 *ast.Template
	html                 htmlPlan
	components           bool
	overflow             bool
}

func (s *source) index() {
	s.lines = []int{0}
	for i := 0; i < len(s.text); {
		switch s.text[i] {
		case '\r':
			if i+1 < len(s.text) && s.text[i+1] == '\n' {
				i++
			}
			fallthrough
		case '\n':
			s.lines = append(s.lines, i+1)
			i++
		default:
			_, n := utf8.DecodeRuneInString(s.text[i:])
			for j := 1; j < n; j++ {
				s.continuations = append(s.continuations, i+j)
			}
			i += n
		}
	}
}

type analyzer struct {
	codegen         *Discovery
	cfg             Config
	result          Result
	sources         map[string]*source
	discovered      map[string][]*scope
	shared          map[string]types.Type
	sharedConflict  map[string]bool
	active, reached map[string]bool
	seen            map[Diagnostic]bool
	visits          map[string]int
	contexts        map[string][]viewContext
	issues          uint64
}

func rank(o Outcome) int {
	switch o {
	case OutcomeInvalid:
		return 2
	case OutcomeDynamic:
		return 1
	}
	return 0
}

func (a *analyzer) add(s *source, at span.Span, o Outcome, code, message, help string) {
	line := sort.SearchInts(s.lines, at.Start+1) - 1
	col := 1
	if line >= 0 {
		start := s.lines[line]
		col = 1 + at.Start - start - (sort.SearchInts(s.continuations, at.Start) - sort.SearchInts(s.continuations, start))
	}
	d := Diagnostic{o, code, message, help, s.key, s.file, max(1, line+1), col, at.Start, at.End}
	a.record(d)
}

func (a *analyzer) record(d Diagnostic) {
	o := d.Outcome
	if o != OutcomeValid {
		a.issues++
	}
	if rank(o) > rank(a.result.Outcome) {
		a.result.Outcome = o
	}
	if o == OutcomeDynamic && a.cfg.Policy == PolicyIgnore {
		return
	}
	if !a.seen[d] {
		a.seen[d] = true
		a.result.Diagnostics = append(a.result.Diagnostics, d)
	}
}

// Check analyzes the configured views. An error means the check could not run,
// such as when a Go package cannot be loaded or a view directory is unreadable.
func Check(ctx context.Context, cfg Config) (Result, error) {
	if cfg.Policy == "" {
		cfg.Policy = PolicyWarn
	}
	if cfg.Policy != PolicyWarn && cfg.Policy != PolicyStrict && cfg.Policy != PolicyIgnore {
		return Result{}, fmt.Errorf("unknown check policy %q", cfg.Policy)
	}
	if cfg.MaxSourceBytes < 0 || cfg.MaxParseDepth < 0 {
		return Result{}, fmt.Errorf("check limits cannot be negative")
	}
	if cfg.MaxSourceBytes == 0 {
		cfg.MaxSourceBytes = lexer.DefaultMaxSourceBytes
	}
	if cfg.MaxParseDepth == 0 {
		cfg.MaxParseDepth = 256
	}
	a := analyzer{cfg: cfg, result: Result{Outcome: OutcomeValid, Diagnostics: []Diagnostic{}}, sources: map[string]*source{},
		discovered: map[string][]*scope{}, active: map[string]bool{}, reached: map[string]bool{}, seen: map[Diagnostic]bool{}, visits: map[string]int{}, contexts: map[string][]viewContext{}}
	if err := a.read(ctx); err != nil {
		return Result{}, err
	}
	if len(cfg.Packages) > 0 {
		if err := a.discover(ctx); err != nil {
			return Result{}, err
		}
	}
	table := &lexer.Table{}
	custom := map[string]bool{}
	for name, end := range a.cfg.Directives {
		name = strings.ToLower(name)
		custom[name] = true
		if end == "" {
			table.RegisterDirective(name, true)
		} else {
			table.RegisterBlock(name, end, true)
		}
	}
	incoming := map[string]bool{}
	keys := slices.Sorted(maps.Keys(a.sources))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		s := a.sources[key]
		name := key
		if _, local, ok := strings.Cut(key, "::"); ok {
			name = local
		}
		s.components = s.components || strings.HasPrefix(name, "components.")
		s.index()
		if s.overflow || len(s.text) > cfg.MaxSourceBytes {
			a.add(s, span.Span{}, OutcomeInvalid, "source-limit", "template exceeds maximum source bytes", "")
			continue
		}
		t, ds := parser.Parse(1, s.text, table, cfg.MaxSourceBytes, cfg.MaxParseDepth)
		if len(ds) == 0 {
			_, ds = ir.Compile(t, ir.Settings{Source: s.text, Custom: func(name string) (bool, bool) { return custom[name], false }})
		}
		if len(ds) > 0 {
			for _, d := range ds {
				code := "syntax"
				if d.Limit {
					code = "parse-limit"
				}
				a.add(s, d.Span, OutcomeInvalid, code, d.Message, d.Help)
			}
			continue
		}
		s.tree = t
		stripped, cmap, _ := lexer.StripComments(1, s.text, lexer.TemplateMode, cfg.MaxSourceBytes)
		s.html = planHTML(stripped, cmap, t.Nodes)
		a.collectReferences(t.Nodes, incoming)
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		for _, data := range a.discovered[key] {
			a.view(key, a.globals(), data, nil, htmlContext{})
		}
		if len(a.discovered[key]) == 0 && (!incoming[key] || cfg.ViewTypes[key] != nil || cfg.Bindings[key] != nil) {
			a.view(key, a.globals(), nil, nil, htmlContext{})
		}
	}
	for _, key := range keys {
		if !a.reached[key] {
			a.view(key, a.globals(), nil, nil, htmlContext{})
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	sort.SliceStable(a.result.Diagnostics, func(i, j int) bool {
		x, y := a.result.Diagnostics[i], a.result.Diagnostics[j]
		if x.File != y.File {
			return x.File < y.File
		}
		if x.Start != y.Start {
			return x.Start < y.Start
		}
		if x.End != y.End {
			return x.End < y.End
		}
		if x.Outcome != y.Outcome {
			return rank(x.Outcome) > rank(y.Outcome)
		}
		if x.Code != y.Code {
			return x.Code < y.Code
		}
		return x.Message < y.Message
	})
	a.result.Failed = a.result.Outcome == OutcomeInvalid || cfg.Policy == PolicyStrict && a.result.Outcome == OutcomeDynamic
	return a.result, nil
}

func (a *analyzer) read(ctx context.Context) error {
	for key, body := range a.cfg.Sources {
		if !lexer.ValidViewName(key) {
			return fmt.Errorf("invalid source view name %q", key)
		}
		s := &source{key: key, file: key, text: body}
		if len(body) > a.cfg.MaxSourceBytes {
			s.text = ""
			s.overflow = true
		}
		a.sources[key] = s
	}
	if a.cfg.Views == "" && len(a.cfg.PrependViews) == 0 {
		return nil
	}
	roots := make([]string, 0, 1+len(a.cfg.PrependViews))
	if a.cfg.Views != "" {
		roots = append(roots, a.cfg.Views)
	}
	for _, p := range a.cfg.PrependViews {
		if p != "" {
			roots = append(roots, p)
		}
	}
	for _, viewRoot := range roots {
		if err := a.readViewRoot(ctx, viewRoot); err != nil {
			return err
		}
	}
	return nil
}

func (a *analyzer) readViewRoot(ctx context.Context, viewRoot string) error {
	dir := viewRoot
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(a.cfg.Dir, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	files := root.FS()
	seenInRoot := map[string]bool{}
	var walk func(string, []fs.FileInfo) error
	walk = func(dir string, ancestors []fs.FileInfo) error {
		info, err := root.Stat(filepath.FromSlash(dir))
		if err != nil {
			return err
		}
		for _, ancestor := range ancestors {
			if os.SameFile(info, ancestor) {
				a.record(Diagnostic{Outcome: OutcomeDynamic, Code: "view-directory-cycle",
					File: filepath.Join(viewRoot, filepath.FromSlash(dir)), Line: 1, Column: 1,
					Message: "skipping recursive view directory symlink"})
				return nil
			}
		}
		entries, err := fs.ReadDir(files, dir)
		if err != nil {
			return err
		}
		ancestors = append(ancestors, info)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			filename := path.Join(dir, entry.Name())
			mode := entry.Type()
			if mode&fs.ModeSymlink != 0 {
				stat, err := root.Stat(filepath.FromSlash(filename))
				if err != nil {
					return fmt.Errorf("resolve view symlink %s: %w", filename, err)
				}
				mode = stat.Mode()
			}
			if mode.IsDir() {
				if err := walk(filename, ancestors); err != nil {
					return err
				}
			} else if mode.IsRegular() && strings.HasSuffix(filename, ".blade.html") {
				if err := a.readSource(root, viewRoot, filename, seenInRoot); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(".", nil)
}

func (a *analyzer) readSource(root *os.Root, viewRoot, filename string, seenInRoot map[string]bool) error {
	name := strings.TrimSuffix(filename, ".blade.html")
	key := strings.ReplaceAll(name, "/", ".")
	if _, ok := a.sources[key]; !ok && strings.Contains(name, ".") {
		return fmt.Errorf("%s is not a logical view path", filename)
	}
	if rest, found := strings.CutPrefix(name, "vendor/"); found {
		if ns, local, ok := strings.Cut(rest, "/"); ok {
			key = ns + "::" + strings.ReplaceAll(local, "/", ".")
		}
	}
	if !lexer.ValidViewName(key) {
		return fmt.Errorf("invalid logical view path %q", filename)
	}
	if seenInRoot[key] {
		return fmt.Errorf("duplicate source for view %q", key)
	}
	seenInRoot[key] = true
	s := &source{key: key, file: filepath.Join(viewRoot, filepath.FromSlash(path.Clean(filename)))}
	a.sources[key] = s
	f, err := root.Open(filepath.FromSlash(filename))
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular view file", filename)
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(min(a.cfg.MaxSourceBytes, math.MaxInt-1))+1))
	if err != nil {
		return err
	}
	if len(b) > a.cfg.MaxSourceBytes {
		s.overflow = true
	} else {
		s.text = string(b)
	}
	return nil
}
