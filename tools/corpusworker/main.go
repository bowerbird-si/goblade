// Command corpusworker compiles, renders and measures one migrated Blade view.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/parser"
	"github.com/bowerbird-si/goblade/internal/span"
)

const (
	sourceLimit = lexer.DefaultMaxSourceBytes
	parseDepth  = 256
	outputLimit = 8 << 20
	workLimit   = 64 << 20

	exitError       = 1
	exitUsage       = 2
	exitPanic       = 3
	exitOutputLimit = 4
)

var tagName = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*$`)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func protect(stderr io.Writer, action func() int) (code int) {
	defer func() {
		if recover() != nil {
			fmt.Fprintln(stderr, "corpusworker: panicked")
			code = exitPanic
		}
	}()
	return action()
}

func run(args []string, out, diag io.Writer) int {
	return protect(diag, func() int {
		switch {
		case len(args) == 2 && args[0] == "compile":
			source, err := readView(os.DirFS(filepath.Dir(args[1])), filepath.Base(args[1]))
			if err == nil {
				err = compile(args[1], source)
			}
			return report(diag, err)
		case (len(args) == 3 || len(args) == 4) && (args[0] == "render" || args[0] == "measure"):
			var tag string
			if len(args) == 4 {
				tag = args[3]
			}
			view, err := openView(args[1], args[2], tag, args[0] == "measure")
			if err != nil {
				return report(diag, err)
			}
			defer view.root.Close()
			if args[0] == "measure" {
				return report(diag, json.NewEncoder(out).Encode(measure(view)))
			}
			html, err := view.render(workLimit)
			if err == nil {
				var n int
				n, err = io.WriteString(out, html)
				if err == nil && n != len(html) {
					err = io.ErrShortWrite
				}
			}
			return report(diag, err)
		default:
			fmt.Fprintln(diag, "usage: corpusworker compile FILE | (render|measure) ENTRY ROOT [TAG]")
			return exitUsage
		}
	})
}

func report(diag io.Writer, err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(diag, err)
	switch status(err) {
	case "panic":
		return exitPanic
	case "output_limit":
		return exitOutputLimit
	default:
		return exitError
	}
}

func status(err error) string {
	if err == nil {
		return "ok"
	}
	// The engine recovers panics at its public boundary. Match the diagnostic
	// message rather than the formatted error, which may quote template text.
	var blade *goblade.Error
	if errors.As(err, &blade) {
		switch {
		case errors.Is(err, goblade.ErrLimit):
			switch blade.Message {
			case "output bytes limit exceeded", "retained capture bytes limit exceeded":
				return "output_limit"
			case "work limit exceeded":
				return "work_limit"
			}
		case strings.HasSuffix(blade.Message, " panicked"):
			return "panic"
		}
	}
	return "error"
}

func readView(files fs.FS, name string) (string, error) {
	if !strings.HasSuffix(name, ".blade.html") {
		return "", fmt.Errorf("%q: expected a .blade.html file", name)
	}
	info, err := fs.Stat(files, name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q: not a regular file", name)
	}
	f, err := files.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, sourceLimit+1))
	if len(data) > sourceLimit {
		return "", &goblade.Error{Kind: goblade.ErrLimit, File: name, Message: "template source limit exceeded"}
	}
	return string(data), err
}

// Engine has no public compile-only entry point. Use the same parser and IR
// compiler as Engine.compile, with the default directive table and no host hooks.
func compile(name, source string) error {
	var positions span.SourceMap
	file := positions.Add(name, source)
	tree, ds := parser.Parse(file, source, nil, sourceLimit, parseDepth)
	if len(ds) == 0 {
		_, ds = ir.Compile(tree, ir.Settings{Source: source})
	}
	if len(ds) == 0 {
		return nil
	}
	d := ds[0]
	at := positions.Resolve(d.Span)
	kind := goblade.ErrSyntax
	if d.Limit {
		kind = goblade.ErrLimit
	}
	return &goblade.Error{
		Kind: kind, File: at.File, Line: at.Line, Col: at.Col,
		Message: d.Message, Snippet: at.Snippet, Help: d.Help,
	}
}

type view struct {
	name, source, tag string
	root              *os.Root
}

func openView(entry, dir, tag string, measuring bool) (view, error) {
	if tag != "" && (!tagName.MatchString(tag) || goblade.ValidateComponentName(tag) != nil) {
		return view{}, fmt.Errorf("invalid anonymous component tag %q", tag)
	}
	if tag != "" && !measuring {
		root, err := os.OpenRoot(dir)
		return view{tag: tag, root: root}, err
	}
	absEntry, err := filepath.Abs(entry)
	if err != nil {
		return view{}, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return view{}, err
	}
	rel, err := filepath.Rel(absDir, absEntry)
	if err != nil || !filepath.IsLocal(rel) {
		return view{}, fmt.Errorf("%q is outside view root %q", entry, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return view{}, err
	}
	source, err := readView(root.FS(), filepath.ToSlash(rel))
	if err != nil {
		root.Close()
		return view{}, err
	}
	return view{name: rel, source: source, tag: tag, root: root}, nil
}

func (v view) render(work int) (string, error) {
	engine := goblade.New(
		goblade.WithLoader(goblade.FSLoader(v.root.FS())),
		goblade.MaxSourceBytes(sourceLimit), goblade.MaxParseDepth(parseDepth),
		goblade.MaxOutputBytes(outputLimit), goblade.MaxWork(work),
		goblade.WithCache(0), goblade.WithClock(func() time.Time {
			// Match the pinned Laravel oracle.
			return time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
		}),
	)
	source := v.source
	if v.tag != "" {
		source = "<x-" + v.tag + " />"
	}
	return engine.RenderString(source, nil)
}

type telemetry struct {
	SourceBytes  int    `json:"source_bytes"`
	CompileNS    int64  `json:"compile_ns"`
	CompileUnits int    `json:"compile_work_units"`
	Compile      string `json:"compile_status"`
	RenderNS     *int64 `json:"render_ns,omitempty"`
	RenderUnits  *int   `json:"render_work_units,omitempty"`
	OutputBytes  *int   `json:"output_bytes,omitempty"`
	Render       string `json:"render_status"`
	Diagnostic   string `json:"diagnostic,omitempty"`
}

func measure(v view) telemetry {
	data := telemetry{SourceBytes: len(v.source), CompileUnits: len(v.source), Render: "not_attempted"}
	start := time.Now()
	err := compile(v.name, v.source)
	data.CompileNS = time.Since(start).Nanoseconds()
	data.Compile = status(err)
	if err != nil {
		data.Diagnostic = diagnostic(err)
		return data
	}
	start = time.Now()
	html, err := v.render(workLimit)
	elapsed := time.Since(start).Nanoseconds()
	data.RenderNS, data.Render = &elapsed, status(err)
	if err != nil {
		data.Diagnostic = diagnostic(err)
		return data
	}
	n := len(html)
	data.OutputBytes = &n
	if units, err := minimumWork(v.render, html, len(v.source), workLimit); err == nil {
		data.RenderUnits = &units
	} else {
		data.Render = status(err)
		data.Diagnostic = diagnostic(err)
	}
	return data
}

func diagnostic(err error) string {
	msg := err.Error()
	// Do not let a large source snippet dominate the JSON report.
	return msg[:min(len(msg), 2048)]
}

// A positive MaxWork fails before the first unaffordable charge. Replaying a
// successful render with different ceilings measures the actual meter rather
// than treating time or AST size as work. The initial render warms shared
// descriptors. Each probe recompiles sources and starts a fresh render budget.
func minimumWork(render func(int) (string, error), want string, sourceBytes, ceiling int) (int, error) {
	fits := func(limit int) (bool, error) {
		got, err := render(limit)
		switch {
		case status(err) == "work_limit":
			return false, nil
		case err != nil:
			return false, err
		case got != want:
			return false, errors.New("render bytes changed during work measurement")
		default:
			return true, nil
		}
	}
	// Start close to the source-byte cost. Grow the search range only as
	// needed for includes, loops or other work not predicted by entry size.
	lo, hi := 1, min(ceiling, max(1, sourceBytes))
	for hi < ceiling {
		ok, err := fits(hi)
		if err != nil {
			return 0, err
		}
		if ok {
			break
		}
		lo = hi + 1
		hi = min(ceiling, hi*2)
	}
	for lo < hi {
		mid := lo + (hi-lo)/2
		ok, err := fits(mid)
		if err != nil {
			return 0, err
		}
		if ok {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	ok, err := fits(lo)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errors.New("render no longer fits the measured work budget")
	}
	return lo, nil
}
