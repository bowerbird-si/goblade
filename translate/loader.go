package translate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxFileBytes = 2 << 20
	maxTreeBytes = 32 << 20
	maxEntries   = 16_384
	maxDirDepth  = 32
	maxJSONDepth = 512
)

type orderedObject struct {
	entries []Entry
	index   map[string]int
}

type catalogKey struct{ locale, namespace, group string }
type catalog map[catalogKey]any

// MemoryLoader holds JSON-shaped maps or slices by slash-separated paths relative
// to lang, e.g. MemoryLoader{"en.json": map[string]any{"Welcome": "Hello"}}.
// New snapshots this data so later mutations do not affect lookup.
type MemoryLoader map[string]any

// New builds a translator from in-memory dictionaries, e.g. New("nl", "en", files).
// Pass nil to translate literal message keys without any dictionaries.
func New(locale, fallback string, files MemoryLoader) (*Translator, error) {
	out := &Translator{locale: locale, fallback: fallback, files: make(catalog)}
	if len(files) > maxEntries {
		return nil, errors.New("too many translation dictionaries")
	}
	total := 0
	for name, content := range files {
		raw, err := json.Marshal(content)
		if err != nil {
			return nil, fmt.Errorf("translation file %q: %w", name, err)
		}
		total += len(raw)
		if err := out.files.add(name, raw, total); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// LoadDir snapshots regular JSON files beneath langDir, e.g. LoadDir("lang", "nl", "en").
// An absent directory is an empty dictionary. Symlinks below the root are skipped.
// Each file is limited to 2 MiB and the tree to 32 MiB of JSON and 16,384 entries.
func LoadDir(langDir, locale, fallback string) (*Translator, error) {
	out := &Translator{locale: locale, fallback: fallback, files: make(catalog)}
	root, err := os.OpenRoot(langDir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	total, entries := 0, 0
	var walk func(string, int) error
	walk = func(dir string, depth int) error {
		if depth > maxDirDepth {
			return errors.New("translation directory depth limit exceeded")
		}
		d, err := root.Open(filepath.FromSlash(dir))
		if err != nil {
			return err
		}
		defer d.Close()
		for {
			list, err := d.ReadDir(128)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			for _, e := range list {
				entries++
				if entries > maxEntries {
					return errors.New("translation directory entry limit exceeded")
				}
				name := path.Join(dir, e.Name())
				switch {
				case e.IsDir():
					if err := walk(name, depth+1); err != nil {
						return err
					}
				case e.Type().IsRegular() && strings.HasSuffix(name, ".json"):
					if _, ok := dictionaryPath(name); !ok {
						continue
					}
					raw, err := readDictionary(root, name, min(maxFileBytes, maxTreeBytes-total))
					if err != nil {
						return fmt.Errorf("translation file %q: %w", name, err)
					}
					total += len(raw)
					if err := out.files.add(name, raw, total); err != nil {
						return err
					}
				}
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
		}
	}
	if err := walk(".", 0); err != nil {
		return nil, err
	}
	return out, nil
}

func readDictionary(root *os.Root, name string, limit int) ([]byte, error) {
	native := filepath.FromSlash(name)
	info, err := root.Lstat(native)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular translation file")
	}
	f, err := root.Open(native)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("translation file changed while opening")
	}
	if opened.Size() > int64(limit) {
		return nil, errors.New("translation source byte limit exceeded")
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if len(raw) > limit {
		return nil, errors.New("translation source byte limit exceeded")
	}
	return raw, err
}

func (c catalog) add(name string, raw []byte, total int) error {
	id, ok := dictionaryPath(name)
	if !ok {
		return fmt.Errorf("invalid translation dictionary path %q", name)
	}
	if len(raw) > maxFileBytes || total > maxTreeBytes {
		return fmt.Errorf("translation file %q exceeds source byte limit", name)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	lines, err := decodeOrderedJSON(d, 0)
	if err != nil {
		return fmt.Errorf("translation file %q: %w", name, err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("translation file %q contains trailing data", name)
	}
	switch lines.(type) {
	case *orderedObject, []any:
		c[id] = lines
		return nil
	default:
		return fmt.Errorf("translation file %q must contain a JSON object or array", name)
	}
}

func decodeOrderedJSON(d *json.Decoder, depth int) (any, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	return decodeOrderedToken(d, tok, depth)
}

func decodeOrderedToken(d *json.Decoder, tok json.Token, depth int) (any, error) {
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	if depth >= maxJSONDepth {
		return nil, errors.New("translation JSON nesting limit exceeded")
	}
	switch delim {
	case '{':
		obj := &orderedObject{index: make(map[string]int)}
		for d.More() {
			kTok, err := d.Token()
			if err != nil {
				return nil, err
			}
			key, ok := kTok.(string)
			if !ok {
				return nil, errors.New("expected JSON object key")
			}
			val, err := decodeOrderedJSON(d, depth+1)
			if err != nil {
				return nil, err
			}
			if idx, exists := obj.index[key]; exists {
				obj.entries[idx].Value = val
			} else {
				obj.index[key] = len(obj.entries)
				obj.entries = append(obj.entries, Entry{Key: key, Value: val})
			}
		}
		if _, err := d.Token(); err != nil {
			return nil, err
		}
		return obj, nil
	case '[':
		arr := make([]any, 0)
		for d.More() {
			val, err := decodeOrderedJSON(d, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		if _, err := d.Token(); err != nil {
			return nil, err
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

func dictionaryPath(name string) (catalogKey, bool) {
	stem, ok := strings.CutSuffix(name, ".json")
	if !ok || !fs.ValidPath(stem) || stem == "." || strings.ContainsAny(stem, "\\:\x00*") {
		return catalogKey{}, false
	}
	parts := strings.Split(stem, "/")
	switch {
	case parts[0] == "vendor" && len(parts) >= 4:
		return catalogKey{parts[2], parts[1], strings.Join(parts[3:], "/")}, true
	case parts[0] == "vendor":
		return catalogKey{}, false
	case len(parts) == 1:
		return catalogKey{parts[0], "*", "*"}, true
	default:
		return catalogKey{parts[0], "*", strings.Join(parts[1:], "/")}, true
	}
}
