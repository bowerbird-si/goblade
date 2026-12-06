package goblade

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

type mustNotOpen struct{}

func (mustNotOpen) Open(string) (fs.File, error) {
	panic("invalid keys must not access the filesystem")
}

func TestValidateViewName(t *testing.T) {
	for _, key := range []string{"A", "a-b._A0", "vendor::a-b._A0"} {
		if err := ValidateViewName(key); err != nil {
			t.Errorf("%q: %v", key, err)
		}
		if err := ValidateComponentName(key); err != nil {
			t.Errorf("%q: %v", key, err)
		}
	}
	l := FSLoader(mustNotOpen{})
	for _, key := range []string{"", "..", ".a", "a..b", "a.", "a/b", "a\\b", "a\x00b", "a b", "a::", "::a", "ns::a::b", "C:views", "C:/views", "C:\\views", "ns::../a", "a.b::c", "é"} {
		if err := ValidateViewName(key); !errors.Is(err, ErrSyntax) {
			t.Errorf("%q: %v", key, err)
		}
		if _, err := l.Load(key); !errors.Is(err, ErrSyntax) {
			t.Errorf("filesystem %q: %v", key, err)
		}
		if l.Exists(key) {
			t.Errorf("invalid key exists: %q", key)
		}
	}
}

func TestLoaderMemory(t *testing.T) {
	m := map[string]string{"a.b": "initial", "blank": ""}
	l := MemoryLoader(m)
	m["a.b"] = "changed"
	s, err := l.Load("a.b")
	if err != nil || s.Text != "initial" || s.Name != "a.b" || s.Revision == "" {
		t.Fatalf("%+v %v", s, err)
	}
	if !l.Exists("blank") || l.Exists("missing") {
		t.Fatal("incorrect existence")
	}
	if _, err := l.Load("missing"); !errors.Is(err, ErrMissingView) {
		t.Fatal(err)
	}
}

func TestLoaderFSAndChain(t *testing.T) {
	root := FSLoader(fstest.MapFS{"vendor/pkg/a/b.blade.html": {Data: []byte("override")}})
	fallback := MemoryLoader(map[string]string{"a.b": "namespace", "c": "fallback"})
	l := ChainLoader([]Loader{root}, map[string]Loader{"pkg": fallback})
	for _, c := range []struct{ key, value string }{{"pkg::a.b", "override"}, {"pkg::c", "fallback"}} {
		s, err := l.Load(c.key)
		if err != nil || s.Text != c.value || !l.Exists(c.key) {
			t.Fatalf("%+v %v", s, err)
		}
	}
	if _, err := l.Load("pkg::missing"); !errors.Is(err, ErrMissingView) {
		t.Fatal(err)
	}
	if _, err := l.Load("../bad"); !errors.Is(err, ErrSyntax) {
		t.Fatal(err)
	}
}

func TestLoaderDirReload(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "page.blade.html")
	put := func(s string, sec int64) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		mtime := time.Unix(sec, 0)
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	load := func(l Loader) Source {
		t.Helper()
		s, err := l.Load("page")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	frozen, live := DirLoader(d, false), DirLoader(d, true)
	put("one", 1)
	f1, v1 := load(frozen), load(live)
	put("two", 2)
	v2 := load(live)
	if v2.Text != "two" || v2.Revision == v1.Revision || load(frozen) != f1 {
		t.Fatal(f1, v1, v2)
	}
	put("three", 2)
	v3 := load(live)
	if v3.Revision == v2.Revision || v3.Text != "three" {
		t.Fatal(v3)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if live.Exists("page") || !frozen.Exists("page") {
		t.Fatal("incorrect reload existence")
	}
}

func FuzzValidateViewName(f *testing.F) {
	f.Add("namespace::account.detail")
	f.Add("C:\\bad")
	f.Add("x::..")
	f.Fuzz(func(t *testing.T, key string) {
		if ValidateViewName(key) != nil {
			l := FSLoader(mustNotOpen{})
			if _, err := l.Load(key); !errors.Is(err, ErrSyntax) || l.Exists(key) {
				t.Fatalf("invalid key resolved: %q, %v", key, err)
			}
			return
		}
		if !fs.ValidPath(viewPath(key)) {
			t.Fatalf("accepted key creates an invalid path: %q", key)
		}
	})
}

type countingFS struct {
	fs.FS
	bytesRead int
}

func (f *countingFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return countingFile{File: file, bytesRead: &f.bytesRead}, nil
}

type countingFile struct {
	fs.File
	bytesRead *int
}

func (f countingFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	*f.bytesRead += n
	return n, err
}

func TestBoundedSourceReads(t *testing.T) {
	files := &countingFS{FS: fstest.MapFS{
		"exact.blade.html": {Data: []byte("1234")},
		"above.blade.html": {Data: []byte("12345")},
		"large.blade.html": {Data: make([]byte, testSourceSize)},
	}}
	fsys := FSLoader(files)
	chain := ChainLoader([]Loader{fsys, MemoryLoader(map[string]string{"above": "no fallback"})}, map[string]Loader{
		"pkg": ChainLoader([]Loader{fsys}, nil),
	})
	cfg := config{limits: defaultLimits(), loader: chain}
	MaxSourceBytes(4)(&cfg)
	for _, test := range []struct {
		key       string
		read      int
		oversized bool
	}{
		{"exact", 4, false},
		{"above", 5, true},
		{"large", 5, true},
		{"pkg::large", 5, true},
	} {
		files.bytesRead = 0
		src, err := cfg.loadView(test.key)
		if test.oversized && (!errors.Is(err, ErrLimit) || src != (Source{})) ||
			!test.oversized && (err != nil || src.Text != "1234") || files.bytesRead != test.read {
			t.Errorf("%s: text length %d, err %v, bytes read %d", test.key, len(src.Text), err, files.bytesRead)
		}
	}
	files.bytesRead = 0
	if _, err := fsys.Load("large"); !errors.Is(err, ErrLimit) || files.bytesRead != 4<<20+1 {
		t.Fatalf("standalone limit: read %d, error %v", files.bytesRead, err)
	}
	MaxSourceBytes(math.MaxInt)(&cfg)
	if src, err := cfg.loadView("exact"); err != nil || src.Text != "1234" {
		t.Fatalf("maximum int limit: %+v, %v", src, err)
	}

	// A custom Loader remains compatible and gets the same post-load check.
	cfg.loader = struct{ Loader }{MemoryLoader(map[string]string{"custom": "12345"})}
	MaxSourceBytes(4)(&cfg)
	if _, err := cfg.loadView("custom"); !errors.Is(err, ErrLimit) {
		t.Fatalf("custom loader: %v", err)
	}
}

const testSourceSize = 4<<20 + 10

func TestDirLoaderDoesNotCacheOversizedSource(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "page.blade.html")
	l := DirLoader(d, false).(*dirLoader)
	put := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("12345")
	if _, err := l.loadLimited("page", 4); !errors.Is(err, ErrLimit) || len(l.cache) != 0 {
		t.Fatalf("oversized load: error %v, cache %+v", err, l.cache)
	}
	put("1234")
	if src, err := l.loadLimited("page", 4); err != nil || src.Text != "1234" || len(l.cache) != 1 {
		t.Fatalf("exact-limit load: %+v, %v", src, err)
	}
	if _, err := l.loadLimited("page", 3); !errors.Is(err, ErrLimit) {
		t.Fatalf("cached source bypassed lower limit: %v", err)
	}
}

func TestDirLoaderSymlinkContainment(t *testing.T) {
	d, outside := t.TempDir(), t.TempDir()
	put := func(p string) {
		t.Helper()
		if err := os.WriteFile(p, []byte("secret"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(outside, "page.blade.html")
	put(file)
	put(filepath.Join(d, "page.blade.html"))
	link := func(target, path string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(d, path)); err != nil {
			t.Fatal(err)
		}
	}
	link(file, "direct.blade.html")
	relative, err := filepath.Rel(d, outside)
	if err != nil {
		t.Fatal(err)
	}
	link(relative, "linked")
	link("page.blade.html", "inside.blade.html")
	for _, reload := range []bool{false, true} {
		l := DirLoader(d, reload)
		for _, key := range []string{"direct", "linked.page"} {
			if src, err := l.Load(key); err == nil || src != (Source{}) || l.Exists(key) {
				t.Errorf("symlink escape via %q, reload %t: %+v, %v", key, reload, src, err)
			}
		}
		if _, err := l.Load("inside"); err != nil || !l.Exists("inside") {
			t.Fatalf("internal symlink should resolve: %v", err)
		}
		// A warm cache must not make an escaping symlink look resolvable.
		if err := os.Remove(filepath.Join(d, "inside.blade.html")); err != nil {
			t.Fatal(err)
		}
		link(file, "inside.blade.html")
		if _, err := l.Load("inside"); err == nil || l.Exists("inside") {
			t.Errorf("symlink escape via cached key, reload %t: %v", reload, err)
		}
		if err := os.Remove(filepath.Join(d, "inside.blade.html")); err != nil {
			t.Fatal(err)
		}
		link("page.blade.html", "inside.blade.html")
	}
}
