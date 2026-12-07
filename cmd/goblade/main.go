// Command goblade analyzes, compiles and migrates Blade templates.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/bowerbird-si/goblade/internal/check"
)

type command func(context.Context, []string, io.Writer, io.Writer) int

var commands = map[string]command{"check": runCheck, "build": runBuild, "migrate": runMigrate, "lang": runLang, "report": runReport}

func main() { os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)) }

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			fmt.Fprintln(stdout, "Usage: goblade <check|build|migrate|lang|report> [options]")
			return 0
		}
		if sub := commands[args[0]]; sub != nil {
			return sub(ctx, args[1:], stdout, stderr)
		}
	}
	fmt.Fprintln(stderr, "Usage: goblade <check|build|migrate|lang|report> [options]")
	return 2
}

func runCheck(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var cfg check.Config
	var pkg, policy, format string
	flags.StringVar(&cfg.Views, "views", "resources/blade", "directory containing .blade.html sources")
	flags.Func("prepend", "prepended view directory (repeatable; last wins)", func(v string) error {
		if v != "" {
			cfg.PrependViews = append(cfg.PrependViews, v)
		}
		return nil
	})
	flags.StringVar(&pkg, "pkg", "./...", "Go package pattern (empty disables discovery)")
	flags.StringVar(&policy, "policy", "warn", "dynamic-site policy: warn, strict or ignore")
	flags.StringVar(&format, "format", "text", "output: text or json")
	flags.IntVar(&cfg.MaxSourceBytes, "max-source-bytes", 0, "maximum template bytes (default 4194304)")
	flags.IntVar(&cfg.MaxParseDepth, "max-parse-depth", 0, "maximum template parse depth (default 256)")
	flags.Usage = func() { fmt.Fprintln(flags.Output(), "Usage: goblade check [options]"); flags.PrintDefaults() }
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	cfg.Policy = check.Policy(policy)
	if flags.NArg() != 0 || cfg.Views == "" || format != "text" && format != "json" || cfg.Policy != check.PolicyWarn && cfg.Policy != check.PolicyStrict && cfg.Policy != check.PolicyIgnore || cfg.MaxSourceBytes < 0 || cfg.MaxParseDepth < 0 {
		fmt.Fprintln(stderr, "goblade check: invalid arguments")
		flags.Usage()
		return 2
	}
	if pkg != "" {
		cfg.Packages = []string{pkg}
	}
	result, err := check.Check(ctx, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "goblade check: %v\n", err)
		return 2
	}
	if format == "json" {
		if err := json.NewEncoder(stdout).Encode(result); err != nil {
			fmt.Fprintf(stderr, "goblade check: %v\n", err)
			return 2
		}
	} else {
		for _, d := range result.Diagnostics {
			if d.Outcome == check.OutcomeValid {
				continue
			}
			if _, err := fmt.Fprintf(stdout, "%s:%d:%d: %s [%s]: %s\n", d.File, d.Line, d.Column, d.Outcome, d.Code, d.Message); err != nil {
				fmt.Fprintf(stderr, "goblade check: %v\n", err)
				return 2
			}
			if d.Help != "" {
				fmt.Fprintf(stdout, "  help: %s\n", d.Help)
			}
		}
	}
	if result.Failed {
		return 1
	}
	return 0
}
