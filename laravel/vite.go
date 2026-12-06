package laravel

import (
	"fmt"
	"strings"

	"github.com/bowerbird-si/goblade"
	"github.com/bowerbird-si/goblade/internal/budget"
	"go.laravel.com/vite"
)

func renderVite(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
	f, err := directiveFacts(ctx)
	if err != nil {
		return goblade.HTML{}, err
	}
	if len(ctx.Args) == 0 || len(ctx.Args) > 2 {
		return goblade.HTML{}, fmt.Errorf("@vite expects entries and an optional registered build directory")
	}
	assets := vite.From(f.ctx)
	if len(ctx.Args) == 2 {
		name, ok := ctx.Args[1].Value.(string)
		if !ok || f.app.viteDirs[name] == nil {
			return goblade.HTML{}, fmt.Errorf("@vite build directory is not registered")
		}
		assets = f.app.viteDirs[name]
	}
	if err := ctx.Context.Err(); err != nil {
		return goblade.HTML{}, err
	}
	count, at := indexedList(ctx.Args[0].Value)
	if err := budget.CheckSlots(count, 16); err != nil {
		return goblade.HTML{}, err
	}
	if err := ctx.ChargeExpansion(count); err != nil {
		return goblade.HTML{}, err
	}
	if err := ctx.ChargeWork(count); err != nil {
		return goblade.HTML{}, err
	}
	entries := make([]string, count)
	for i := range entries {
		if err := ctx.Context.Err(); err != nil {
			return goblade.HTML{}, err
		}
		name, ok := at(i).(string)
		if !ok || name == "" {
			return goblade.HTML{}, fmt.Errorf("@vite entries must be nonempty strings without line breaks")
		}
		if err := ctx.ChargeWork(len(name)); err != nil {
			return goblade.HTML{}, err
		}
		if strings.ContainsAny(name, "\x00\r\n") {
			return goblade.HTML{}, fmt.Errorf("@vite entries must be nonempty strings without line breaks")
		}
		entries[i] = name
	}
	if err := ctx.Context.Err(); err != nil {
		return goblade.HTML{}, err
	}

	tags, err := assets.Tags(f.ctx, entries...)
	if err != nil {
		return goblade.HTML{}, err
	}
	if err := ctx.ChargeWork(len(tags)); err != nil {
		return goblade.HTML{}, err
	}
	if _, hot := assets.HotURL(); hot {
		return goblade.TrustedHTML(strings.ReplaceAll(string(tags), "\n", "")), nil
	}

	// Start only from framework-produced template.HTML. Laravel's PHP
	// renderer uses absolute build URLs, separate entry preload tags and
	// self-closing stylesheet tags. Preserve the framework's escaping and
	// any nonce/integrity attributes while adapting its known tag shapes.
	var preloads, output strings.Builder
	root := escapeAttribute(f.app.assetOrigin)
	for line := range strings.SplitSeq(string(tags), "\n") {
		switch {
		case strings.HasPrefix(line, `<link rel="stylesheet" href="`):
			attrs := absoluteAsset(root, strings.TrimSuffix(strings.TrimPrefix(line, `<link rel="stylesheet" href="`), ">"))
			preloads.WriteString(`<link rel="preload" as="style" href="` + attrs + " />")
			output.WriteString(`<link rel="stylesheet" href="` + attrs + " />")
		case strings.HasPrefix(line, `<link rel="modulepreload" href="`):
			attrs := absoluteAsset(root, strings.TrimSuffix(strings.TrimPrefix(line, `<link rel="modulepreload" href="`), ">"))
			preloads.WriteString(`<link rel="modulepreload" as="script" href="` + attrs + " />")
		case strings.HasPrefix(line, `<script type="module" src="`):
			attrs := absoluteAsset(root, strings.TrimSuffix(strings.TrimPrefix(line, `<script type="module" src="`), "></script>"))
			preloads.WriteString(`<link rel="modulepreload" as="script" href="` + attrs + " />")
			output.WriteString(`<script type="module" src="` + attrs + "></script>")
		case line != "":
			return goblade.HTML{}, fmt.Errorf("blade: unrecognized framework Vite tag")
		}
	}
	return goblade.TrustedHTML(preloads.String() + output.String()), nil
}

func absoluteAsset(root, escapedAttrs string) string {
	if strings.HasPrefix(escapedAttrs, "/") && !strings.HasPrefix(escapedAttrs, "//") {
		return root + escapedAttrs
	}
	return escapedAttrs
}

func renderRefresh(ctx *goblade.DirectiveContext) (goblade.HTML, error) {
	f, err := directiveFacts(ctx)
	if err != nil {
		return goblade.HTML{}, err
	}
	tags := vite.From(f.ctx).ReactRefresh(f.ctx)
	if tags == "" {
		return goblade.HTML{}, nil
	}
	raw := string(tags)
	if err := ctx.ChargeWork(len(raw)); err != nil {
		return goblade.HTML{}, err
	}
	opening, content, ok := strings.Cut(raw, ">\n")
	if !ok || !strings.HasSuffix(content, "\n</script>") {
		return goblade.HTML{}, fmt.Errorf("blade: unrecognized framework React refresh markup")
	}
	if opening == `<script type="module"` {
		opening += " "
	}
	content = strings.TrimSuffix(content, "\n</script>")
	return goblade.TrustedHTML(opening + ">\n    " + strings.ReplaceAll(content, "\n", "\n    ") + "\n</script>"), nil
}
