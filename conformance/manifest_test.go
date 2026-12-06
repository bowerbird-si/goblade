package conformance

import (
	"bufio"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

type exception struct {
	status, milestone, reason string
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// The manifest uses a deliberately small TOML subset: [[case]] tables and
// single-line JSON-compatible TOML basic strings. Reject syntax we do not read.
func readManifest(t *testing.T, path string) map[string]exception {
	t.Helper()
	entries := make(map[string]exception)
	var row map[string]string
	line := 0
	save := func() {
		if row == nil {
			return
		}
		id, status, milestone, reason := row["id"], row["status"], row["milestone"], row["reason"]
		if id == "" || strings.TrimSpace(reason) == "" {
			t.Fatalf("%s:%d: case requires id and reason", path, line)
		}
		if status != "deferred" && status != "diverged" {
			t.Fatalf("%s: invalid status for %s", path, id)
		}
		if _, set := row["milestone"]; status == "deferred" && milestone != "M3" && milestone != "M5" || status == "diverged" && set {
			t.Fatalf("%s: invalid milestone for %s", path, id)
		}
		if _, exists := entries[id]; exists {
			t.Fatalf("%s: duplicate case %q", path, id)
		}
		entries[id] = exception{status, milestone, reason}
	}
	scanner := bufio.NewScanner(strings.NewReader(string(readFile(t, path))))
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if text == "[[case]]" {
			save()
			row = make(map[string]string)
			continue
		}
		k, v, ok := strings.Cut(text, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if row == nil || !ok || !strings.HasPrefix(v, `"`) {
			t.Fatalf("%s:%d: expected case field with quoted string", path, line)
		}
		switch k {
		case "id", "status", "milestone", "reason":
		default:
			t.Fatalf("%s:%d: unknown field %q", path, line, k)
		}
		if _, exists := row[k]; exists {
			t.Fatalf("%s:%d: duplicate field %q", path, line, k)
		}
		var dec string
		if err := json.Unmarshal([]byte(v), &dec); err != nil {
			t.Fatalf("%s:%d: %v", path, line, err)
		}
		row[k] = dec
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	save()
	return entries
}
