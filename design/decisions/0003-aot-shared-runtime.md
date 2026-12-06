# 3. Share the runtime between generated and interpreted views

Date: 2026-12-06

## Context

A generated view must retain Blade behavior when it runs alongside loader views, custom handlers, and runtime model values that differ from the build-time model. Copying the renderer into generated files would split limit enforcement and make the two modes drift.

## Decision

Generate Go entry points for execution blocks and guarded code for common operands. Embed parsed operands, source mapping, and the original source for diagnostics and compatibility fallback. Keep capture, callbacks, region dispatch, and budgets in one render session. A guarded path that cannot prove its runtime shape uses the same evaluator as an interpreted view.

Use a sorted static dependency closure for each fingerprint. Do not topologically order runtime execution or disallow cycles. Render limits bound dynamic traversal.

## Consequences

Generated views can call interpreted views without a new budget or state. Imported generated packages use only the public runtime bridge and importable application types. A runtime precompiler or different grammar does not silently bypass source processing. The build schema must change when generated metadata or its execution contract becomes incompatible.
