package migrate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Report contains tree-wide counts and detailed per-file migration results.
type Report struct {
	Files        []FileReport   `json:"files"`
	Converted    int            `json:"converted"`
	Pending      int            `json:"pending"`
	CleanFiles   int            `json:"clean_files"`
	PendingFiles int            `json:"pending_files"`
	ByKind       map[string]int `json:"by_kind"`
	Conflicts    int            `json:"conflicts,omitempty"`
}

func newReport() Report { return Report{Files: []FileReport{}, ByKind: map[string]int{}} }
func (r *Report) add(f FileReport) {
	r.Files = append(r.Files, f)
	r.Converted += f.Converted
	r.Pending += f.Pending
	if f.Pending == 0 {
		r.CleanFiles++
	} else {
		r.PendingFiles++
	}
	for k, n := range f.ByKind {
		r.ByKind[k] += n
	}
}

// JSON serializes the report in a stable, indented format.
func (r Report) JSON() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	err := enc.Encode(r)
	return b.Bytes(), err
}

// ReadReport decodes a bounded report file for the Markdown command.
func ReadReport(path string) (Report, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return Report{}, err
	}
	defer root.Close()
	b, err := read(root, filepath.Base(path), maxTotalBytes)
	if err != nil {
		return Report{}, err
	}
	var r *Report
	if err = json.Unmarshal(b, &r); err != nil {
		return Report{}, err
	}
	if r == nil || r.Files == nil || r.Pending < 0 || r.CleanFiles < 0 || r.PendingFiles < 0 {
		return Report{}, fmt.Errorf("%s: invalid migration report", path)
	}
	return *r, nil
}

// Markdown summarizes the pending migration work.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Goblade migration\n\n%d files, %d converted constructs, %d pending markers", len(r.Files), r.Converted, r.Pending)
	if r.Conflicts != 0 {
		fmt.Fprintf(&b, ", %d replay conflicts", r.Conflicts)
	}
	b.WriteString(".\n\n")
	if len(r.ByKind) > 0 {
		b.WriteString("| Kind | Pending |\n| --- | ---: |\n")
		keys := make([]string, 0, len(r.ByKind))
		for k := range r.ByKind {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "| %s | %d |\n", cell(k), r.ByKind[k])
		}
		b.WriteByte('\n')
	}
	b.WriteString("| Source | Target | Converted | Pending |\n| --- | --- | ---: | ---: |\n")
	for _, f := range r.Files {
		fmt.Fprintf(&b, "| %s | %s | %d | %d |\n", cell(f.Source), cell(f.Target), f.Converted, f.Pending)
	}
	if r.Pending > 0 {
		b.WriteString("\n## Manual work\n\n")
	}
	for _, f := range r.Files {
		for _, marker := range f.Markers {
			fmt.Fprintf(&b, "- %s:%d:%d — %s: %s\n", cell(marker.File), marker.Line, marker.Column, cell(marker.Kind), cell(marker.Detail))
		}
	}
	return b.String()
}

func cell(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "|", `\|`, "\n", " ", "\r", " ", "\x00", "").Replace(s)
}
