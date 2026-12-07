package codegen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bowerbird-si/goblade/internal/check"
	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/packages"
)

const importCore = "github.com/bowerbird-si/goblade"

type models struct {
	discovery check.Discovery
	outPath   string
	unsafe    map[string]bool
	bindings  map[string]map[string]types.Type
}

func importPath(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if raw, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil {
			m := modfile.ModulePath(raw)
			if rel, err := filepath.Rel(d, dir); err == nil && rel != "." {
				return m + "/" + filepath.ToSlash(rel)
			}
			return m
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

func loadModels(ctx context.Context, c Config, r *buildRules, out *os.Root, abs string, old manifest, views []string) (models, error) {
	m := models{outPath: importPath(abs), unsafe: map[string]bool{}}
	patterns := slices.Clone(c.Packages)
	for _, bindings := range r.Models {
		for _, model := range bindings {
			pkg, name, ok := splitType(model)
			if !ok || name == "" {
				return m, fmt.Errorf("invalid model %q (want import/path.Type)", model)
			}
			if !slices.Contains(patterns, pkg) {
				patterns = append(patterns, pkg)
			}
		}
	}
	if len(patterns) == 0 {
		return m, nil
	}
	slices.Sort(patterns)
	overlay := map[string][]byte{}
	if out != nil {
		dir, err := fs.ReadDir(out.FS(), ".")
		if err != nil {
			return m, err
		}
		for _, entry := range dir {
			name := entry.Name()
			if _, owned := old.Files[name]; !owned || !entry.Type().IsRegular() {
				continue
			}
			owned, err := generated(out, name)
			if err != nil {
				return m, err
			}
			if !owned {
				continue
			}
			pkg := c.Package
			if old.Package != "" {
				pkg = old.Package
			}
			stub := "package " + pkg + "\n"
			if name == registryName {
				stub = registryStub(pkg)
			}
			overlay[filepath.Join(abs, name)] = []byte(stub)
		}
	}
	if m.outPath != "" {
		path := filepath.Join(abs, registryName)
		if _, ok := overlay[path]; !ok {
			// A conventional registry can be imported from application source
			// even on the first build. Do not mask a handwritten collision.
			if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
				overlay[path] = []byte(registryStub(c.Package))
			}
		}
	}
	env := slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "GOOS=") || strings.HasPrefix(s, "GOARCH=") })
	cfg := &packages.Config{Context: ctx, Dir: c.Dir, Env: append(env, "GOOS="+c.GOOS, "GOARCH="+c.GOARCH),
		Mode:    packages.NeedName | packages.NeedFiles | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedSyntax | packages.NeedImports | packages.NeedDeps,
		Overlay: overlay}
	if len(c.Tags) > 0 {
		cfg.BuildFlags = []string{"-tags=" + strings.Join(c.Tags, ",")}
	}
	d, err := check.Discover(cfg, patterns, views)
	if err != nil {
		return m, err
	}
	m.discovery, m.bindings = d, d.Bindings
	if len(d.Shared) > 0 {
		for _, view := range views {
			if m.bindings[view] == nil {
				m.bindings[view] = map[string]types.Type{}
			}
			for k, t := range d.Shared {
				if _, exists := m.bindings[view][k]; !exists && t != nil {
					m.bindings[view][k] = t
				}
			}
		}
	}
	paths := map[string]*packages.Package{}
	visited := map[string]bool{}
	var reaches func(*packages.Package) bool
	reaches = func(p *packages.Package) bool {
		if p == nil {
			return false
		}
		if p.PkgPath == m.outPath {
			return true
		}
		if visited[p.ID] {
			return m.unsafe[p.PkgPath]
		}
		visited[p.ID] = true
		for _, child := range p.Imports {
			if reaches(child) {
				m.unsafe[p.PkgPath] = true
			}
		}
		return m.unsafe[p.PkgPath]
	}
	packages.Visit(d.Packages, func(p *packages.Package) bool {
		paths[p.PkgPath] = p
		reaches(p)
		return true
	}, nil)
	for view, bindings := range r.Models {
		if m.bindings[view] == nil {
			m.bindings[view] = map[string]types.Type{}
		}
		for k, model := range bindings {
			pkg, name, _ := splitType(model)
			p := paths[pkg]
			if p == nil || p.Types == nil {
				return m, fmt.Errorf("model package %q not loaded", pkg)
			}
			obj, ok := p.Types.Scope().Lookup(name).(*types.TypeName)
			if !ok {
				return m, fmt.Errorf("model %q does not name a Go type", model)
			}
			t := obj.Type()
			if strings.HasPrefix(model, "*") {
				t = types.NewPointer(t)
			}
			m.bindings[view][k] = t
		}
	}
	fill(&r.Directives, d.Directives)
	fill(&r.Components, d.Components)
	fill(&r.Regions, d.Regions)
	fill(&r.Namespaces, d.Namespaces)
	for _, cond := range keys(d.Conditions) {
		if !slices.Contains(r.Conditions, cond) {
			r.Conditions = append(r.Conditions, cond)
		}
	}
	return m, nil
}

func fill(dst *map[string]string, src map[string]string) {
	if *dst == nil {
		*dst = map[string]string{}
	}
	for k, v := range src {
		if _, ok := (*dst)[k]; !ok {
			(*dst)[k] = v
		}
	}
}

func splitType(s string) (pkg, name string, ok bool) {
	s = strings.TrimPrefix(s, "*")
	i := strings.LastIndexByte(s, '.')
	if i <= 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

func registryStub(pkg string) string {
	return fmt.Sprintf("package %s\nimport goblade %q\nfunc Option() goblade.Option {return nil}\nfunc Templates() []goblade.CompiledTemplate {return nil}\n", pkg, importCore)
}

func (m models) signature() []string {
	var out []string
	q := func(p *types.Package) string { return p.Path() }
	visited := map[types.Type]bool{}
	var walk func(types.Type)
	walk = func(t types.Type) {
		if t == nil || visited[t] {
			return
		}
		visited[t] = true
		out = append(out, types.TypeString(t, q))
		switch x := t.(type) {
		case *types.Named:
			walk(x.Underlying())
			for i := 0; i < x.NumMethods(); i++ {
				f := x.Method(i)
				out = append(out, types.ObjectString(f, q))
				walk(f.Type())
			}
		case *types.Alias:
			walk(types.Unalias(x))
		case *types.Pointer:
			walk(x.Elem())
		case *types.Slice:
			walk(x.Elem())
		case *types.Array:
			walk(x.Elem())
		case *types.Map:
			walk(x.Key())
			walk(x.Elem())
		case *types.Struct:
			for i := 0; i < x.NumFields(); i++ {
				walk(x.Field(i).Type())
			}
		case *types.Signature:
			walk(x.Params())
			walk(x.Results())
		case *types.Tuple:
			for i := 0; i < x.Len(); i++ {
				walk(x.At(i).Type())
			}
		}
	}
	for view, bs := range m.bindings {
		for key, t := range bs {
			if t != nil {
				out = append(out, view+":"+key+":"+types.TypeString(t, q))
				walk(t)
			}
		}
	}
	for _, t := range m.discovery.Types {
		walk(t)
	}
	for _, r := range m.discovery.Registrations {
		type argument struct {
			Type   string
			String *string
		}
		args := make([]argument, len(r.Args))
		for i, a := range r.Args {
			walk(a.Type)
			if a.Type != nil {
				args[i].Type = types.TypeString(a.Type, q)
			}
			args[i].String = a.String
		}
		tuple, _ := json.Marshal([]any{r.Kind, r.Name, args})
		out = append(out, "registration:"+string(tuple))
	}
	for k := range maps.Keys(m.unsafe) {
		out = append(out, "unsafe-import:"+k)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
