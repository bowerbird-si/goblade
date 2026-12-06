# Architecture

```text
Loader → source preparation → lossless Blade tokens → partial template AST
                                                     ↳ Go-first expression/statement AST
       → validation and resolution → in-memory IR → prepareRender → render
```

- `internal/span` owns original half-open byte ranges and the line index. Diagnostics stay byte-based until display; columns are one-based Unicode scalars.
- `internal/lexer` applies compiler phase ordering and retains all source bytes in non-overlapping ranges. Whitespace flags describe a change without modifying the bytes. The migrator consumes the opaque PHP mode.
- `internal/expr` parses bounded expressions and statements. `internal/parser` owns structural recovery and compile-time whitespace. A damaged block can return a partial tree and ordered diagnostics, but a tree with diagnostics is never executable.
- The IR boundary is after syntax, type and scope validation. It holds resolved operations, source locations, stable operand order, and immutable registration references. It carries no per-render data or extension results. Begin with a resolved tree; benchmark before introducing bytecode.
- A single `prepareRender` will serve string rendering, writer rendering and fragment rendering. It resolves the compiled source, snapshots render-local data and options, initializes the shared budgets and call stack, and establishes the panic-to-error boundary. All output paths use the same escaping and work accounting.
- Keep edition- and engine-wide settings behind functional `Option` values. `RenderOption` only changes one render. Evolve named result types and adapters without exposing exhaustive configuration structs. Callers need only depend on the public loader, errors, and trusted markup contracts.
- Renderer and runtime packages will own evaluation, escaping, output and execution state. Framework integration stays in adapters. The core has no service container, HTTP request global, or network dependency.

Compilation cache identity includes loader identity, resolved key, source revision, and all compile-affecting configuration. No part of a prior render's stack, local variables, or trust state is cached. Source maps belong to the associated compiled revision.
