// Command diffrelease compares the committed candidate and a previous release
// using the same pinned oracle inputs, Go overlays, and synthetic templates.
package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const module = "github.com/bowerbird-si/goblade"
const runnerDir = "internal/diffreleasereplay"

//go:embed replay.go.txt
var replaySource []byte

// These files comprise each revision's conformance host. Using the versioned
// host lets the baseline build without imports or APIs added after its tag.
var hostFiles = []string{
	"conformance_test.go", "data_test.go", "laravel_cases_test.go",
	"laravel_test.go", "manifest_test.go", "render_test.go",
}

type identity struct {
	Build, Role, Ref, Commit, Module string
}

type outcome struct {
	ID    string
	Bytes []byte // JSON encodes bytes losslessly, including invalid UTF-8.
	Class string
}

type report struct {
	Identity identity
	Cases    []outcome
	Deferred []string
}

func main() {
	os.Exit(entry(os.Args[1:], os.Stdout, os.Stderr))
}

func entry(args []string, out, stderr io.Writer) int {
	flags := flag.NewFlagSet("diff-release", flag.ContinueOnError)
	flags.SetOutput(stderr)
	base := flags.String("base", "", "baseline Git ref (default: latest v* tag by version)")
	corpus := flags.String("conformance", os.Getenv("GOBLADE_CONFORMANCE_DIR"), "Git checkout's pinned conformance directory (default: ../oxblade/conformance)")
	allow := flags.String("allow", "", "manifest path, with one changed case ID per line and optional # comments")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "diff-release: unexpected positional arguments")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *base, *corpus, *allow, out, stderr); err != nil {
		fmt.Fprintf(stderr, "diff-release: %v\n", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, baseRef, corpus, manifest string, out, stderr io.Writer) (err error) {
	root := os.Getenv("GOBLADE_DIFFRELEASE_REPO")
	if root == "" {
		root = "."
	}
	repo, err := output(ctx, root, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	head, err := commit(ctx, repo, "HEAD")
	if err != nil {
		return err
	}
	if baseRef == "" {
		baseRef, err = output(ctx, repo, "git", "for-each-ref", "--sort=-version:refname",
			"--count=1", "--format=%(refname:short)", "refs/tags/v*")
		if err != nil {
			return err
		}
		if baseRef == "" {
			return errors.New("no v* tag; supply --base")
		}
	}
	base, err := commit(ctx, repo, baseRef)
	if err != nil {
		return err
	}
	allowed, err := readAllow(manifest)
	if err != nil {
		return err
	}
	if corpus == "" {
		corpus = filepath.Join(repo, "../oxblade/conformance")
	}
	corpus, err = filepath.Abs(corpus)
	if err != nil {
		return err
	}
	oracleRoot, err := output(ctx, corpus, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("conformance must be a Git checkout containing the pinned oracle: %w", err)
	}
	oraclePrefix, err := output(ctx, corpus, "git", "rev-parse", "--show-prefix")
	if err != nil {
		return err
	}

	temp, err := os.MkdirTemp("", "goblade-diff-release-")
	if err != nil {
		return err
	}
	defer func(path string) { err = errors.Join(err, os.RemoveAll(path)) }(temp)
	// TMPDIR may be relative, but subprocesses change working directories.
	temp, err = filepath.Abs(temp)
	if err != nil {
		return err
	}
	baseSrc := filepath.Join(temp, "base-src")
	headSrc := filepath.Join(temp, "head-src")
	for _, rev := range []struct{ sha, dst string }{{base, baseSrc}, {head, headSrc}} {
		if err := archive(ctx, repo, rev.sha, rev.dst); err != nil {
			return err
		}
	}
	host := filepath.Join(headSrc, "conformance")
	pin, err := oracleCommit(filepath.Join(host, "pin.toml"))
	if err != nil {
		return err
	}
	oracle := filepath.Join(temp, "oracle")
	var paths []string
	if oraclePrefix != "" {
		paths = append(paths, oraclePrefix)
	}
	if err := archive(ctx, oracleRoot, pin, oracle, paths...); err != nil {
		return fmt.Errorf("export pinned oracle %s from %s: %w", pin, corpus, err)
	}
	oracle = filepath.Join(oracle, oraclePrefix)
	fmt.Fprintf(out, "pinned conformance: %s\n", pin)
	if base == head {
		fmt.Fprintln(out, "base and HEAD resolve to the same commit; replaying independent builds")
	}

	ids := []identity{
		{Build: filepath.Base(temp) + "/base", Role: "base", Ref: baseRef, Commit: base, Module: module},
		{Build: filepath.Base(temp) + "/head", Role: "head", Ref: "HEAD", Commit: head, Module: module},
	}
	reports := make([]report, len(ids))
	for i, src := range []string{baseSrc, headSrc} {
		got, err := replay(ctx, temp, src, host, oracle, ids[i], stderr)
		if err != nil {
			return fmt.Errorf("%s replay: %w", ids[i].Role, err)
		}
		if got.Identity != ids[i] {
			return fmt.Errorf("%s binary identity mismatch: got %+v, want %+v", ids[i].Role, got.Identity, ids[i])
		}
		reports[i] = got
		fmt.Fprintf(out, "%s %s %s (%s, %s)\n", got.Identity.Role, got.Identity.Ref, got.Identity.Commit, got.Identity.Module, got.Identity.Build)
	}
	if reports[0].Identity.Build == reports[1].Identity.Build {
		return errors.New("replay binaries have the same build identity")
	}
	return compareReports(out, reports[0], reports[1], allowed, filepath.Join(oracle, "cases"))
}

func commit(ctx context.Context, repo, ref string) (string, error) {
	return output(ctx, repo, "git", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
}

func oracleCommit(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var sha string
	oracle := false
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			oracle = line == "[oracle]"
		}
		key, value, ok := strings.Cut(line, "=")
		if !oracle || !ok || strings.TrimSpace(key) != "commit" {
			continue
		}
		value, err := strconv.Unquote(strings.TrimSpace(value))
		_, hexErr := hex.DecodeString(value)
		if sha != "" || err != nil || len(value) != 40 || hexErr != nil {
			return "", fmt.Errorf("%s: expected one full Git SHA in [oracle].commit", path)
		}
		sha = value
	}
	if sha == "" {
		return "", fmt.Errorf("%s: missing [oracle].commit", path)
	}
	return sha, nil
}

func archive(ctx context.Context, repo, sha, dst string, paths ...string) error {
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	tar := dst + ".tar"
	args := append([]string{"archive", "--format=tar", "--output=" + tar, sha, "--"}, paths...)
	if _, err := output(ctx, repo, "git", args...); err != nil {
		return err
	}
	file, err := os.Open(tar)
	if err != nil {
		return err
	}
	check := exec.CommandContext(ctx, "git", "get-tar-commit-id")
	check.Stdin = file
	got, err := check.Output()
	closeErr := file.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return fmt.Errorf("read Git archive identity for %s: %w", sha, err)
	}
	if actual := strings.TrimSpace(string(got)); actual != sha {
		return fmt.Errorf("git archive identity mismatch: got %q, want %s", actual, sha)
	}
	if _, err := output(ctx, dst, "tar", "-xf", tar); err != nil {
		return err
	}
	return os.Remove(tar)
}

func replay(ctx context.Context, temp, src, host, oracle string, id identity, stderr io.Writer) (got report, err error) {
	dir := filepath.Join(src, runnerDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return got, err
	}
	for _, name := range hostFiles {
		data, err := os.ReadFile(filepath.Join(src, "conformance", name))
		if err != nil {
			return got, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			return got, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "diffrelease_test.go"), replaySource, 0600); err != nil {
		return got, err
	}

	cache := filepath.Join(temp, id.Role+"-gocache")
	bin := filepath.Join(temp, id.Role+"-bin")
	scratch := filepath.Join(temp, id.Role+"-scratch")
	for _, name := range []string{cache, bin, scratch} {
		if err := os.Mkdir(name, 0700); err != nil {
			return got, err
		}
	}

	// Stamp the exact archive commit and a unique expected role and build ID
	// at link time. Never pass these to the running binary as inputs.
	stamp, err := json.Marshal(id)
	if err != nil {
		return got, err
	}
	exe := filepath.Join(bin, "replay")
	build := exec.CommandContext(ctx, "go", "test", "-c", "-mod=readonly", "-trimpath", "-buildvcs=false",
		"-ldflags=-X="+module+"/"+runnerDir+".buildStamp="+hex.EncodeToString(stamp), "-o", exe, "./"+runnerDir)
	build.Dir = src
	build.Env = append(build.Environ(), "GOCACHE="+cache, "GOCACHEPROG=", "GOTMPDIR="+scratch, "TMPDIR="+scratch,
		"GOWORK=off", "GOFLAGS=", "GOENV=off")
	build.Stdout, build.Stderr = stderr, stderr
	if err := build.Run(); err != nil {
		return got, fmt.Errorf("build isolated runner: %w", err)
	}

	result := filepath.Join(bin, "report.json")
	child := exec.CommandContext(ctx, exe, "-test.run=^TestDiffReleaseReplay$", "-test.count=1",
		"-diffrelease-oracle="+oracle, "-diffrelease-result="+result,
		"-diffrelease-manifest="+filepath.Join(src, "conformance", "divergences.toml"))
	child.Dir = host
	child.Env = append(child.Environ(), "TMPDIR="+scratch, "TZ=UTC")
	if log, err := child.CombinedOutput(); err != nil {
		return got, fmt.Errorf("execute isolated runner: %w\n%s", err, log)
	}
	data, err := os.ReadFile(result)
	if err != nil {
		return got, err
	}
	if err := json.Unmarshal(data, &got); err != nil {
		return got, err
	}
	return got, nil
}

func output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	data, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("%s %s: %w: %s", name, args[0], err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return strings.TrimSuffix(string(data), "\n"), nil
}

func readAllow(path string) (map[string]bool, error) {
	out := make(map[string]bool)
	if path == "" {
		return out, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for line := 1; scanner.Scan(); line++ {
		value, _, _ := strings.Cut(scanner.Text(), "#")
		fields := strings.Fields(value)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 1 || out[fields[0]] {
			return nil, fmt.Errorf("%s:%d: expected one unique case ID", path, line)
		}
		out[fields[0]] = true
	}
	return out, scanner.Err()
}

// A case missing on one side is only expected when the base manifest deferred
// it. Newly deferred cases would hide potential output regressions.
func compareReports(out io.Writer, base, head report, allowed map[string]bool, oracleCases string) error {
	deferred := make(map[string]bool, len(base.Deferred))
	for _, id := range base.Deferred {
		if id == "" || deferred[id] {
			return fmt.Errorf("invalid base deferred case %q", id)
		}
		deferred[id] = true
	}
	seen := make(map[string]bool, len(deferred))
	for _, id := range head.Deferred {
		if !deferred[id] || seen[id] {
			return fmt.Errorf("invalid or newly deferred HEAD case %q", id)
		}
		seen[id] = true
	}
	for _, c := range base.Cases {
		if deferred[c.ID] {
			return fmt.Errorf("base both deferred and rendered %q", c.ID)
		}
	}
	shared := make([]outcome, 0, len(head.Cases))
	enabled := 0
	for i, c := range head.Cases {
		if c.ID == "" || i > 0 && head.Cases[i-1].ID >= c.ID {
			return fmt.Errorf("invalid HEAD case sequence at %d: %q", i, c.ID)
		}
		if !deferred[c.ID] {
			shared = append(shared, c)
			continue
		}
		if seen[c.ID] {
			return fmt.Errorf("HEAD both deferred and rendered %q", c.ID)
		}
		if err := verifyEnabled(c, oracleCases); err != nil {
			return err
		}
		seen[c.ID] = true
		enabled++
	}
	if len(seen) != len(deferred) {
		return errors.New("HEAD did not report all cases deferred at base")
	}
	if enabled != 0 {
		fmt.Fprintf(out, "%d newly enabled cases verified against the pinned oracle (deferred by base)\n", enabled)
	}
	return compare(out, base.Cases, shared, allowed, len(head.Deferred))
}

func verifyEnabled(c outcome, oracleCases string) error {
	if !fs.ValidPath(c.ID) || strings.Count(c.ID, "/") != 1 {
		return fmt.Errorf("invalid oracle case ID %q", c.ID)
	}
	dir := filepath.Join(oracleCases, filepath.FromSlash(c.ID))
	want, err := os.ReadFile(filepath.Join(dir, "expected.html"))
	if err != nil {
		return err
	}
	var setup struct {
		ExpectedError string `json:"expected_error"`
	}
	setupPath := filepath.Join(dir, "setup.json")
	raw, err := os.ReadFile(setupPath)
	if err == nil {
		if err := json.Unmarshal(raw, &setup); err != nil {
			return fmt.Errorf("%s: %w", setupPath, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if c.Class != setup.ExpectedError {
		return fmt.Errorf("newly enabled %s: error class oracle=%q head=%q", c.ID, setup.ExpectedError, c.Class)
	}
	if !slices.Equal(c.Bytes, want) {
		n := commonPrefix(want, c.Bytes)
		return fmt.Errorf("newly enabled %s: byte %d oracle=%q (%d bytes) head=%q (%d bytes)", c.ID, n,
			want[n:min(n+32, len(want))], len(want), c.Bytes[n:min(n+32, len(c.Bytes))], len(c.Bytes))
	}
	return nil
}

func compare(out io.Writer, base, head []outcome, allowed map[string]bool, deferred int) error {
	if len(base) == 0 || len(base) != len(head) {
		return fmt.Errorf("invalid replay corpus counts: base=%d head=%d", len(base), len(head))
	}
	matched := make(map[string]bool, len(allowed))
	var unexpected, approved int
	for i, a := range base {
		b := head[i]
		if a.ID == "" || a.ID != b.ID || i > 0 && base[i-1].ID >= a.ID {
			return fmt.Errorf("invalid replay case sequence at %d: base=%q head=%q", i, a.ID, b.ID)
		}
		bytesDiffer := !slices.Equal(a.Bytes, b.Bytes)
		if !bytesDiffer && a.Class == b.Class {
			continue
		}
		status := "unexpected"
		if allowed[a.ID] {
			approved++
			matched[a.ID] = true
			status = "allowed"
		} else {
			unexpected++
		}
		fmt.Fprintf(out, "%s %s:", status, a.ID)
		if a.Class != b.Class {
			fmt.Fprintf(out, " error class base=%q head=%q", a.Class, b.Class)
		}
		if bytesDiffer {
			n := commonPrefix(a.Bytes, b.Bytes)
			fmt.Fprintf(out, " byte %d base=%q (%d bytes) head=%q (%d bytes)", n,
				a.Bytes[n:min(n+32, len(a.Bytes))], len(a.Bytes),
				b.Bytes[n:min(n+32, len(b.Bytes))], len(b.Bytes))
		}
		fmt.Fprintln(out)
	}
	var unused []string
	for id := range allowed {
		if !matched[id] {
			unused = append(unused, id)
		}
	}
	slices.Sort(unused)
	for _, id := range unused {
		fmt.Fprintf(out, "unused allow entry %s\n", id)
	}
	fmt.Fprintf(out, "compared %d cases (%d deferred): %d unexpected diffs, %d allowed diffs, %d unused allow entries\n",
		len(base), deferred, unexpected, approved, len(unused))
	if unexpected > 0 || len(unused) > 0 {
		return errors.New("release replay did not match the baseline and allow manifest")
	}
	return nil
}

func commonPrefix(a, b []byte) int {
	for i := 0; i < min(len(a), len(b)); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}
