package migrate

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzMigrate(f *testing.F) {
	for _, s := range []string{
		"plain HTML\r\n<!-- @ text -->",
		"<x-card :$name :options=\"['x' => $row?->name]\" label=\"{{ trim($title) }}\" />",
		"{{{ $name }}}|{!! Js::from(['a' => '&']) !!}|{{ $a['key'] ?? 'fallback' }}",
		"@verbatim{{ $js }} @php class Here{} @endphp@endverbatim{{-- DB::table('secret') --}}",
		"@foreach ($items as $k => $v){{ $loop->iteration }}:{{ $k . ':' . $v }}@endforeach",
		"@forelse ($items as $v){{ $v }}@empty empty @endforelse",
		"@php($value = 1)@for ($i = 1; $i <= 3; ++$i)@php($value += $i)@endfor",
		"{{ collect([1, 2])->map(fn($n) => $n + 1)->join(', ') }}",
		"<?php class A { public string $text { get => 'a'; } } ?>after",
		"@php class A { public private(set) string $text; } @endphp",
		"A{{ new Example()->value() }}B",
		"@if (DB::table('rows')->delete())outside@endif",
		"<x-a :value=\"$$dynamic\" />",
		"<?php if ($enabled): ?>content<?php endif ?>",
		"{{ 'unterminated }}{{ $name }}",
		"@if(" + strings.Repeat("(", 130) + "$x" + strings.Repeat(")", 130) + ")end@endif",
		"{{ " + strings.Repeat("$x.", 200) + "$y }}",
		"@unknown($php)",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, source string) {
		result, err := Template("fuzz.blade.php", source, Config{})
		if len(source) > MaxSourceBytes || !utf8.ValidString(source) {
			if err == nil {
				t.Fatal("invalid source accepted")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Template) > MaxSourceBytes {
			t.Fatalf("unbounded output: %d bytes", len(result.Template))
		}
		if result.Report.Pending != len(result.Report.Markers) {
			t.Fatal("inconsistent marker count")
		}
		for _, m := range result.Report.Markers {
			if m.Line < 1 || m.Column < 1 || !strings.Contains(source, m.Snippet) {
				t.Fatalf("invalid source marker: %#v", m)
			}
		}
	})
}
