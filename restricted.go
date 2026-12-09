package goblade

import (
	"crypto/sha256"
	"sort"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

const restrictedInlineFile = "<inline>"

// RestrictedPolicy selects a fixed, fail-closed policy for untrusted Blade templates.
// The zero value is invalid and always fails closed with ErrPolicy.
type RestrictedPolicy struct {
	revision uint32
}

// RestrictedPolicyV1 returns the fixed v1 restricted template policy:
// escaped interpolation, boolean conditions, bounded array loops, and the six
// inline flag directives over explicit JSON data, with finite per-call work
// and allocation budgets and no application registrations or ambient state.
func RestrictedPolicyV1() RestrictedPolicy {
	return RestrictedPolicy{revision: 1}
}

func (p RestrictedPolicy) valid() bool {
	return p.revision == 1
}

type restrictedCeilings struct {
	maxSourceBytes int

	// Preparation (P)
	prepWork           int64
	prepAlloc          int64
	maxJSONDepth       int
	maxJSONValues      int
	maxJSONWidth       int
	maxJSONScalarBytes int
	maxJSONStringBytes int
	maxJSONNumberBytes int
	maxRawJSONBytes    int

	// Cold compile & admission (C)
	compileWork     int64
	compileAlloc    int64
	maxBladeTokens  int
	maxSyntaxTokens int
	maxASTNodes     int
	maxCompileDepth int

	// Evaluation (E)
	evalDepth       int
	evalIterations  int
	evalExpansion   int
	evalOutputBytes int
	evalWork        int64
	evalAlloc       int64

	// Diagnostic (D)
	diagWork     int64
	diagAlloc    int64
	maxDiagBytes int

	// Single-slot cache
	maxRetainedBytes int
}

func defaultRestrictedCeilings() restrictedCeilings {
	return restrictedCeilings{
		maxSourceBytes: 64 << 10,

		prepWork:           1_000_000,
		prepAlloc:          256 << 10,
		maxJSONDepth:       32,
		maxJSONValues:      16_384,
		maxJSONWidth:       4_096,
		maxJSONScalarBytes: 256 << 10,
		maxJSONStringBytes: 32 << 10,
		maxJSONNumberBytes: 128,
		maxRawJSONBytes:    512 << 10,

		compileWork:     8_000_000,
		compileAlloc:    16 << 20,
		maxBladeTokens:  8_192,
		maxSyntaxTokens: 8_192,
		maxASTNodes:     8_192,
		maxCompileDepth: 32,

		evalDepth:       32,
		evalIterations:  10_000,
		evalExpansion:   16_384,
		evalOutputBytes: 256 << 10,
		evalWork:        1_000_000,
		evalAlloc:       2 << 20,

		diagWork:     128 << 10,
		diagAlloc:    1 << 10,
		maxDiagBytes: 256,

		maxRetainedBytes: 2 << 20,
	}
}

// RestrictedEngine checks and renders untrusted inline Blade templates over
// explicit JSON data under a fixed RestrictedPolicy. It has no loader, no
// registrations, no ambient request state, and no conversion from Engine.
type RestrictedEngine struct {
	policy      RestrictedPolicy
	ceilings    restrictedCeilings
	mu          sync.Mutex
	slot        *restrictedCompiled
	compilePerm chan struct{}

	// Internal observability counters used by tests to verify warm/cold behavior.
	compileRuns atomic.Int64
	cacheHits   atomic.Int64
	permitBusy  atomic.Int64
	evalRuns    atomic.Int64
}

// NewRestricted constructs an isolated RestrictedEngine bound to policy.
// A zero-value or unrecognized policy always fails closed with ErrPolicy.
func NewRestricted(policy RestrictedPolicy) *RestrictedEngine {
	return newRestrictedWithCeilings(policy, defaultRestrictedCeilings())
}

func newRestrictedWithCeilings(policy RestrictedPolicy, ceilings restrictedCeilings) *RestrictedEngine {
	return &RestrictedEngine{
		policy:      policy,
		ceilings:    ceilings,
		compilePerm: make(chan struct{}, 1),
	}
}

type restrictedMeter struct {
	used  int64
	limit int64
}

func newRestrictedMeter(limit int64) restrictedMeter {
	return restrictedMeter{limit: limit}
}

func (m *restrictedMeter) charge(n int64) bool {
	if n < 0 {
		return false
	}
	if n == 0 {
		return true
	}
	if m.used > m.limit-n {
		m.used = m.limit
		return false
	}
	m.used += n
	return true
}

func (m *restrictedMeter) chargeInt(n int) bool {
	if n < 0 {
		return false
	}
	return m.charge(int64(n))
}

type restrictedFail struct {
	kind    error
	reason  string
	offset  int
	hasSite bool
}

func failNoSite(kind error, reason string) *restrictedFail {
	return &restrictedFail{kind: kind, reason: reason}
}

func failAt(kind error, reason string, offset int) *restrictedFail {
	return &restrictedFail{kind: kind, reason: reason, offset: offset, hasSite: true}
}

func (e *RestrictedEngine) formatFail(source string, art *restrictedCompiled, fail *restrictedFail, dWork, dAlloc *restrictedMeter) error {
	if fail == nil {
		return nil
	}
	line, col := 1, 1
	if fail.hasSite {
		off := fail.offset
		if off < 0 {
			off = 0
		}
		if off > len(source) {
			off = len(source)
		}
		for off > 0 && off < len(source) && !utf8.RuneStart(source[off]) {
			off--
		}
		if art != nil && len(art.lineStarts) > 0 {
			line, col = resolveLineColFromIndex(source, art.lineStarts, off, dWork)
		} else {
			line, col = resolveLineColScan(source, off, dWork)
		}
	}
	_ = dAlloc.chargeInt(len(fail.reason) + 64)
	errObj := &Error{
		Kind:    fail.kind,
		Message: fail.reason,
		File:    restrictedInlineFile,
		Line:    line,
		Col:     col,
	}
	// Guarantee the formatted diagnostic never exceeds maxDiagBytes.
	if maxBytes := e.ceilings.maxDiagBytes; maxBytes > 0 && len(errObj.Error()) > maxBytes {
		errObj.Message = "restricted.error"
	}
	return errObj
}

func resolveLineColFromIndex(source string, starts []int, off int, dWork *restrictedMeter) (int, int) {
	if !dWork.chargeInt(16) {
		return 1, 1
	}
	i := sort.SearchInts(starts, off+1) - 1
	if i < 0 {
		i = 0
	}
	lineStart := starts[i]
	prefix := source[lineStart:off]
	if !dWork.chargeInt(len(prefix)) {
		return i + 1, 1
	}
	return i + 1, utf8.RuneCountInString(prefix) + 1
}

func resolveLineColScan(source string, off int, dWork *restrictedMeter) (int, int) {
	if !dWork.chargeInt(off + 1) {
		return 1, 1
	}
	line := 1
	lineStart := 0
	for i := 0; i < off; i++ {
		switch source[i] {
		case '\r':
			if i+1 < len(source) && source[i+1] == '\n' {
				if i+1 < off {
					i++
				} else {
					// Offset sits between \r and \n; treat as end of current line.
					return line, utf8.RuneCountInString(source[lineStart:off]) + 1
				}
			}
			line++
			lineStart = i + 1
		case '\n':
			line++
			lineStart = i + 1
		}
	}
	return line, utf8.RuneCountInString(source[lineStart:off]) + 1
}

func (e *RestrictedEngine) validateEntry(source string, pWork *restrictedMeter) ([32]byte, *restrictedFail) {
	var zero [32]byte
	if e == nil || !e.policy.valid() {
		return zero, failNoSite(ErrPolicy, "restricted.invalid-policy")
	}
	if len(source) > e.ceilings.maxSourceBytes {
		return zero, failNoSite(ErrLimit, "restricted.limit-source-bytes")
	}
	if !pWork.chargeInt(len(source) + 1) {
		return zero, failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	if !utf8.ValidString(source) {
		return zero, failNoSite(ErrSyntax, "restricted.invalid-utf8")
	}
	if !pWork.chargeInt(len(source) + 1) {
		return zero, failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	return sha256.Sum256([]byte(source)), nil
}

func (e *RestrictedEngine) probeSlot(source string, hash [32]byte, pWork *restrictedMeter) (*restrictedCompiled, *restrictedFail) {
	if !pWork.charge(1) {
		return nil, failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	e.mu.Lock()
	cand := e.slot
	e.mu.Unlock()
	if cand == nil || cand.policy != e.policy || cand.hash != hash || len(cand.source) != len(source) {
		return nil, nil
	}
	if !pWork.chargeInt(len(source)) {
		return nil, failNoSite(ErrLimit, "restricted.limit-prep-work")
	}
	if cand.source != source {
		return nil, nil
	}
	e.cacheHits.Add(1)
	return cand, nil
}

func (e *RestrictedEngine) publishSlot(art *restrictedCompiled) {
	if art == nil || art.retainedBytes > e.ceilings.maxRetainedBytes {
		return
	}
	e.mu.Lock()
	old := e.slot
	e.slot = art
	e.mu.Unlock()
	// Drop replaced reference outside the mutex.
	_ = old
}

func (e *RestrictedEngine) acquireCompilePermit() bool {
	select {
	case e.compilePerm <- struct{}{}:
		return true
	default:
		e.permitBusy.Add(1)
		return false
	}
}

func (e *RestrictedEngine) releaseCompilePermit() {
	<-e.compilePerm
}

// CheckString checks inline Blade source against the engine's restricted policy
// without evaluating it or populating the compile cache on a cold check.
// On failure it returns a single bounded *Error with source location.
func (e *RestrictedEngine) CheckString(source string) error {
	if e == nil || !e.policy.valid() {
		return &Error{Kind: ErrPolicy, Message: "restricted.invalid-policy", File: restrictedInlineFile, Line: 1, Col: 1}
	}
	dWork := newRestrictedMeter(e.ceilings.diagWork)
	dAlloc := newRestrictedMeter(e.ceilings.diagAlloc)
	pWork := newRestrictedMeter(e.ceilings.prepWork)

	hash, fail := e.validateEntry(source, &pWork)
	if fail != nil {
		return e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	art, fail := e.probeSlot(source, hash, &pWork)
	if fail != nil {
		return e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	if art != nil {
		return nil
	}
	if !e.acquireCompilePermit() {
		return e.formatFail(source, nil, failNoSite(ErrLimit, "restricted.limit-compile-busy"), &dWork, &dAlloc)
	}
	defer e.releaseCompilePermit()

	// Recheck slot under the permit (charged to P).
	art, fail = e.probeSlot(source, hash, &pWork)
	if fail != nil {
		return e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	if art != nil {
		return nil
	}

	cWork := newRestrictedMeter(e.ceilings.compileWork)
	cAlloc := newRestrictedMeter(e.ceilings.compileAlloc)
	e.compileRuns.Add(1)
	if _, fail := admitRestricted(source, hash, e.policy, &cWork, &cAlloc, e.ceilings); fail != nil {
		return e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	// Cold CheckString never publishes to the cache slot.
	return nil
}

// RenderString checks and renders inline Blade source over explicit JSON-shaped
// Go data (map[string]any containing only nil, bool, signed/in-range integers,
// finite floats, json.Number, string, []any, and map[string]any).
//
// Interpolated values are always HTML-escaped (including existing entities).
// The template's own literal HTML markup is not sanitized.
// On any error, RenderString returns "" and a single bounded *Error.
func (e *RestrictedEngine) RenderString(source string, data map[string]any) (string, error) {
	if e == nil || !e.policy.valid() {
		return "", &Error{Kind: ErrPolicy, Message: "restricted.invalid-policy", File: restrictedInlineFile, Line: 1, Col: 1}
	}
	dWork := newRestrictedMeter(e.ceilings.diagWork)
	dAlloc := newRestrictedMeter(e.ceilings.diagAlloc)
	pWork := newRestrictedMeter(e.ceilings.prepWork)
	pAlloc := newRestrictedMeter(e.ceilings.prepAlloc)

	hash, fail := e.validateEntry(source, &pWork)
	if fail != nil {
		return "", e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	art, fail := e.probeSlot(source, hash, &pWork)
	if fail != nil {
		return "", e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	// Always preflight all supplied data before compile or evaluation, even on a cache hit.
	if fail := preflightMap(data, &pWork, &pAlloc, e.ceilings); fail != nil {
		return "", e.formatFail(source, art, fail, &dWork, &dAlloc)
	}
	return e.compileAndEval(source, hash, art, data, &pWork, &dWork, &dAlloc)
}

// RenderJSON checks and renders inline Blade source over a raw JSON object payload.
// Unlike encoding/json's default map[string]any unmarshaling, RenderJSON parses
// with bounded depth, width, value count, and string/number budgets while
// preserving exact int64 precision and rejecting out-of-range integers without
// falling back to float64.
//
// On any error, RenderJSON returns "" and a single bounded *Error.
func (e *RestrictedEngine) RenderJSON(source string, rawJSON []byte) (string, error) {
	if e == nil || !e.policy.valid() {
		return "", &Error{Kind: ErrPolicy, Message: "restricted.invalid-policy", File: restrictedInlineFile, Line: 1, Col: 1}
	}
	dWork := newRestrictedMeter(e.ceilings.diagWork)
	dAlloc := newRestrictedMeter(e.ceilings.diagAlloc)
	pWork := newRestrictedMeter(e.ceilings.prepWork)
	pAlloc := newRestrictedMeter(e.ceilings.prepAlloc)

	hash, fail := e.validateEntry(source, &pWork)
	if fail != nil {
		return "", e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	art, fail := e.probeSlot(source, hash, &pWork)
	if fail != nil {
		return "", e.formatFail(source, nil, fail, &dWork, &dAlloc)
	}
	data, fail := decodeStrictJSONObject(rawJSON, &pWork, &pAlloc, e.ceilings)
	if fail != nil {
		return "", e.formatFail(source, art, fail, &dWork, &dAlloc)
	}
	return e.compileAndEval(source, hash, art, data, &pWork, &dWork, &dAlloc)
}

func (e *RestrictedEngine) compileAndEval(
	source string,
	hash [32]byte,
	art *restrictedCompiled,
	data map[string]any,
	pWork, dWork, dAlloc *restrictedMeter,
) (string, error) {
	if art == nil {
		var fail *restrictedFail
		art, fail = e.compileOrLoadSlot(source, hash, pWork)
		if fail != nil {
			return "", e.formatFail(source, nil, fail, dWork, dAlloc)
		}
	}

	e.evalRuns.Add(1)
	out, fail := evalRestricted(art, data, e.ceilings)
	if fail != nil {
		return "", e.formatFail(source, art, fail, dWork, dAlloc)
	}
	return out, nil
}

func (e *RestrictedEngine) compileOrLoadSlot(source string, hash [32]byte, pWork *restrictedMeter) (*restrictedCompiled, *restrictedFail) {
	if !e.acquireCompilePermit() {
		return nil, failNoSite(ErrLimit, "restricted.limit-compile-busy")
	}
	defer e.releaseCompilePermit()

	art, fail := e.probeSlot(source, hash, pWork)
	if fail != nil {
		return nil, fail
	}
	if art != nil {
		return art, nil
	}

	cWork := newRestrictedMeter(e.ceilings.compileWork)
	cAlloc := newRestrictedMeter(e.ceilings.compileAlloc)
	e.compileRuns.Add(1)
	art, fail = admitRestricted(source, hash, e.policy, &cWork, &cAlloc, e.ceilings)
	if fail != nil {
		return nil, fail
	}
	e.publishSlot(art)
	return art, nil
}
