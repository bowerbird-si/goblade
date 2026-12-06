package goblade_test

import (
	"fmt"

	"github.com/bowerbird-si/goblade"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	views := goblade.MemoryLoader(map[string]string{
		"welcome": "<p>Hello {{ name }}</p>",
	})
	engine := goblade.New(goblade.WithLoader(views))
	output, err := engine.Render("welcome", map[string]any{"name": "Jane & Sam"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <p>Hello Jane &amp; Sam</p>
}

func ExampleNewEnvironment() {
	views := goblade.MemoryLoader(map[string]string{"home": "Hello {{ name }}"})
	env := goblade.NewEnvironment(goblade.WithLoader(views))
	output, err := env.Render("home", map[string]any{"name": "Go & Blade"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: Hello Go &amp; Blade
}

func ExampleEngine_RenderString() {
	env := goblade.NewEnvironment(goblade.MaxOutputBytes(1024))
	output, err := env.RenderString(`<p>{{ user?.Name ?? "Guest" }}</p>`, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <p>Guest</p>
}

func ExampleTrustedHTML() {
	env := goblade.New()
	data := map[string]any{
		"badge": goblade.TrustedHTML("<strong>New</strong>"), // Application-owned markup.
		"label": "<em>Account</em>",                          // Untrusted text.
	}
	output, err := env.RenderString("{{ badge }} {{ label }}", data)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <strong>New</strong> &lt;em&gt;Account&lt;/em&gt;
}

func ExampleNewAttributeBag() {
	bag, err := goblade.NewAttributeBag(goblade.Attribute{Name: "class", Value: "active"})
	if err != nil {
		fmt.Println(err)
		return
	}
	bag, err = bag.Merge(goblade.Attributes{{Name: "class", Value: "card"}}, true)
	if err != nil {
		fmt.Println(err)
		return
	}
	bag, err = bag.InsertBound("title", `"Go" & Blade`)
	if err != nil {
		fmt.Println(err)
		return
	}
	markup, err := bag.RenderHTML()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("<div %s></div>\n", markup)
	// Output: <div class="card active" title="&quot;Go&quot; &amp; Blade"></div>
}

func ExampleEngine_RenderFragment() {
	env := goblade.NewEnvironment(goblade.WithLoader(goblade.MemoryLoader(map[string]string{
		"cart": `<header>Shop</header>@fragment('item')<b>{{ item }}</b>@endfragment()<footer>Cart</footer>`,
	})))
	output, err := env.RenderFragment("cart", "item", map[string]any{"item": "Pen & Paper"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(output)
	// Output: <b>Pen &amp; Paper</b>
}
