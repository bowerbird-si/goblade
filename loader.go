package goblade

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"strings"
	"sync"

	"github.com/bowerbird-si/goblade/internal/lexer"
)

// Source is an immutable view revision. Loaders should change Revision when Text changes.
type Source struct {
	// Name is the diagnostic filename.
	Name string
	// Text is the original source.
	Text string
	// Revision identifies the source version within the loader.
	Revision string
}

// Loader resolves logical view keys such as "account.profile".
type Loader interface {
	// Load returns a source or an error matching ErrMissingView when absent.
	Load(key string) (Source, error)
	// Exists reports whether the key resolves to a view.
	Exists(key string) bool
}

// ValidateViewName accepts a name such as "pkg::account.profile".
func ValidateViewName(key string) error {
	if !lexer.ValidViewName(key) {
		return invalidView(key)
	}
	return nil
}

// ValidateComponentName checks a static component reference such as "pkg::ui.button".
func ValidateComponentName(key string) error { return ValidateViewName(key) }

func invalidView(key string) error {
	return &Error{Kind: ErrSyntax, Message: fmt.Sprintf("invalid view or component name %q", key)}
}

func missingView(key string) error {
	return &Error{Kind: ErrMissingView, View: key}
}

// MemoryLoader snapshots a map of logical keys, for example {"home": "<h1>Home</h1>"}.
func MemoryLoader(views map[string]string) Loader {
	l := make(memoryLoader, len(views))
	for key, value := range views {
		l[key] = value
	}
	return l
}

type memoryLoader map[string]string

func (m memoryLoader) Load(key string) (Source, error) {
	return m.loadLimited(key, lexer.DefaultMaxSourceBytes)
}

func (m memoryLoader) loadLimited(key string, limit int) (Source, error) {
	if err := ValidateViewName(key); err != nil {
		return Source{}, err
	}
	if s, ok := m[key]; ok {
		if len(s) > limit {
			return Source{}, sourceLimit(key)
		}
		return Source{Name: key, Text: s, Revision: fmt.Sprintf("%x", sha256.Sum256([]byte(s)))}, nil
	}
	return Source{}, missingView(key)
}
func (m memoryLoader) Exists(key string) bool {
	if ValidateViewName(key) != nil {
		return false
	}
	_, ok := m[key]
	return ok
}

const viewSuffix = ".blade.html"

func viewPath(key string) string {
	ns, local, qualified := strings.Cut(key, "::")
	if !qualified {
		local = ns
	}
	name := strings.ReplaceAll(local, ".", "/") + viewSuffix
	if qualified {
		name = path.Join("vendor", ns, name)
	}
	return name
}

// FSLoader resolves keys in a confined fs.FS, such as embed.FS or an open
// os.Root's FS. It opens "account/profile.blade.html" for "account.profile".
// Standalone loads use the default 4 MiB limit.
func FSLoader(files fs.FS) Loader { return fsLoader{files: files} }

type fsLoader struct{ files fs.FS }

func (l fsLoader) Load(key string) (Source, error) {
	return l.loadLimited(key, lexer.DefaultMaxSourceBytes)
}

func (l fsLoader) loadLimited(key string, limit int) (Source, error) {
	if err := ValidateViewName(key); err != nil {
		return Source{}, err
	}
	name := viewPath(key)
	f, err := l.files.Open(name)
	if err != nil {
		return Source{}, loadError(key, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Source{}, loadError(key, err)
	}
	if !info.Mode().IsRegular() {
		return Source{}, missingView(key)
	}
	data, err := readSource(key, f, limit)
	if err != nil {
		return Source{}, err
	}
	return Source{Name: name, Text: string(data), Revision: fmt.Sprintf("%x", sha256.Sum256(data))}, nil
}
func (l fsLoader) Exists(key string) bool {
	if ValidateViewName(key) != nil {
		return false
	}
	info, err := fs.Stat(l.files, viewPath(key))
	return err == nil && info.Mode().IsRegular()
}

func loadError(key string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return missingView(key)
	}
	return fmt.Errorf("load view %q: %w", key, err)
}

func sourceLimit(key string) error {
	return &Error{Kind: ErrLimit, View: key, Message: "template source limit exceeded"}
}

func readSource(key string, f io.Reader, limit int) ([]byte, error) {
	n := int64(limit)
	if n < math.MaxInt64 {
		n++
	}
	data, err := io.ReadAll(io.LimitReader(f, n))
	if len(data) > limit {
		return nil, sourceLimit(key)
	}
	if err != nil {
		return nil, loadError(key, err)
	}
	return data, nil
}

type limitedLoader interface {
	loadLimited(key string, limit int) (Source, error)
}

func loadSource(loader Loader, key string, limit int) (Source, error) {
	if l, ok := loader.(limitedLoader); ok {
		return l.loadLimited(key, limit)
	}
	src, err := loader.Load(key)
	if err == nil && len(src.Text) > limit {
		return Source{}, sourceLimit(key)
	}
	return src, err
}

// DirLoader loads confined views under dir with a default 4 MiB limit.
// With reload true, changes to mtime or size invalidate a cached view.
func DirLoader(dir string, reload bool) Loader {
	return &dirLoader{dir: dir, reload: reload, cache: make(map[string]Source)}
}

type dirLoader struct {
	dir    string
	reload bool
	mu     sync.Mutex
	cache  map[string]Source
}

func (l *dirLoader) Load(key string) (Source, error) {
	return l.loadLimited(key, lexer.DefaultMaxSourceBytes)
}

func (l *dirLoader) loadLimited(key string, limit int) (Source, error) {
	if err := ValidateViewName(key); err != nil {
		return Source{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cached, ok := l.cache[key]
	root, err := os.OpenRoot(l.dir)
	if err != nil {
		return Source{}, loadError(key, err)
	}
	defer root.Close()
	name := viewPath(key)
	if ok && !l.reload {
		// Serve the frozen revision, including after deletion, but do not
		// resolve a path that now fails confinement or permission checks.
		if _, err := root.Stat(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Source{}, loadError(key, err)
		}
		return checkCachedSource(key, cached, limit)
	}
	f, err := root.Open(name)
	if err != nil {
		return Source{}, loadError(key, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Source{}, loadError(key, err)
	}
	if !info.Mode().IsRegular() {
		return Source{}, missingView(key)
	}
	rev := fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
	if ok && cached.Revision == rev {
		return checkCachedSource(key, cached, limit)
	}
	data, err := readSource(key, f, limit)
	if err != nil {
		return Source{}, err
	}
	s := Source{Name: name, Text: string(data), Revision: rev}
	l.cache[key] = s
	return s, nil
}

func checkCachedSource(key string, cached Source, limit int) (Source, error) {
	if len(cached.Text) > limit {
		return Source{}, sourceLimit(key)
	}
	return cached, nil
}

func (l *dirLoader) Exists(key string) bool {
	if ValidateViewName(key) != nil {
		return false
	}
	root, err := os.OpenRoot(l.dir)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Stat(viewPath(key))
	if !l.reload && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		l.mu.Lock()
		_, cached := l.cache[key]
		l.mu.Unlock()
		if cached {
			return true
		}
	}
	return err == nil && info.Mode().IsRegular()
}

// ChainLoader searches roots in order, then resolves "pkg::view" through namespaces["pkg"] as "view".
// Roots resolve the full qualified key first, allowing FS roots to serve "vendor/pkg/view.blade.html".
func ChainLoader(roots []Loader, namespaces map[string]Loader) Loader {
	ns := make(map[string]Loader, len(namespaces))
	for k, l := range namespaces {
		ns[k] = l
	}
	return chainLoader{roots: append([]Loader(nil), roots...), namespaces: ns}
}

type chainLoader struct {
	roots      []Loader
	namespaces map[string]Loader
}

func (l chainLoader) Load(key string) (Source, error) {
	return l.loadLimited(key, lexer.DefaultMaxSourceBytes)
}

func (l chainLoader) loadLimited(key string, limit int) (Source, error) {
	if err := ValidateViewName(key); err != nil {
		return Source{}, err
	}
	for _, root := range l.roots {
		if root == nil {
			continue
		}
		src, err := loadSource(root, key, limit)
		if !errors.Is(err, ErrMissingView) {
			return src, err
		}
	}
	if ns, local, ok := strings.Cut(key, "::"); ok && l.namespaces[ns] != nil {
		src, err := loadSource(l.namespaces[ns], local, limit)
		if !errors.Is(err, ErrMissingView) {
			return src, err
		}
	}
	return Source{}, missingView(key)
}
func (l chainLoader) Exists(key string) bool {
	if ValidateViewName(key) != nil {
		return false
	}
	for _, root := range l.roots {
		if root != nil && root.Exists(key) {
			return true
		}
	}
	ns, local, ok := strings.Cut(key, "::")
	return ok && l.namespaces[ns] != nil && l.namespaces[ns].Exists(local)
}
