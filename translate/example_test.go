package translate_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/bowerbird-si/goblade/translate"
)

func ExampleNew() {
	tr, err := translate.New("nl", "en", translate.MemoryLoader{
		"en/messages.json": map[string]any{
			"greeting": "Hello, :Name!",
			"items":    "{0} No items|{1} One item|[2,*] :count items",
		},
		"nl/messages.json": map[string]any{
			"greeting": "Hallo, :Name!",
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := context.Background()
	hello, _ := tr.Get(ctx, "messages.greeting", []translate.Replacement{{Key: "name", Value: "reader"}}, "")
	count, _ := tr.Choice(ctx, "messages.items", 3, nil, "")
	fmt.Println(hello)
	fmt.Println(count)
	// Output:
	// Hallo, Reader!
	// 3 items
}

func ExampleTranslator_GetOrderedValue() {
	tr, err := translate.New("en", "en", translate.MemoryLoader{
		"en/labels.json": map[string]any{
			"status": map[string]any{
				"open":   "Open (:owner)",
				"closed": "Closed (:Owner)",
			},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	v, err := tr.GetOrderedValue(context.Background(), "labels.status", []translate.Replacement{{Key: "owner", Value: "ops"}}, "")
	if err != nil {
		fmt.Println(err)
		return
	}
	if m, ok := v.(translate.OrderedMap); ok {
		fmt.Println(m.Len())
	}
	// Output:
	// 2
}

func ExampleLoadDir() {
	dir, err := os.MkdirTemp("", "goblade-lang-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "en.json"), []byte(`{"Ready":"Ready to ship"}`), 0600); err != nil {
		panic(err)
	}

	tr, err := translate.LoadDir(dir, "en", "en")
	if err != nil {
		panic(err)
	}
	line, err := tr.Get(context.Background(), "Ready", nil, "")
	if err != nil {
		panic(err)
	}
	fmt.Println(line)
	// Output: Ready to ship
}

func ExampleChoose() {
	line, err := translate.Choose("{0} Empty|{1} One item|[2,*] Many items", 2, "en")
	if err != nil {
		panic(err)
	}
	fmt.Println(line)
	// Output: Many items
}

func ExampleWithLocale() {
	ctx := translate.WithLocale(context.Background(), "nl")
	fmt.Println(translate.LocaleFromContext(ctx))
	// Output: nl
}

func ExampleTranslator_Get() {
	tr, err := translate.New("en", "en", translate.MemoryLoader{
		"en/messages.json": map[string]any{"greeting": "Hello, :Name!"},
	})
	if err != nil {
		panic(err)
	}
	line, err := tr.Get(context.Background(), "messages.greeting", []translate.Replacement{{Key: "name", Value: "reader"}}, "")
	if err != nil {
		panic(err)
	}
	fmt.Println(line)
	// Output: Hello, Reader!
}

func ExampleTranslator_Choice() {
	tr, err := translate.New("en", "en", translate.MemoryLoader{
		"en/messages.json": map[string]any{"items": "{0} Empty|{1} One item|[2,*] :count items"},
	})
	if err != nil {
		panic(err)
	}
	line, err := tr.Choice(context.Background(), "messages.items", 4, nil, "")
	if err != nil {
		panic(err)
	}
	fmt.Println(line)
	// Output: 4 items
}

func ExampleTranslator_Has() {
	tr, err := translate.New("nl", "en", translate.MemoryLoader{
		"en/messages.json": map[string]any{"ready": "Ready to ship"},
	})
	if err != nil {
		panic(err)
	}
	found, err := tr.Has(context.Background(), "messages.ready", "nl")
	if err != nil {
		panic(err)
	}
	fmt.Println(found)
	// Output: true
}

func ExampleTranslator_HasForLocale() {
	tr, err := translate.New("nl", "en", translate.MemoryLoader{
		"en/messages.json": map[string]any{"ready": "Ready to ship"},
	})
	if err != nil {
		panic(err)
	}
	found, err := tr.HasForLocale(context.Background(), "messages.ready", "nl")
	if err != nil {
		panic(err)
	}
	fmt.Println(found)
	// Output: false
}

func ExampleTranslator_GetValue() {
	tr, err := translate.New("en", "en", translate.MemoryLoader{
		"en/labels.json": map[string]any{
			"status": map[string]any{"open": "Open (:owner)", "closed": "Closed"},
		},
	})
	if err != nil {
		panic(err)
	}
	value, err := tr.GetValue(context.Background(), "labels.status", []translate.Replacement{{Key: "owner", Value: "team"}}, "")
	if err != nil {
		panic(err)
	}
	status := value.(map[string]any)
	fmt.Println(status["open"])
	fmt.Println(status["closed"])
	// Output:
	// Open (team)
	// Closed
}

func ExampleLocaleFromContext() {
	ctx := translate.WithLocale(context.Background(), "en_GB")
	fmt.Println(translate.LocaleFromContext(ctx))
	// Output: en_GB
}
