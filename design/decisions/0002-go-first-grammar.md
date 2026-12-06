# 2. Use a Go-first grammar

Date: 2026-12-06

## Context

Blade's familiar directives do not require PHP's value model. Parsing arbitrary Go would also expose capabilities a template interpreter cannot support or budget.

## Decision

Preserve Blade's markup and directive structure. Use a Pratt parser over a bounded Go-first subset and give ranges, ordered literals, nil-safe selection, coalescing and ternaries explicit syntax. Keep Go types and representability rather than PHP coercion. Keep a separate opaque PHP lex mode for migration.

## Consequences

Go values and callbacks need no PHP object emulation. The checker and evaluator share expression and statement nodes, and never evaluate PHP fragments. Migration must translate both syntax and semantic differences. Byte-preserving lexical spans allow it to do that without normalizing unrelated markup.
