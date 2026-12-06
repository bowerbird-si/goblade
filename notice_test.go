package goblade_test

import (
	"os"
	"strings"
	"testing"
)

func TestNoticeMatchesMailAndCheckerDependencies(t *testing.T) {
	manifest, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	notice, err := os.ReadFile("NOTICE")
	if err != nil {
		t.Fatal(err)
	}
	runtime, tooling, found := strings.Cut(string(notice), "Tooling/checker-only modules (cmd/goblade and internal/check)")
	if !found {
		t.Fatal("NOTICE is missing the tooling-only section")
	}
	versions := map[string]string{}
	for line := range strings.SplitSeq(string(manifest), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			versions[fields[0]] = fields[1]
		}
	}
	for name, section := range map[string]string{
		"github.com/yuin/goldmark": runtime, "golang.org/x/net": runtime,
		"golang.org/x/tools": tooling, "golang.org/x/mod": tooling, "golang.org/x/sync": tooling,
	} {
		version := versions[name]
		if version == "" || !strings.Contains(section, "\n"+name+" "+version+" | ") {
			t.Errorf("NOTICE does not list %s %s in the expected section", name, version)
		}
	}
	if !strings.Contains(runtime, "Zend Technologies USA Inc.") || !strings.Contains(runtime, "translate/LICENSE-ZEND") {
		t.Error("NOTICE is missing the Zend attribution")
	}
}
