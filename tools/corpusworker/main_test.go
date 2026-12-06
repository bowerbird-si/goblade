package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/goblade"
)

func writeView(t *testing.T, dir, path, source string) string {
	t.Helper()
	name := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func invoke(args ...string) (int, string, string) {
	var out, diag bytes.Buffer
	code := run(args, &out, &diag)
	return code, out.String(), diag.String()
}

func TestCompileOnly(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name, source, diagnostic string
	}{
		{"missing-include", `@include("not-installed")`, ""},
		{"unclosed", "@if(true)text", "syntax error"},
		{"unsupported-structure", "@break", "syntax error"},
		{"nesting", strings.Repeat("@if(true)", parseDepth+1) +
			strings.Repeat("@endif", parseDepth+1), "limit"},
		{"large", strings.Repeat("x", sourceLimit+1), "template source limit exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeView(t, root, tc.name+".blade.html", tc.source)
			code, out, diag := invoke("compile", file)
			if tc.diagnostic == "" {
				if code != 0 || out != "" || diag != "" {
					t.Fatalf("compile = %d, %q, %q", code, out, diag)
				}
			} else if code != exitError || out != "" || !strings.Contains(diag, tc.diagnostic) {
				t.Fatalf("compile = %d, %q, %.150q, want %q", code, out, diag, tc.diagnostic)
			}
		})
	}
}

func TestRenderBytesAndViewRoot(t *testing.T) {
	root := t.TempDir()
	writeView(t, root, "nested/child.blade.html", "é")
	entry := writeView(t, root, "with spaces.blade.html", `[ @include("nested.child") ]`)
	code, out, diag := invoke("render", entry, root)
	if code != 0 || out != "[ é ]" || diag != "" {
		t.Fatalf("render = %d, %q, %q", code, out, diag)
	}

	outside := writeView(t, t.TempDir(), "outside.blade.html", "unexpected")
	code, out, diag = invoke("render", outside, root)
	if code != exitError || out != "" || !strings.Contains(diag, "outside view root") {
		t.Fatalf("outside render = %d, %q, %q", code, out, diag)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escaped.blade.html")); err != nil {
		t.Fatal(err)
	}
	entry = writeView(t, root, "entry.blade.html", `prefix @include("escaped")`)
	if code, out, diag := invoke("render", entry, root); code != exitError || out != "" || diag == "" {
		t.Fatalf("escaped render = %d, %q, %q", code, out, diag)
	}
}

func TestAnonymousComponent(t *testing.T) {
	root := t.TempDir()
	writeView(t, root, "components/ui/badge/index.blade.html", `@props({"word": "ok"})[{{ word }}{{ slot }}]`)
	entry := filepath.Join(root, "not-a-real-caller.blade.html")
	if code, out, diag := invoke("render", entry, root, "ui.badge"); code != 0 || out != "[ok]" || diag != "" {
		t.Fatalf("component render = %d, %q, %q", code, out, diag)
	}
	if code, out, diag := invoke("render", entry, root, "ui.badge /> bad"); code != exitError ||
		out != "" || !strings.Contains(diag, "invalid anonymous component tag") {
		t.Fatalf("invalid tag = %d, %q, %q", code, out, diag)
	}
}

func TestRenderUsesOutputBudgetWithoutPartialBytes(t *testing.T) {
	root := t.TempDir()
	writeView(t, root, "part.blade.html", strings.Repeat("x", 3<<20))
	entry := writeView(t, root, "entry.blade.html", strings.Repeat(`@include("part")`, 3))
	if code, out, diag := invoke("render", entry, root); code != exitOutputLimit ||
		out != "" || !strings.Contains(diag, "output bytes limit") {
		t.Fatalf("output limit = %d, %d output bytes, %q", code, len(out), diag)
	}
}

func TestMeasureReportsCompilerAndRenderCost(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name, source, compile, render string
	}{
		{"static", "example", "ok", "ok"},
		{"no-data", `@include("missing")`, "ok", "error"},
		{"invalid", "@if(true)no end", "error", "not_attempted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := writeView(t, root, tc.name+".blade.html", tc.source)
			code, out, diag := invoke("measure", entry, root)
			var m telemetry
			if err := json.Unmarshal([]byte(out), &m); code != 0 || diag != "" || err != nil {
				t.Fatalf("measure = %d, %q, %q: %v", code, out, diag, err)
			}
			if m.SourceBytes != len(tc.source) || m.CompileUnits != len(tc.source) ||
				m.CompileNS <= 0 || m.Compile != tc.compile || m.Render != tc.render {
				t.Fatalf("unexpected telemetry: %+v", m)
			}
			if tc.render != "ok" {
				if m.RenderUnits != nil || m.Diagnostic == "" {
					t.Fatalf("unexpected failure telemetry: %+v", m)
				}
				return
			}
			if m.RenderUnits == nil || *m.RenderUnits <= m.CompileUnits ||
				m.OutputBytes == nil || *m.OutputBytes != len(tc.source) {
				t.Fatalf("unexpected work or output: %+v", m)
			}
			v, err := openView(entry, root, "", true)
			if err != nil {
				t.Fatal(err)
			}
			defer v.root.Close()
			if got, err := v.render(*m.RenderUnits); err != nil || got != tc.source {
				t.Fatalf("exact work = %q, %v", got, err)
			}
			if _, err := v.render(*m.RenderUnits - 1); status(err) != "work_limit" {
				t.Fatalf("one fewer work unit = %v", err)
			}
		})
	}
}

func TestPanicAndUsageHaveDistinctExitCodes(t *testing.T) {
	var diag bytes.Buffer
	code := protect(&diag, func() int { panic("not a diagnostic") })
	if code != exitPanic || diag.String() != "corpusworker: panicked\n" {
		t.Fatalf("panic = %d, %q", code, diag.String())
	}
	if code := report(io.Discard, &goblade.Error{Kind: goblade.ErrRender, Message: "render panicked"}); code != exitPanic {
		t.Fatalf("recovered engine panic = %d", code)
	}
	if code, _, _ := invoke("render"); code != exitUsage {
		t.Fatalf("usage exit = %d", code)
	}
}

func TestMinimumWorkDoesNotCountUnstableRenders(t *testing.T) {
	changed := func(int) (string, error) { return "other", nil }
	if _, err := minimumWork(changed, "expected", 1, 100); err == nil {
		t.Fatal("accepted a changing render")
	}
	failure := errors.New("not a budget error")
	broken := func(int) (string, error) { return "", failure }
	if _, err := minimumWork(broken, "", 1, 100); !errors.Is(err, failure) {
		t.Fatalf("wrong error: %v", err)
	}
}
