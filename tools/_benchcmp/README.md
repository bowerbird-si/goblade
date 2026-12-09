# Multi-engine template benchmarks

This standalone Go module compares Goblade (interpreter and compiled) against
`html/template`, [pongo2](https://github.com/flosch/pongo2), and
[Jet](https://github.com/CloudyKit/jet) across shared HTML-escaping workloads
(`PlainText`, `Interpolation`, `Conditionals`, `Loop1000`, `Includes1000`,
`Layout`, and `StructToHTML1000`).

It has its own `go.mod` so third-party template engines never enter the root
`github.com/bowerbird-si/goblade` dependency graph.

## Run

```sh
cd tools/_benchcmp
go test ./...
GOMAXPROCS=2 nice -n 10 go test -run='^$' -bench='^BenchmarkMultiEngine/' -benchmem -benchtime=100ms -count=6 .
```
