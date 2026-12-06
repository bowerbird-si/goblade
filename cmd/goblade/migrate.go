package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/bowerbird-si/goblade/internal/migrate"
)

func migrationFlags(name, usage string, args []string, w io.Writer, configure func(*flag.FlagSet)) (*flag.FlagSet, string, int) {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(w)
	f.Usage = func() { fmt.Fprintln(w, usage); f.PrintDefaults() }
	configure(f)
	var src string
	// Accept the documented source-first spelling as well as flags-first.
	if len(args) != 0 && !strings.HasPrefix(args[0], "-") {
		src = args[0]
		args = args[1:]
	}
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil, "", 0
		}
		return nil, "", 2
	}
	if src == "" && f.NArg() == 1 {
		src = f.Arg(0)
	} else if f.NArg() != 0 {
		f.Usage()
		return nil, "", 2
	}
	if src == "" {
		f.Usage()
		return nil, "", 2
	}
	return f, src, 0
}

func runMigrate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var o migrate.Options
	var reportPath string
	f, src, status := migrationFlags("migrate", "Usage: goblade migrate <src> --out <dir> [options]", args, stderr, func(f *flag.FlagSet) {
		f.StringVar(&o.Out, "out", "", "output directory")
		f.StringVar(&o.Config, "config", "", "migration TOML file (default: source-root goblade-migrate.toml)")
		f.StringVar(&o.Preset, "preset", "", "rename preset: livewire")
		f.StringVar(&o.Diff, "diff", "", "replay OLD..NEW onto existing output")
		f.StringVar(&reportPath, "report", "", "write a JSON migration report (use - for stdout)")
	})
	if f == nil {
		return status
	}
	if o.Out == "" {
		f.Usage()
		return 2
	}
	o.Source = src
	var report *migrate.ReportDestination
	if reportPath != "" && reportPath != "-" {
		var err error
		report, err = migrate.PrepareReport(reportPath, o)
		if err != nil {
			fmt.Fprintf(stderr, "goblade migrate: %v\n", err)
			return 2
		}
		defer report.Close()
	}
	r, err := migrate.Run(ctx, o)
	if err != nil && !errors.Is(err, migrate.ErrConflicts) {
		fmt.Fprintf(stderr, "goblade migrate: %v\n", err)
		return 2
	}
	var outputErr error
	switch reportPath {
	case "-":
		var b []byte
		b, outputErr = r.JSON()
		if outputErr == nil {
			_, outputErr = stdout.Write(b)
		}
	case "":
		_, outputErr = fmt.Fprint(stdout, r.Markdown())
	default:
		outputErr = report.Write(r)
	}
	if outputErr != nil {
		fmt.Fprintf(stderr, "goblade migrate: %v\n", outputErr)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblade migrate: %d conflicts; current files were preserved\n", r.Conflicts)
		return 1
	}
	return 0
}

func runLang(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var out string
	f, src, status := migrationFlags("lang", "Usage: goblade lang <src> --out <dir>", args, stderr, func(f *flag.FlagSet) {
		f.StringVar(&out, "out", "", "output directory")
	})
	if f == nil {
		return status
	}
	if out == "" {
		f.Usage()
		return 2
	}
	if err := migrate.Lang(ctx, src, out); err != nil {
		fmt.Fprintf(stderr, "goblade lang: %v\n", err)
		return 2
	}
	return 0
}

func runReport(_ context.Context, args []string, stdout, stderr io.Writer) int {
	f, file, status := migrationFlags("report", "Usage: goblade report <report.json>", args, stderr, func(*flag.FlagSet) {})
	if f == nil {
		return status
	}
	r, err := migrate.ReadReport(file)
	if err == nil {
		_, err = fmt.Fprint(stdout, r.Markdown())
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblade report: %v\n", err)
		return 2
	}
	return 0
}
