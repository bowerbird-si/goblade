package codegen

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/ast"
	"github.com/bowerbird-si/goblade/internal/eval"
	"github.com/bowerbird-si/goblade/internal/ir"
	"github.com/bowerbird-si/goblade/internal/parser"
	"github.com/bowerbird-si/goblade/internal/rootfs"
	"github.com/bowerbird-si/goblade/internal/span"
)

// ErrStale reports that a check-only build would change the output.
var ErrStale = errors.New("generated catalog is stale; rerun goblade build")

type view struct {
	key, file, original, text, grammar, fingerprint string
	tree                                            *ast.Template
	program                                         *ir.Program
	diagnostic                                      *ast.Diagnostic
	anchors                                         []span.Anchor
	dependencies                                    []string
}

func keys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func relative(dir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// Build generates a deterministic catalog, or verifies it without writing.
func Build(ctx context.Context, c Config) (err error) {
	c.defaults()
	if c.Views == "" || c.Out == "" || c.MaxSourceBytes < 0 || c.MaxParseDepth < 0 {
		return fmt.Errorf("invalid build paths or limits")
	}
	c.Tags = slices.DeleteFunc(slices.Clone(c.Tags), func(s string) bool { return s == "" })
	slices.Sort(c.Tags)
	c.Tags = slices.Compact(c.Tags)
	dir, err := filepath.Abs(c.Dir)
	if err != nil {
		return err
	}
	c.Dir = dir
	outPath := relative(dir, c.Out)
	abs, err := filepath.Abs(outPath)
	if err != nil {
		return err
	}
	if c.Package == "" {
		c.Package = filepath.Base(outPath)
	}
	if !token.IsIdentifier(c.Package) || c.Package == "_" {
		return fmt.Errorf("invalid Go package name %q; specify --pkg", c.Package)
	}
	var raw []byte
	if c.ConfigFile != "" {
		raw, err = os.ReadFile(relative(dir, c.ConfigFile))
		if err != nil {
			return err
		}
	}
	rules, err := readRules(raw)
	if err != nil {
		return err
	}
	src, _, err := rootfs.Open(relative(dir, c.Views), false)
	if err != nil {
		return err
	}
	defer src.Close()
	views, err := scanViews(src, c.MaxSourceBytes)
	if err != nil {
		return err
	}
	for _, prep := range append(slices.Clone(rules.PrependViews), c.PrependViews...) {
		if prep == "" {
			continue
		}
		pRoot, _, err := rootfs.Open(relative(dir, prep), false)
		if err != nil {
			return err
		}
		overrides, scanErr := scanViews(pRoot, c.MaxSourceBytes)
		pRoot.Close()
		if scanErr != nil {
			return scanErr
		}
		maps.Copy(views, overrides)
	}
	out, _, err := rootfs.Open(outPath, !c.Check)
	if c.Check && errors.Is(err, fs.ErrNotExist) {
		return ErrStale
	}
	if err != nil {
		return err
	}
	defer out.Close()
	if !c.Check {
		if err := lockOutput(out); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, out.Remove(outputLock)) }()
	}
	old, oldRaw, err := readManifest(out)
	if err != nil {
		return fmt.Errorf("%w; build into a fresh --out directory", err)
	}
	names := keys(views)
	// Give actionable ownership errors before discovery attempts to compile
	// unowned Go files with a generated-looking name or header.
	for _, key := range names {
		if _, err := ownedTarget(out, old, fileName(key)); err != nil {
			return err
		}
	}
	if _, err := ownedTarget(out, old, registryName); err != nil {
		return err
	}
	m, err := loadModels(ctx, c, &rules, out, abs, old, names)
	if err != nil {
		return err
	}
	table := rules.grammar()
	conds := map[string]bool{}
	for _, cond := range rules.Conditions {
		conds[cond] = true
		conds["else"+cond] = true
		conds["unless"+cond] = true
	}
	for _, key := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := views[key]
		v.text, v.anchors, err = rules.transform(v.original, c.MaxSourceBytes)
		if err != nil {
			return fmt.Errorf("%s: %w", v.file, err)
		}
		v.grammar = table.GrammarKey(v.text)
		tree, ds := parser.Parse(1, v.text, table, c.MaxSourceBytes, c.MaxParseDepth)
		if len(ds) == 0 {
			v.tree = tree
			v.program, ds = ir.Compile(tree, ir.Settings{Source: v.text, Custom: func(n string) (bool, bool) {
				_, d := rules.Directives[n]
				_, r := rules.Regions[n]
				return d || r, r
			}, Condition: func(n string) bool { return conds[n] }})
		}
		if len(ds) > 0 {
			d := ds[0]
			v.diagnostic = &d
			if !rules.AllowInvalid {
				var sm span.SourceMap
				sm.AddMapped(v.file, v.original, v.anchors)
				loc := sm.Resolve(d.Span)
				return fmt.Errorf("%s:%d:%d: %s\n%s", loc.File, loc.Line, loc.Col, d.Message, loc.Snippet)
			}
			continue
		}
		v.dependencies = dependencies(v.program, rules.Components)
	}
	cfgHash := sum(raw)
	// NULs in source or configuration can't alias adjacent fingerprint fields.
	prefix, _ := json.Marshal([]any{"goblade-build", goblade.CompiledSchema, c.Package, c.GOOS, c.GOARCH, c.Tags, c.MaxSourceBytes, c.MaxParseDepth, cfgHash, m.signature()})
	hashes := make(map[string][32]byte, len(views))
	for key, v := range views {
		hashes[key] = sha256.Sum256([]byte(v.original))
	}
	for _, key := range names {
		h := sha256.New()
		h.Write(prefix)
		h.Write([]byte{0})
		h.Write([]byte(key))
		for _, dep := range closure(key, views) {
			h.Write([]byte{0})
			h.Write([]byte(dep))
			h.Write([]byte{0})
			if sha, ok := hashes[dep]; ok {
				h.Write(sha[:])
			}
		}
		views[key].fingerprint = fmt.Sprintf("%x", h.Sum(nil))
	}
	want := manifest{Schema: goblade.CompiledSchema, Package: c.Package, GOOS: c.GOOS, GOARCH: c.GOARCH, Tags: c.Tags, Config: cfgHash, Files: map[string]fileRecord{}}
	files := map[string][]byte{}
	for _, key := range names {
		v := views[key]
		file := fileName(key)
		if _, ok := files[file]; ok {
			return fmt.Errorf("generated filename collision for %s", key)
		}
		files[file], err = generate(c, v, m, rules)
		if err != nil {
			return fmt.Errorf("generate %s: %w", key, err)
		}
		want.Files[file] = fileRecord{View: key, Hash: sum(files[file]), Fingerprint: v.fingerprint}
	}
	files[registryName], err = registry(c.Package, names)
	if err != nil {
		return err
	}
	want.Files[registryName] = fileRecord{Hash: sum(files[registryName])}
	if err := ctx.Err(); err != nil {
		return err
	}
	return publish(out, c, old, oldRaw, want, files)
}

func closure(root string, views map[string]*view) []string {
	seen := map[string]bool{}
	queue := []string{root}
	for len(queue) > 0 {
		n := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		if v := views[n]; v != nil {
			queue = append(queue, v.dependencies...)
		}
	}
	return keys(seen)
}

func dependencies(program *ir.Program, components map[string]string) []string {
	out := map[string]bool{}
	var scan func(*ast.Expr, bool)
	scan = func(x *ast.Expr, allowList bool) {
		for x != nil && x.Kind == ast.Group {
			x = x.X
		}
		if x == nil {
			return
		}
		if s, ok := eval.LiteralString(x); ok {
			if !strings.HasPrefix(s, "raw|") && goblade.ValidateViewName(s) == nil {
				out[s] = true
			}
			return
		}
		if allowList && x.Kind == ast.List {
			for _, a := range x.Args {
				scan(a, true)
			}
		}
	}
	program.Blocks(func(ops []ir.Op) bool {
		for _, op := range ops {
			if op.Kind == ir.Component && op.Name != "dynamic-component" {
				for _, candidate := range ir.ComponentViews(op.Name) {
					out[candidate] = true
				}
				if k := components[op.Name]; k != "" {
					out[k] = true
				}
			}
			if op.Kind != ir.Directive {
				continue
			}
			switch op.Name {
			case "extends", "extendsfirst", "include", "includeif", "includeisolated", "includefirst", "each", "component", "componentfirst":
				if len(op.Args) > 0 {
					scan(op.Args[0], true)
				}
				if op.Name == "each" && len(op.Args) == 4 {
					scan(op.Args[3], false)
				}
			case "includewhen", "includeunless":
				if len(op.Args) > 1 {
					scan(op.Args[1], true)
				}
			}
		}
		return true
	})
	return keys(out)
}
