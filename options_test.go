package goblade

import "testing"

func TestOptionsApplyAndValidate(t *testing.T) {
	cfg := config{limits: defaultLimits()}
	if cfg.limits.maxSourceBytes != 4<<20 || cfg.limits.maxParseDepth != 256 || cfg.limits.maxDepth != 64 ||
		cfg.limits.maxOutputBytes != 8<<20 || cfg.limits.maxIterations != 100_000 ||
		cfg.limits.maxExpansion != 100_000 || cfg.limits.maxDataDepth != 128 ||
		cfg.limits.maxWork != DefaultMaxWork || cfg.limits.unlimitedWork {
		t.Fatalf("unexpected defaultLimits: %+v", cfg.limits)
	}

	loader := MemoryLoader(map[string]string{"welcome": "hi"})
	opts := []Option{
		WithLoader(loader),
		MaxSourceBytes(1024),
		MaxSourceBytes(0), // ignored
		MaxParseDepth(32),
		MaxParseDepth(-1), // ignored
		MaxDepth(16),
		MaxDepth(0), // ignored
		MaxOutputBytes(2048),
		MaxOutputBytes(-5), // ignored
		MaxIterations(500),
		MaxIterations(0), // ignored
		MaxExpansion(250),
		MaxExpansion(-1), // ignored
		MaxDataDepth(24),
		MaxDataDepth(0), // ignored
		MaxWork(10_000),
		MaxWork(-1), // ignored
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.loader == nil {
		t.Fatal("expected loader to be set")
	}
	if cfg.limits.maxSourceBytes != 1024 || cfg.limits.maxParseDepth != 32 || cfg.limits.maxDepth != 16 ||
		cfg.limits.maxOutputBytes != 2048 || cfg.limits.maxIterations != 500 ||
		cfg.limits.maxExpansion != 250 || cfg.limits.maxDataDepth != 24 || cfg.limits.maxWork != 10_000 {
		t.Fatalf("unexpected configured limits: %+v", cfg.limits)
	}
	MaxWork(0)(&cfg)
	if cfg.limits.maxWork != 0 || !cfg.limits.unlimitedWork {
		t.Fatalf("MaxWork(0) should disable work limit, got %+v", cfg.limits)
	}
	MaxWork(500)(&cfg)
	UnlimitedMaxWork()(&cfg)
	if cfg.limits.maxWork != 0 || !cfg.limits.unlimitedWork {
		t.Fatalf("UnlimitedMaxWork() should disable work limit, got %+v", cfg.limits)
	}

	var rcfg renderConfig
	WithFragment("card")(&rcfg)
	StrictMissingKeys(true)(&rcfg)
	if rcfg.fragment != "card" || !rcfg.strictMissingKeys {
		t.Fatalf("unexpected renderConfig: %+v", rcfg)
	}
}

func TestRenderShareScopeAndLifetime(t *testing.T) {
	t.Parallel()
	e := New(WithShare("shared", "engine"), WithLoader(MemoryLoader(map[string]string{
		"page":  `{{ shared }}:{{ private }}:@includeIsolated('child')`,
		"child": `{{ shared }}:{{ private ?? 'isolated' }}`,
	})))
	for _, tc := range []struct {
		opts []RenderOption
		want string
	}{
		{[]RenderOption{WithRenderShare("shared", "request")}, "root:private:request:isolated"},
		{nil, "root:private:engine:isolated"},
	} {
		got, err := e.Render("page", map[string]any{"shared": "root", "private": "private"}, tc.opts...)
		if err != nil || got != tc.want {
			t.Fatalf("Render() = %q, %v, want %q", got, err, tc.want)
		}
	}
}
