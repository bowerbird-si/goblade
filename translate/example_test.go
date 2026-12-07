package translate_test

import (
	"context"
	"fmt"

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
