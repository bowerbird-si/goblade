package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bowerbird-si/goblade/internal/migrate/php"
)

// Lang exports static Laravel translations as JSON without running PHP.
func Lang(ctx context.Context, source, output string) error {
	src, dst, skip, err := openRoots(source, output)
	if err != nil {
		return err
	}
	defer src.Close()
	defer dst.Close()
	written := map[string]bool{}
	total := 0
	return walk(ctx, src, skip, func(name string) error {
		parts := strings.Split(name, "/")
		phpFile := strings.HasSuffix(name, ".php") && (len(parts) == 2 && parts[0] != "vendor" || len(parts) == 4 && parts[0] == "vendor")
		jsonFile := strings.HasSuffix(name, ".json") && len(parts) == 1
		if !phpFile && !jsonFile {
			return nil
		}
		b, err := read(src, name, MaxSourceBytes)
		if err != nil {
			return err
		}
		total += len(b)
		if total > maxTotalBytes {
			return fmt.Errorf("catalogue input total exceeds %d bytes", maxTotalBytes)
		}
		if !utf8.Valid(b) {
			return fmt.Errorf("%s:1: catalogue is not UTF-8", name)
		}
		target := name
		if phpFile {
			target = strings.TrimSuffix(name, ".php") + ".json"
			source := string(b)
			b, err = langPHP(source)
			if err != nil {
				line := 1
				var e *php.Error
				if errors.As(err, &e) {
					line = strings.Count(source[:min(e.Offset, len(source))], "\n") + 1
				}
				return fmt.Errorf("%s:%d: %w", name, line, err)
			}
		} else if strings.TrimSpace(string(b)) == "" || !json.Valid(b) || strings.TrimSpace(string(b))[0] != '{' {
			return fmt.Errorf("%s:1: expected a valid JSON dictionary", name)
		}
		if written[target] {
			return fmt.Errorf("duplicate catalogue destination %s", target)
		}
		written[target] = true
		return atomicWrite(dst, target, b)
	})
}

func langPHP(body string) ([]byte, error) {
	start := 0
	if strings.HasPrefix(body, "\ufeff") {
		start = 3
	}
	if !strings.HasPrefix(body[start:], "<?php") {
		return nil, &php.Error{Detail: "expected <?php opening tag"}
	}
	start += 5
	trimmed := strings.TrimSpace(body[start:])
	stop := len(body)
	if strings.HasSuffix(trimmed, "?>") {
		stop = strings.LastIndex(body, "?>")
	}
	node, err := php.Catalogue(body[start:stop])
	if err == nil && node.Kind != "array" {
		err = &php.Error{Offset: node.At, Detail: "translation PHP must return an array"}
	}
	var result any
	if err == nil {
		result, err = static(node, true)
	}
	if err != nil {
		var e *php.Error
		if errors.As(err, &e) {
			return nil, &php.Error{Offset: e.Offset + start, Detail: e.Detail}
		}
		return nil, err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err = enc.Encode(result)
	return b.Bytes(), err
}
func static(n *php.Node, dictionary bool) (any, error) {
	fail := func(s string) (any, error) { return nil, &php.Error{Offset: n.At, Detail: s} }
	switch n.Kind {
	case "literal":
		switch strings.ToLower(n.Text) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		default:
			return nil, nil
		}
	case "string", "here":
		s, e := php.DecodeString(n.Text, n.Kind == "here", false)
		if e != nil {
			return fail(e.Error())
		}
		if !utf8.ValidString(s[0]) {
			return fail("translation string is not UTF-8")
		}
		return s[0], nil
	case "number":
		s, _, e := number(n.Text)
		if e != nil {
			return fail(e.Error())
		}
		return json.Number(s), nil
	case "group":
		return static(n.Args[0], dictionary)
	case "unary":
		if n.Text != "+" && n.Text != "-" {
			break
		}
		v, e := static(n.Args[0], false)
		if e != nil {
			return nil, e
		}
		if x, ok := v.(json.Number); ok {
			s := string(x)
			if n.Text == "-" {
				if strings.HasPrefix(s, "-") {
					s = s[1:]
				} else {
					s = "-" + s
				}
			}
			return json.Number(s), nil
		}
		return fail("expected numeric literal after sign")
	case "binary":
		if n.Text != "." {
			break
		}
		l, e := static(n.Args[0], false)
		if e != nil {
			return nil, e
		}
		r, e := static(n.Args[1], false)
		if e != nil {
			return nil, e
		}
		a, ok := l.(string)
		b, ok2 := r.(string)
		if !ok || !ok2 {
			return fail("translation concatenation requires strings")
		}
		return a + b, nil
	case "array":
		var index int64
		seenIndex := false
		dict := map[string]any{}
		var order []string
		for _, a := range n.Args {
			key, val := "", a
			if a.Kind == "pair" {
				k, e := static(a.Args[0], false)
				if e != nil {
					return nil, e
				}
				val = a.Args[1]
				switch v := k.(type) {
				case string:
					key = v
				case bool:
					if v {
						key = "1"
					} else {
						key = "0"
					}
				case nil:
					key = ""
				case json.Number:
					i, e := v.Int64()
					if e != nil {
						f, e2 := v.Float64()
						if e2 != nil || f < math.MinInt64 || f >= math.MaxInt64 {
							return fail("translation array key outside integer range")
						}
						i = int64(f)
					}
					key = strconv.FormatInt(i, 10)
				default:
					return fail("non-scalar translation array key")
				}
			} else {
				key = strconv.FormatInt(index, 10)
			}
			if j, e := strconv.ParseInt(key, 10, 64); e == nil && strconv.FormatInt(j, 10) == key && (!seenIndex || j >= index) {
				if j == math.MaxInt64 {
					return fail("translation array index overflow")
				}
				index = j + 1
				seenIndex = true
			}
			item, e := static(val, false)
			if e != nil {
				return nil, e
			}
			if _, exists := dict[key]; !exists {
				order = append(order, key)
			}
			dict[key] = item
		}
		if !dictionary {
			items := make([]any, 0, len(order))
			for i, k := range order {
				if k != strconv.Itoa(i) {
					return dict, nil
				}
				items = append(items, dict[k])
			}
			return items, nil
		}
		return dict, nil
	}
	return fail("dynamic or unsupported PHP in translation catalogue")
}
