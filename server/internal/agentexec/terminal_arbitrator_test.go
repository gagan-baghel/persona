package agentexec_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec"
)

// ---- fakes ----

type fakeDetector struct {
	claims []agentexec.PaneClaim
	err    error
	delay  time.Duration
	block  bool
}

func (f *fakeDetector) Detect(ctx context.Context, _ []agentexec.TerminalSnapshot) ([]agentexec.PaneClaim, error) {
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.claims, nil
}

func testPane(id string) agentexec.PaneRef {
	return agentexec.PaneRef{Kind: "herdr", ID: id}
}

func claimFor(pane agentexec.PaneRef, kind agentexec.ClaimEvidenceKind, conf agentexec.ClaimConfidence) agentexec.PaneClaim {
	return agentexec.PaneClaim{
		Pane:       pane,
		SessionID:  agentexec.SessionID("sess-" + string(kind)),
		Evidence:   []agentexec.ClaimEvidence{{Kind: kind}},
		Confidence: conf,
	}
}

func registerFake(t *testing.T, reg *agentexec.Registry, family agentexec.Family, d agentexec.TerminalDetector) {
	t.Helper()
	key := agentexec.AdapterKey{Family: family, Protocol: agentexec.ProtocolCLI}
	if err := reg.Detectors.Register(key, d); err != nil {
		t.Fatalf("register detector: %v", err)
	}
}

func TestArbitratorPriorityMatrix(t *testing.T) {
	pane := testPane("p1")
	cases := []struct {
		name     string
		strong   agentexec.ClaimEvidenceKind
		weak     agentexec.ClaimEvidenceKind
		wantKind agentexec.ClaimEvidenceKind
	}{
		{"argv beats writer_lock", agentexec.EvidenceArgv, agentexec.EvidenceWriterLock, agentexec.EvidenceArgv},
		{"argv beats env", agentexec.EvidenceArgv, agentexec.EvidenceEnv, agentexec.EvidenceArgv},
		{"writer_lock beats env", agentexec.EvidenceWriterLock, agentexec.EvidenceEnv, agentexec.EvidenceWriterLock},
		{"writer_lock beats host_status", agentexec.EvidenceWriterLock, agentexec.EvidenceHostStatus, agentexec.EvidenceWriterLock},
		{"env beats host_status", agentexec.EvidenceEnv, agentexec.EvidenceHostStatus, agentexec.EvidenceEnv},
		{"host_status beats title", agentexec.EvidenceHostStatus, agentexec.EvidenceTitle, agentexec.EvidenceHostStatus},
		{"host_status beats screen", agentexec.EvidenceHostStatus, agentexec.EvidenceScreen, agentexec.EvidenceHostStatus},
		{"title beats screen", agentexec.EvidenceTitle, agentexec.EvidenceScreen, agentexec.EvidenceTitle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := &agentexec.Registry{}
			d := &fakeDetector{claims: []agentexec.PaneClaim{
				claimFor(pane, tc.weak, agentexec.ConfidenceHigh),
				claimFor(pane, tc.strong, agentexec.ConfidenceHigh),
			}}
			registerFake(t, reg, agentexec.Family("fam-"+tc.name), d)
			a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
				PerDetectorTimeout: time.Second, ScanBudget: time.Second,
			})
			res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
			if len(res.Claims) != 1 {
				t.Fatalf("want 1 winner, got %d (rejections=%d diagnostics=%d)",
					len(res.Claims), len(res.Rejections), len(res.Diagnostics))
			}
			got := res.Claims[0].Evidence[0].Kind
			if got != tc.wantKind {
				t.Fatalf("winner evidence=%s, want %s", got, tc.wantKind)
			}
		})
	}
}

func TestArbitratorSamePaneBuiltinBeatsPluginAndKeepsConflict(t *testing.T) {
	pane := testPane("p2")
	reg := &agentexec.Registry{}
	builtin := &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(pane, agentexec.EvidenceArgv, agentexec.ConfidenceHigh),
	}}
	builtin.claims[0].Adapter = agentexec.AdapterKey{Family: agentexec.FamilyClaude, Protocol: agentexec.ProtocolCLI}
	registerFake(t, reg, agentexec.FamilyClaude, builtin)

	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	plugin := &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(pane, agentexec.EvidenceArgv, agentexec.ConfidenceHigh),
	}}
	plugin.claims[0].Adapter = agentexec.AdapterKey{Family: "plug", Protocol: "cli"}
	if err := a.RegisterRuntimeDetector("rt-1",
		agentexec.AdapterKey{Family: "plug", Protocol: agentexec.ProtocolCLI}, plugin); err != nil {
		t.Fatal(err)
	}

	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	if len(res.Claims) != 1 {
		t.Fatalf("want one winner, got %d", len(res.Claims))
	}
	w := res.Claims[0]
	if w.RuntimeID != "" || w.Adapter.Family != agentexec.FamilyClaude {
		t.Fatalf("want builtin claude winner, got adapter=%s runtime=%q", w.Adapter.Family, w.RuntimeID)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("want one structured conflict, got %d", len(res.Conflicts))
	}
	cf := res.Conflicts[0]
	if cf.DecidedBy != "builtin" {
		t.Fatalf("want conflict decided by builtin, got %q", cf.DecidedBy)
	}
	if len(cf.Contenders) != 2 {
		t.Fatalf("want both contenders retained, got %d", len(cf.Contenders))
	}
	var sawPlugin bool
	for _, c := range cf.Contenders {
		if c.RuntimeID == "rt-1" {
			sawPlugin = true
			if len(c.Evidence) != 1 || c.Evidence[0].Kind != agentexec.EvidenceArgv {
				t.Fatalf("plugin evidence not preserved: %+v", c.Evidence)
			}
		}
	}
	if !sawPlugin {
		t.Fatal("plugin contender missing from conflict record")
	}
}

func TestArbitratorTimeoutIsolatesSlowDetector(t *testing.T) {
	pane := testPane("p3")
	reg := &agentexec.Registry{}
	registerFake(t, reg, "slow", &fakeDetector{block: true})
	registerFake(t, reg, "fast", &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(pane, agentexec.EvidenceTitle, agentexec.ConfidenceLow),
	}})
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: 40 * time.Millisecond, ScanBudget: time.Second,
	})
	start := time.Now()
	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("scan took %v, slow detector was not bounded", elapsed)
	}
	if len(res.Claims) != 1 || res.Claims[0].Evidence[0].Kind != agentexec.EvidenceTitle {
		t.Fatalf("fast detector claim missing: %+v", res.Claims)
	}
	var timeout bool
	for _, d := range res.Diagnostics {
		if d.Kind == agentexec.DiagnosticTimeout && d.Adapter.Family == "slow" {
			timeout = true
		}
	}
	if !timeout {
		t.Fatalf("want slow detector timeout diagnostic, got %+v", res.Diagnostics)
	}
}

func TestArbitratorErrorAndPanicIsolation(t *testing.T) {
	pane := testPane("p4")
	reg := &agentexec.Registry{}
	registerFake(t, reg, "err", &fakeDetector{err: errors.New("socket closed")})
	registerFake(t, reg, "panic", panicDetector{})
	registerFake(t, reg, "ok", &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(pane, agentexec.EvidenceScreen, agentexec.ConfidenceLow),
	}})
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	if len(res.Claims) != 1 {
		t.Fatalf("healthy detector must still claim, got %d claims: %+v", len(res.Claims), res.Claims)
	}
	kinds := map[agentexec.DiagnosticKind]bool{}
	for _, d := range res.Diagnostics {
		kinds[d.Kind] = true
	}
	if !kinds[agentexec.DiagnosticError] {
		t.Fatalf("want error diagnostic, got %+v", res.Diagnostics)
	}
	if !kinds[agentexec.DiagnosticPanic] {
		t.Fatalf("want panic diagnostic, got %+v", res.Diagnostics)
	}
}

type panicDetector struct{}

func (panicDetector) Detect(context.Context, []agentexec.TerminalSnapshot) ([]agentexec.PaneClaim, error) {
	panic("boom")
}

// gateDetector blocks Detect until release is closed and signals entered once
// the scan has dispatched it. It makes the revoke-during-scan race deterministic
// without sleeps.
type gateDetector struct {
	entered chan struct{}
	release chan struct{}
	claims  []agentexec.PaneClaim
}

func newGateDetector(claims ...agentexec.PaneClaim) *gateDetector {
	return &gateDetector{entered: make(chan struct{}), release: make(chan struct{}), claims: claims}
}

func (g *gateDetector) Detect(context.Context, []agentexec.TerminalSnapshot) ([]agentexec.PaneClaim, error) {
	close(g.entered)
	<-g.release
	return g.claims, nil
}

// TestArbitratorRevokeDuringInFlightScanDoesNotResurrect reproduces the
// generation fence: a scan snapshots a runtime detector, RevokeRuntime removes
// the runtime before the slow detector returns, and the late scan must not write
// that runtime's claim back into the cache or the scan result.
func TestArbitratorRevokeDuringInFlightScanDoesNotResurrect(t *testing.T) {
	pane := testPane("stale")
	reg := &agentexec.Registry{}
	registerFake(t, reg, agentexec.FamilyClaude, &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(pane, agentexec.EvidenceTitle, agentexec.ConfidenceLow),
	}})
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: 5 * time.Second, ScanBudget: 5 * time.Second,
	})
	gate := newGateDetector(claimFor(pane, agentexec.EvidenceArgv, agentexec.ConfidenceHigh))
	if err := a.RegisterRuntimeDetector("rt-stale",
		agentexec.AdapterKey{Family: "plug", Protocol: agentexec.ProtocolCLI}, gate); err != nil {
		t.Fatal(err)
	}

	done := make(chan agentexec.ScanResult, 1)
	go func() {
		done <- a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	}()
	<-gate.entered

	// Revoke while the scan's detector is still in flight.
	if removed := a.RevokeRuntime("rt-stale"); len(removed) != 0 {
		// The first scan has not committed yet, so there is nothing cached to
		// remove; the important assertion is the late commit below.
		t.Logf("revoke removed %d pre-commit panes", len(removed))
	}
	close(gate.release)

	res := <-done
	for _, c := range res.Claims {
		if c.RuntimeID == "rt-stale" {
			t.Fatalf("late scan result resurrected revoked runtime claim: %+v", c)
		}
	}
	cached, ok := a.CachedClaim(pane)
	if !ok {
		t.Fatal("want the surviving builtin claim cached")
	}
	if cached.RuntimeID == "rt-stale" {
		t.Fatalf("cache resurrected revoked runtime claim: %+v", cached)
	}
	if cached.Adapter.Family != agentexec.FamilyClaude {
		t.Fatalf("want builtin claude winner after fence, got %+v", cached.Adapter)
	}
}

// TestArbitratorReplacedRegistrationEpochFencesOldScan ensures re-registering a
// key (new generation) also invalidates a scan that captured the old detector.
func TestArbitratorReplacedRegistrationEpochFencesOldScan(t *testing.T) {
	pane := testPane("epoch")
	a := agentexec.NewArbitrator(nil, agentexec.ArbitratorOptions{
		PerDetectorTimeout: 5 * time.Second, ScanBudget: 5 * time.Second,
	})
	old := newGateDetector(claimFor(pane, agentexec.EvidenceArgv, agentexec.ConfidenceHigh))
	key := agentexec.AdapterKey{Family: "plug", Protocol: agentexec.ProtocolCLI}
	if err := a.RegisterRuntimeDetector("rt-epoch", key, old); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
		close(done)
	}()
	<-old.entered
	// Replace the detector with a fresh registration before the old scan commits.
	if err := a.RegisterRuntimeDetector("rt-epoch", key, &fakeDetector{}); err != nil {
		t.Fatal(err)
	}
	close(old.release)
	<-done

	if cached, ok := a.CachedClaim(pane); ok {
		t.Fatalf("old generation claim must be fenced out of cache, got %+v", cached)
	}
}

// TestArbitratorForceStampsRegisteredAdapterKey verifies a detector cannot
// impersonate another family by returning a valid but foreign AdapterKey: the
// claim is unconditionally stamped with the registration key and runtime id.
func TestArbitratorForceStampsRegisteredAdapterKey(t *testing.T) {
	pane := testPane("forge")
	forged := claimFor(pane, agentexec.EvidenceArgv, agentexec.ConfidenceHigh)
	forged.Adapter = agentexec.AdapterKey{Family: agentexec.FamilyClaude, Protocol: agentexec.ProtocolCLI}
	a := agentexec.NewArbitrator(nil, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	registeredKey := agentexec.AdapterKey{Family: "plug", Protocol: agentexec.ProtocolCLI}
	if err := a.RegisterRuntimeDetector("rt-forge", registeredKey, &fakeDetector{
		claims: []agentexec.PaneClaim{forged},
	}); err != nil {
		t.Fatal(err)
	}
	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	if len(res.Claims) != 1 {
		t.Fatalf("want one claim, got %+v", res.Claims)
	}
	got := res.Claims[0]
	if got.Adapter != registeredKey {
		t.Fatalf("adapter = %+v, want registered %+v (payload forgery must be overwritten)", got.Adapter, registeredKey)
	}
	if got.RuntimeID != "rt-forge" {
		t.Fatalf("runtime = %q, want rt-forge", got.RuntimeID)
	}
	cached, ok := a.CachedClaim(pane)
	if !ok || cached.Adapter != registeredKey {
		t.Fatalf("cached claim not stamped: %+v ok=%v", cached, ok)
	}
}

// TestArbitratorCanonicalizesPaneRef groups and looks up empty-Kind and
// "herdr"-Kind refs as the same pane so a double winner cannot occur.
func TestArbitratorCanonicalizesPaneRef(t *testing.T) {
	emptyKind := agentexec.PaneRef{Kind: "", ID: "canon"}
	herdrKind := agentexec.PaneRef{Kind: agentexec.PaneKindHerdr, ID: "canon"}
	if emptyKind.Canonical() != herdrKind {
		t.Fatalf("Canonical() = %+v, want %+v", emptyKind.Canonical(), herdrKind)
	}
	if herdrKind.Canonical() != herdrKind {
		t.Fatalf("herdr ref changed: %+v", herdrKind.Canonical())
	}
	other := agentexec.PaneRef{Kind: "orca", ID: "canon"}
	if other.Canonical() != other {
		t.Fatalf("non-herdr kind must be preserved: %+v", other.Canonical())
	}

	reg := &agentexec.Registry{}
	registerFake(t, reg, agentexec.Family("fam-a"), &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(emptyKind, agentexec.EvidenceArgv, agentexec.ConfidenceHigh),
	}})
	registerFake(t, reg, agentexec.Family("fam-b"), &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(herdrKind, agentexec.EvidenceArgv, agentexec.ConfidenceHigh),
	}})
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: emptyKind}, {Ref: herdrKind}})
	if len(res.Claims) != 1 {
		t.Fatalf("want one canonical winner for the same pane, got %d: %+v", len(res.Claims), res.Claims)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("want one conflict grouping both forms, got %d", len(res.Conflicts))
	}
	if res.Claims[0].Pane.Kind != agentexec.PaneKindHerdr {
		t.Fatalf("winner pane = %+v, want canonical herdr kind", res.Claims[0].Pane)
	}
	if _, ok := a.CachedClaim(emptyKind); !ok {
		t.Error("CachedClaim with empty Kind must find the herdr-keyed winner")
	}
	if _, ok := a.CachedClaim(herdrKind); !ok {
		t.Error("CachedClaim with herdr Kind must find the winner")
	}
}

func TestArbitratorRevokeRuntimeRemovesCachedClaims(t *testing.T) {
	pane := testPane("p5")
	reg := &agentexec.Registry{}
	// Built-in weak claim that should take over once the plugin is revoked.
	registerFake(t, reg, agentexec.FamilyClaude, &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(pane, agentexec.EvidenceScreen, agentexec.ConfidenceLow),
	}})
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	plugin := &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(pane, agentexec.EvidenceArgv, agentexec.ConfidenceHigh),
	}}
	if err := a.RegisterRuntimeDetector("rt-9",
		agentexec.AdapterKey{Family: "plug", Protocol: agentexec.ProtocolCLI}, plugin); err != nil {
		t.Fatal(err)
	}

	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	if len(res.Claims) != 1 || res.Claims[0].RuntimeID != "rt-9" {
		t.Fatalf("plugin should win before revoke: %+v", res.Claims)
	}
	if cached, ok := a.CachedClaim(pane); !ok || cached.RuntimeID != "rt-9" {
		t.Fatalf("cached plugin claim missing: %+v ok=%v", cached, ok)
	}

	removed := a.RevokeRuntime("rt-9")
	if len(removed) != 1 || removed[0] != pane {
		t.Fatalf("want revoked pane %v, got %v", pane, removed)
	}
	// The detector is gone too: a fresh scan only sees the builtin.
	res2 := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	if len(res2.Claims) != 1 || res2.Claims[0].RuntimeID != "" {
		t.Fatalf("after revoke want builtin winner, got %+v", res2.Claims)
	}
	cached, ok := a.CachedClaim(pane)
	if !ok || cached.RuntimeID != "" || cached.Adapter.Family != agentexec.FamilyClaude {
		t.Fatalf("cache should fall back to builtin, got %+v ok=%v", cached, ok)
	}
}

func TestArbitratorSharedWriterRejectedWithoutExclusiveArgv(t *testing.T) {
	pane := testPane("p6")
	reg := &agentexec.Registry{}
	shared := claimFor(pane, agentexec.EvidenceWriterLock, agentexec.ConfidenceHigh)
	shared.SharedWriter = true
	shared.Evidence = append(shared.Evidence, agentexec.ClaimEvidence{Kind: agentexec.EvidenceEnv})
	registerFake(t, reg, agentexec.FamilyTraex, &fakeDetector{claims: []agentexec.PaneClaim{shared}})
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	if len(res.Claims) != 0 {
		t.Fatalf("shared writer must not claim a pane, got %+v", res.Claims)
	}
	if len(res.Rejections) != 1 || res.Rejections[0].Reason != agentexec.RejectSharedWriter {
		t.Fatalf("want one shared-writer rejection, got %+v", res.Rejections)
	}

	// The same shared-writer claim is accepted when explicit argv/resume is present.
	withArgv := shared
	withArgv.Evidence = append([]agentexec.ClaimEvidence{{Kind: agentexec.EvidenceArgv, Detail: "resume"}}, shared.Evidence...)
	reg2 := &agentexec.Registry{}
	registerFake(t, reg2, agentexec.FamilyTraex, &fakeDetector{claims: []agentexec.PaneClaim{withArgv}})
	a2 := agentexec.NewArbitrator(reg2, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	res2 := a2.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: pane}})
	if len(res2.Claims) != 1 {
		t.Fatalf("explicit argv should override shared writer, got %+v rejections=%+v", res2.Claims, res2.Rejections)
	}
}

func TestArbitratorUnknownCLIFailClosed(t *testing.T) {
	pane := testPane("p7")
	reg := &agentexec.Registry{}
	registerFake(t, reg, agentexec.FamilyClaude, &fakeDetector{}) // no claims
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: time.Second, ScanBudget: time.Second,
	})
	snap := agentexec.TerminalSnapshot{
		Ref:            pane,
		Title:          "zsh",
		ForegroundArgv: []string{"/usr/bin/zsh", "-l"},
	}
	res := a.Scan(context.Background(), []agentexec.TerminalSnapshot{snap})
	if len(res.Claims) != 0 {
		t.Fatalf("unknown CLI must stay unclaimed, got %+v", res.Claims)
	}
}

func TestArbitratorConcurrentScanAndRevokeRace(t *testing.T) {
	reg := &agentexec.Registry{}
	registerFake(t, reg, agentexec.FamilyClaude, &fakeDetector{claims: []agentexec.PaneClaim{
		claimFor(testPane("race"), agentexec.EvidenceTitle, agentexec.ConfidenceLow),
	}})
	a := agentexec.NewArbitrator(reg, agentexec.ArbitratorOptions{
		PerDetectorTimeout: 20 * time.Millisecond, ScanBudget: time.Second,
	})
	if err := a.RegisterRuntimeDetector("rt-race",
		agentexec.AdapterKey{Family: "plug", Protocol: agentexec.ProtocolCLI},
		&fakeDetector{delay: 5 * time.Millisecond, claims: []agentexec.PaneClaim{
			claimFor(testPane("race"), agentexec.EvidenceArgv, agentexec.ConfidenceHigh),
		}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				_ = a.Scan(context.Background(), []agentexec.TerminalSnapshot{{Ref: testPane("race")}})
				_ = a.CachedClaims()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 20 {
			a.RevokeRuntime("rt-race")
			_ = a.RegisterRuntimeDetector("rt-race",
				agentexec.AdapterKey{Family: "plug", Protocol: agentexec.ProtocolCLI},
				&fakeDetector{claims: []agentexec.PaneClaim{
					claimFor(testPane("race"), agentexec.EvidenceArgv, agentexec.ConfidenceHigh),
				}})
		}
	}()
	wg.Wait()

	// Once every scan has settled, revoking the runtime must purge its claims
	// and no late in-flight scan may have re-added them.
	a.RevokeRuntime("rt-race")
	for _, c := range a.CachedClaims() {
		if c.RuntimeID == "rt-race" {
			t.Fatalf("revoked runtime claim survived in cache: %+v", c)
		}
	}
}
