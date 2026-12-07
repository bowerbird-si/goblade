package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/bowerbird-si/goblade/internal/codegen"
)

func runBuild(ctx context.Context, args []string, _ io.Writer, stderr io.Writer) int {
	flags := flag.NewFlagSet("build", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var cfg codegen.Config
	var patterns, tags string
	flags.StringVar(&cfg.Views, "views", "resources/blade", "directory containing .blade.html sources")
	flags.Func("prepend", "prepended view directory (repeatable; last wins)", func(v string) error {
		if v != "" {
			cfg.PrependViews = append(cfg.PrependViews, v)
		}
		return nil
	})
	flags.StringVar(&cfg.Out, "out", "viewsgen", "generated Go package directory")
	flags.StringVar(&cfg.Package, "pkg", "", "generated package name (default: output directory name)")
	flags.StringVar(&patterns, "types", "", "comma-separated Go package patterns (empty disables discovery)")
	flags.StringVar(&patterns, "go-pkg", "", "alias for --types")
	flags.StringVar(&tags, "tags", "", "comma-separated Go build tags")
	flags.StringVar(&cfg.GOOS, "goos", "", "target Go operating system (default: current GOOS)")
	flags.StringVar(&cfg.GOARCH, "goarch", "", "target Go architecture (default: current GOARCH)")
	flags.StringVar(&cfg.ConfigFile, "config", "", "TOML source transform and registration configuration")
	flags.BoolVar(&cfg.Check, "check", false, "verify generation without modifying files")
	flags.BoolVar(&cfg.Prune, "prune", true, "prune obsolete files owned by the manifest")
	flags.IntVar(&cfg.MaxSourceBytes, "max-source-bytes", 0, "maximum template bytes (default 4194304)")
	flags.IntVar(&cfg.MaxParseDepth, "max-parse-depth", 0, "maximum template parse depth (default 256)")
	flags.Usage = func() { fmt.Fprintln(stderr, "Usage: goblade build [options]"); flags.PrintDefaults() }
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || cfg.Views == "" || cfg.Out == "" || cfg.MaxSourceBytes < 0 || cfg.MaxParseDepth < 0 {
		flags.Usage()
		return 2
	}
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	cfg.Packages, cfg.Tags = split(patterns), split(tags)
	if err := codegen.Build(ctx, cfg); err != nil {
		fmt.Fprintf(stderr, "goblade build: %v\n", err)
		if errors.Is(err, codegen.ErrStale) {
			return 1
		}
		return 2
	}
	return 0
}
