package migrate

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/bowerbird-si/goblade/internal/migrate/php"
)

// Config declares facts about the destination Go application.
type Config struct {
	Types      map[string]string `toml:"types"`
	Shared     map[string]string `toml:"shared"`
	Helpers    map[string]string `toml:"helpers"`
	Classes    map[string]string `toml:"classes"`
	Extensions map[string]string `toml:"extensions"`
	Renames    Renames           `toml:"renames"`
}

// Renames maps directive, tag namespace and attribute names.
type Renames struct {
	Directives map[string]string `toml:"directives"`
	Tags       map[string]string `toml:"tags"`
	Attributes map[string]string `toml:"attributes"`
}

func decodeConfig(body []byte, preset string) (Config, error) {
	var c Config
	if len(body) > 0 {
		meta, err := toml.Decode(string(body), &c)
		if err != nil {
			return c, err
		}
		if unknown := meta.Undecoded(); len(unknown) > 0 {
			return c, fmt.Errorf("unknown config key %s", unknown[0])
		}
	}
	switch preset {
	case "":
	case "livewire":
		if c.Renames.Directives == nil {
			c.Renames.Directives = map[string]string{}
		}
		for _, suffix := range []string{"", "Styles", "Scripts", "ScriptConfig"} {
			from := "livewire" + suffix
			if _, ok := c.Renames.Directives[from]; !ok {
				c.Renames.Directives[from] = "gowire" + suffix
			}
		}
		if c.Renames.Tags == nil {
			c.Renames.Tags = map[string]string{}
		}
		if _, ok := c.Renames.Tags["livewire"]; !ok {
			c.Renames.Tags["livewire"] = "gowire"
		}
		// Gowire uses the wire:* client attributes, so leave those intact.
	default:
		return c, fmt.Errorf("unknown migration preset %q", preset)
	}
	for _, m := range []map[string]string{c.Types, c.Shared} {
		for k, v := range m {
			if !pathName(k) || !words("bool int float string list map collection html attributes date any")[v] {
				return c, fmt.Errorf("invalid type hint %q = %q", k, v)
			}
		}
	}
	for k, v := range c.Helpers {
		if k == "" || !pathName(v) {
			return c, fmt.Errorf("invalid helper mapping %q = %q", k, v)
		}
	}
	for k, v := range c.Classes {
		if k == "" || !pathName(v) {
			return c, fmt.Errorf("invalid class mapping %q = %q", k, v)
		}
	}
	for k, v := range c.Extensions {
		if !php.Identifier(k) || v != "" && !php.Identifier(v) {
			return c, fmt.Errorf("invalid extension %q = %q", k, v)
		}
	}
	for k, v := range c.Renames.Directives {
		if !php.Identifier(k) || !php.Identifier(v) {
			return c, fmt.Errorf("invalid directive rename %q = %q", k, v)
		}
	}
	for _, m := range []map[string]string{c.Renames.Tags, c.Renames.Attributes} {
		for k, v := range m {
			if !tagName(k) || !tagName(v) {
				return c, fmt.Errorf("invalid markup rename %q = %q", k, v)
			}
		}
	}
	return c, nil
}

func pathName(s string) bool {
	for part := range strings.SplitSeq(s, ".") {
		if !php.Identifier(part) {
			return false
		}
	}
	return true
}
func tagName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_:.", c) {
			return false
		}
	}
	return true
}
