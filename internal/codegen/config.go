// Package codegen implements the goblade build command.
package codegen

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/bowerbird-si/goblade/internal/bladetransform"
	"github.com/bowerbird-si/goblade/internal/expr"
	"github.com/bowerbird-si/goblade/internal/lexer"
	"github.com/bowerbird-si/goblade/internal/span"
)

// Config configures a catalog build.
type Config struct {
	Views, Out, Package, Dir, ConfigFile, GOOS, GOARCH string
	PrependViews                                       []string
	Tags, Packages                                     []string
	MaxSourceBytes, MaxParseDepth                      int
	Check, Prune                                       bool
}

type buildRules struct {
	Laravel          bool
	VerifyTransforms bool     `toml:"verify_transforms"`
	AllowInvalid     bool     `toml:"allow_invalid"`
	PrependViews     []string `toml:"prepend_views"`
	Directives       map[string]string
	Regions          map[string]string
	Conditions       []string
	Namespaces       map[string]string
	Components       map[string]string
	Models           map[string]map[string]string
	Replace          []replacement
}

type replacement struct{ Find, With string }

func readRules(raw []byte) (buildRules, error) {
	var r buildRules
	meta, err := toml.Decode(string(raw), &r)
	if err == nil && len(meta.Undecoded()) > 0 {
		err = fmt.Errorf("unknown build config key %s", meta.Undecoded()[0])
	}
	if err != nil {
		return r, err
	}
	for _, x := range r.Replace {
		if x.Find == "" {
			return r, fmt.Errorf("replacement find must not be empty")
		}
	}
	return r, nil
}

func (c *Config) defaults() {
	if c.MaxSourceBytes == 0 {
		c.MaxSourceBytes = lexer.DefaultMaxSourceBytes
	}
	if c.MaxParseDepth == 0 {
		c.MaxParseDepth = expr.DefaultMaxDepth
	}
	if c.GOOS == "" {
		c.GOOS = runtime.GOOS
	}
	if c.GOARCH == "" {
		c.GOARCH = runtime.GOARCH
	}
}

func (r buildRules) grammar() *lexer.Table {
	t := new(lexer.Table)
	for _, n := range keys(r.Directives) {
		end := r.Directives[n]
		if end == "" {
			t.RegisterDirective(n, true)
		} else {
			t.RegisterBlock(n, end, true)
		}
	}
	for _, n := range keys(r.Regions) {
		t.RegisterRegion(n, r.Regions[n], true)
	}
	for _, n := range r.Conditions {
		t.RegisterCondition(n)
	}
	for n, p := range r.Namespaces {
		t.RegisterTagNamespace(n, p)
	}
	return t
}

func (r buildRules) transform(source string, limit int) (string, []span.Anchor, error) {
	text := source
	var anchors []span.Anchor
	apply := func(edits []bladetransform.Edit) error {
		if len(edits) == 0 {
			return nil
		}
		size := len(text)
		for _, e := range edits {
			// Preflight without ever allocating an oversized transformed view.
			delta := len(e.Text) - (e.End - e.Start)
			if delta > 0 && delta > limit-size {
				return fmt.Errorf("transformed template source limit exceeded")
			}
			size += delta
		}
		next := make([]span.Anchor, 0, len(anchors)+min(len(edits), 1024)*2+1)
		i, prior, out := 0, 0, 0
		piece := func(end int) {
			a := originalAnchor(anchors, prior)
			a.Generated = out
			next = appendAnchor(next, a)
			for i < len(anchors) && anchors[i].Generated <= prior {
				i++
			}
			for i < len(anchors) && anchors[i].Generated < end {
				a := anchors[i]
				a.Generated = out + a.Generated - prior
				next = appendAnchor(next, a)
				i++
			}
			out += end - prior
		}
		for _, e := range edits {
			piece(e.Start)
			if e.Text != "" {
				a := originalAnchor(anchors, e.Start)
				next = appendAnchor(next, span.Anchor{Generated: out, Original: a.Original, Fixed: true})
				out += len(e.Text)
			}
			prior = e.End
		}
		piece(len(text))
		a := originalAnchor(anchors, len(text))
		a.Generated = out
		next = appendAnchor(next, a)
		text, anchors = bladetransform.Apply(text, edits), next
		return nil
	}
	for _, x := range r.Replace {
		var edits []bladetransform.Edit
		for i := 0; i < len(text); {
			j := strings.Index(text[i:], x.Find)
			if j < 0 {
				break
			}
			start := i + j
			i = start + len(x.Find)
			edits = append(edits, bladetransform.Edit{Start: start, End: i, Text: x.With})
		}
		if err := apply(edits); err != nil {
			return "", nil, err
		}
	}
	if r.Laravel {
		edits, err := bladetransform.Laravel(text)
		if err != nil {
			return "", nil, err
		}
		if err = apply(edits); err != nil {
			return "", nil, err
		}
	}
	return text, anchors, nil
}

func originalAnchor(as []span.Anchor, n int) span.Anchor {
	i, j := 0, len(as)
	for i < j {
		m := (i + j) / 2
		if as[m].Generated <= n {
			i = m + 1
		} else {
			j = m
		}
	}
	if i == 0 {
		return span.Anchor{Generated: n, Original: n}
	}
	a := as[i-1]
	if !a.Fixed {
		a.Original += n - a.Generated
	}
	a.Generated = n
	return a
}

func appendAnchor(as []span.Anchor, a span.Anchor) []span.Anchor {
	if n := len(as); n != 0 {
		p := as[n-1]
		if p.Generated == a.Generated {
			return appendAnchor(as[:n-1], a)
		}
		if p.Fixed == a.Fixed && (p.Fixed && p.Original == a.Original || !p.Fixed && p.Original+a.Generated-p.Generated == a.Original) {
			return as
		}
	}
	return append(as, a)
}
