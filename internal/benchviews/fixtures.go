// Package benchviews holds the benchmark fixtures and their generated catalog.
package benchviews

import (
	"embed"
	"io/fs"
	"strings"

	"github.com/bowerbird-si/goblade"
)

// Row is the native Go model rendered by the typed benchmark.
type Row struct {
	Name   string
	Rank   int
	Group  string
	Active bool
}

//go:embed views
var sourceFiles embed.FS

// Loader returns the same fixture sources that were passed to goblade build.
func Loader() (goblade.Loader, error) {
	views := map[string]string{}
	err := fs.WalkDir(sourceFiles, "views", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := sourceFiles.ReadFile(path)
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(path, "views/"), ".blade.html")
		views[strings.ReplaceAll(name, "/", ".")] = string(raw)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return goblade.MemoryLoader(views), nil
}
