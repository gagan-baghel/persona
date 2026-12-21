// TerminalArbitrator runs the registered TerminalDetectors in isolation and
// resolves their competing PaneClaims into at most one winner per pane.
//
// The arbitration order generalizes the traex identification experience:
// explicit argv/resume beats writer-lock/pane-env binding, which beats native
// host status, which beats title/screen heuristics; ties then resolve by
// confidence, built-in-before-plugin identity, explicit priority and finally a
// lexicographic adapter key for a deterministic result. A shared app-server
// writer claim without an exclusive per-pane argv is fail-closed rejected. Every
// detector gets its own timeout and panic isolation, and a runtime disconnect
// revokes its cached claims immediately.
package agentexec

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Default per-detector and whole-scan bounds. The per-detector bound keeps a
// slow plugin off the pane scan critical path; the scan budget bounds the
// concurrent fan-out as a whole.
const (
	DefaultDetectorTimeout = 250 * time.Millisecond
	DefaultScanBudget      = 2 * time.Second
)

// DiagnosticKind is the closed reason a detector did not contribute a clean set
// of claims.
type DiagnosticKind string

const (
	// DiagnosticTimeout means the detector exceeded its per-detector timeout.
	DiagnosticTimeout DiagnosticKind = "timeout"
	// DiagnosticError means the detector returned an error.
	DiagnosticError DiagnosticKind = "error"
	// DiagnosticPanic means the detector panicked and was recovered.
	DiagnosticPanic DiagnosticKind = "panic"
	// DiagnosticInvalidClaim means a returned claim failed a boundary check.
	DiagnosticInvalidClaim DiagnosticKind = "invalid_claim"
)

// DetectorDiagnostic records one degraded detector without losing the rest.
type DetectorDiagnostic struct {
	Adapter   AdapterKey
	RuntimeID RuntimeID
	Kind      DiagnosticKind
	Message   string
}

// RejectionReason is the closed reason a claim was refused for a pane.
type RejectionReason string

const (
	// RejectSharedWriter means a shared app-server writer claim had no
	// exclusive per-pane argv/resume and therefore cannot bind one terminal.
	RejectSharedWriter RejectionReason = "shared_writer_without_exclusive_binding"
)

// ClaimRejection is a fail-closed refusal of one claim, with its reason.
type ClaimRejection struct {
	Pane      PaneRef
	Adapter   AdapterKey
	RuntimeID RuntimeID
	Reason    RejectionReason
	Detail    string
}

// ClaimConflict records that several eligible claims competed for one pane. The
// winner and every contender (with their evidence) are retained so arbitration
// never silently discards diagnostic information.
type ClaimConflict struct {
	Pane       PaneRef
	Winner     PaneClaim
	Contenders []PaneClaim
	// DecidedBy names the first arbitration dimension that separated the
	// winner from the runner-up.
	DecidedBy string
}

// ScanResult is the outcome of one arbitration scan.
type ScanResult struct {
	// Claims are the winning claims, at most one per pane, sorted by pane key.
	Claims []PaneClaim
	// Conflicts lists every pane with more than one eligible contender.
	Conflicts []ClaimConflict
	// Rejections lists claims refused fail-closed (e.g. shared writers).
	Rejections []ClaimRejection
	// Diagnostics lists detector timeouts/errors/panics and invalid claims.
	Diagnostics []DetectorDiagnostic
}

// ArbitratorOptions configures scan bounds. Zero durations fall back to defaults.
type ArbitratorOptions struct {
	PerDetectorTimeout time.Duration
	ScanBudget         time.Duration
}

func (o ArbitratorOptions) withDefaults() ArbitratorOptions {
	if o.PerDetectorTimeout <= 0 {
		o.PerDetectorTimeout = DefaultDetectorTimeout
	}
	if o.ScanBudget <= 0 {
		o.ScanBudget = DefaultScanBudget
	}
	return o
}

type detectorEntry struct {
	key       AdapterKey
	runtimeID RuntimeID // "" for a built-in table detector
	detector  TerminalDetector
	// epoch is the registration generation of a dynamic entry. A scan captures
	// it per entry and refuses to commit that entry's claims once the runtime
	// was revoked or its detector replaced (a newer epoch is registered).
	epoch uint64
}

// runtimeRegistration is one live dynamic detector registration.
type runtimeRegistration struct {
	detector TerminalDetector
	epoch    uint64
}

// Arbitrator is safe for concurrent use. Static detectors come from a Registry's
// Detectors table (assembly-time, built-in); external plugin detectors are
// registered dynamically by runtime id and revoked on disconnect.
type Arbitrator struct {
	reg  *Registry
	opts ArbitratorOptions

	mu       sync.RWMutex
	runtimes map[string]map[AdapterKey]runtimeRegistration
	// nextEpoch assigns the monotonic registration generation for dynamic
	// detectors. It is only touched under mu.
	nextEpoch uint64

	book *claimBook
}

// NewArbitrator builds an arbitrator over an optional registry's Detectors
// table. A nil registry means only dynamically registered runtime detectors run.
func NewArbitrator(reg *Registry, opts ...ArbitratorOptions) *Arbitrator {
	var o ArbitratorOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	return &Arbitrator{
		reg:      reg,
		opts:     o.withDefaults(),
		runtimes: map[string]map[AdapterKey]runtimeRegistration{},
		book:     newClaimBook(),
	}
}

// RegisterRuntimeDetector adds a plugin detector owned by runtimeID. A runtime
// may register several adapter keys; re-registering the same key replaces it.
// The runtime id is the authoritative identity used in claims and revocation.
func (a *Arbitrator) RegisterRuntimeDetector(runtimeID string, key AdapterKey, d TerminalDetector) error {
	if a == nil {
		return errors.New("agentexec: nil arbitrator")
	}
	if runtimeID == "" {
		return errors.New("agentexec: runtime detector requires a runtime id")
	}
	if d == nil {
		return fmt.Errorf("agentexec: nil detector for runtime %q", runtimeID)
	}
	if !key.valid() {
		return fmt.Errorf("agentexec: incomplete adapter key %q/%q", key.Family, key.Protocol)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextEpoch++
	if a.runtimes[runtimeID] == nil {
		a.runtimes[runtimeID] = map[AdapterKey]runtimeRegistration{}
	}
	a.runtimes[runtimeID][key] = runtimeRegistration{detector: d, epoch: a.nextEpoch}
	return nil
}

// RevokeRuntime drops every detector owned by runtimeID and immediately removes
// that runtime's claims from the cached claim set, re-arbitrating the remainder.
// It returns the panes whose cached claim was removed.
func (a *Arbitrator) RevokeRuntime(runtimeID string) []PaneRef {
	if a == nil || runtimeID == "" {
		return nil
	}
	a.mu.Lock()
	delete(a.runtimes, runtimeID)
	a.mu.Unlock()
	removed, _ := a.book.revoke(runtimeID)
	return removed
}

// CachedClaim returns the current winning claim for a pane from the last scan,
// if any. The query ref is canonicalized so an empty Kind and "herdr" hit the
// same cached pane.
func (a *Arbitrator) CachedClaim(pane PaneRef) (PaneClaim, bool) {
	return a.book.claim(pane.Canonical())
}

// CachedClaims returns clones of the current winning claims from the last scan.
func (a *Arbitrator) CachedClaims() []PaneClaim {
	return a.book.snapshotWinners()
}

// entries snapshots the detector set: built-in table entries first (in
// deterministic key order), then dynamic runtime entries ordered by runtime id
// and key. Order does not affect the winner (the comparator is total), but it
// makes diagnostics deterministic.
func (a *Arbitrator) entries() []detectorEntry {
	var out []detectorEntry
	if a.reg != nil {
		for _, key := range a.reg.Detectors.Keys() {
			if d, ok := a.reg.Detectors.Lookup(key); ok && d != nil {
				out = append(out, detectorEntry{key: key, detector: d})
			}
		}
	}
	a.mu.RLock()
	runtimeIDs := make([]string, 0, len(a.runtimes))
	for id := range a.runtimes {
		runtimeIDs = append(runtimeIDs, id)
	}
	slices.Sort(runtimeIDs)
	for _, id := range runtimeIDs {
		keys := make([]AdapterKey, 0, len(a.runtimes[id]))
		for k := range a.runtimes[id] {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareAdapterKey)
		for _, k := range keys {
			reg := a.runtimes[id][k]
			if reg.detector != nil {
				out = append(out, detectorEntry{
					key:       k,
					runtimeID: RuntimeID(id),
					detector:  reg.detector,
					epoch:     reg.epoch,
				})
			}
		}
	}
	a.mu.RUnlock()
	return out
}

// entryCurrentLocked reports whether an entry captured by a scan is still the
// live registration: built-in entries never change, while a dynamic entry must
// still exist under its runtime/key with the exact generation the scan ran. The
// caller must hold a.mu (read lock is enough).
func (a *Arbitrator) entryCurrentLocked(e detectorEntry) bool {
	if e.runtimeID == "" {
		return true
	}
	reg, ok := a.runtimes[string(e.runtimeID)][e.key]
	return ok && reg.epoch == e.epoch
}

// Scan runs every detector against panes with per-detector timeout and panic
// isolation, then arbitrates the normalized claims. It never returns an error:
// detector failures are degraded into ScanResult.Diagnostics so one driver can
// never block the others.
func (a *Arbitrator) Scan(ctx context.Context, panes []TerminalSnapshot) ScanResult {
	if a == nil {
		return ScanResult{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	scanCtx, cancel := context.WithTimeout(ctx, a.opts.ScanBudget)
	defer cancel()

	entries := a.entries()
	outcomes := make([]detectorOutcome, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		go func(i int, e detectorEntry) {
			defer wg.Done()
			dctx, dcancel := context.WithTimeout(scanCtx, a.opts.PerDetectorTimeout)
			defer dcancel()
			defer func() {
				if r := recover(); r != nil {
					outcomes[i] = detectorOutcome{
						diag: DetectorDiagnostic{
							Adapter:   e.key,
							RuntimeID: e.runtimeID,
							Kind:      DiagnosticPanic,
							Message:   fmt.Sprintf("detector panic: %v", r),
						},
					}
				}
			}()
			claims, err := e.detector.Detect(dctx, panes)
			if err != nil {
				kind := DiagnosticError
				if errors.Is(err, context.DeadlineExceeded) || errors.Is(dctx.Err(), context.DeadlineExceeded) {
					kind = DiagnosticTimeout
				}
				outcomes[i] = detectorOutcome{diag: DetectorDiagnostic{
					Adapter:   e.key,
					RuntimeID: e.runtimeID,
					Kind:      kind,
					Message:   err.Error(),
				}}
				return
			}
			outcomes[i] = detectorOutcome{claims: claims}
		}(i, e)
	}
	wg.Wait()

	res := ScanResult{}
	// scannedClaim keeps the source registration of each normalized claim so the
	// commit can fence out claims from a runtime revoked/replaced mid-scan.
	scanned := make([]scannedClaim, 0)
	for i, e := range entries {
		o := outcomes[i]
		if o.diag.Kind != "" {
			res.Diagnostics = append(res.Diagnostics, o.diag)
			continue
		}
		for _, c := range o.claims {
			if !c.Pane.valid() {
				res.Diagnostics = append(res.Diagnostics, DetectorDiagnostic{
					Adapter:   e.key,
					RuntimeID: e.runtimeID,
					Kind:      DiagnosticInvalidClaim,
					Message:   "claim without a pane ref",
				})
				continue
			}
			c = c.Clone()
			// Identity is authoritative from the registration, never the
			// payload: stamp the registered adapter key and runtime id
			// unconditionally so a detector cannot impersonate another family.
			c.Adapter = e.key
			c.RuntimeID = e.runtimeID
			c.Pane = c.Pane.Canonical()
			scanned = append(scanned, scannedClaim{claim: c, entry: e})
		}
	}

	// Commit under the registry lock so the freshness check and the cache replace
	// are one critical section: RevokeRuntime's deletion takes the same lock, so
	// an in-flight scan can never re-insert a revoked runtime's claims.
	a.mu.Lock()
	normalized := make([]PaneClaim, 0, len(scanned))
	for _, sc := range scanned {
		if !a.entryCurrentLocked(sc.entry) {
			continue
		}
		normalized = append(normalized, sc.claim)
	}
	res.Claims, res.Conflicts, res.Rejections = arbitrateClaims(normalized)
	a.book.replace(normalized)
	a.mu.Unlock()
	return res
}

type scannedClaim struct {
	claim PaneClaim
	entry detectorEntry
}

type detectorOutcome struct {
	claims []PaneClaim
	diag   DetectorDiagnostic
}

// compareAdapterKey orders keys family then protocol lexicographically.
func compareAdapterKey(a, b AdapterKey) int {
	if a.Family != b.Family {
		if a.Family < b.Family {
			return -1
		}
		return 1
	}
	if a.Protocol != b.Protocol {
		if a.Protocol < b.Protocol {
			return -1
		}
		return 1
	}
	return 0
}

// compareClaims returns >0 when a should win over b under the total arbitration
// order: evidence rank, confidence, built-in priority, explicit priority,
// adapter key, then session id for deterministic tie-breaking.
func compareClaims(a, b PaneClaim) int {
	if d := compareInt(claimEvidenceRank(a), claimEvidenceRank(b)); d != 0 {
		return d
	}
	if d := compareInt(confidenceRank(a.Confidence), confidenceRank(b.Confidence)); d != 0 {
		return d
	}
	aBuiltin, bBuiltin := a.RuntimeID == "", b.RuntimeID == ""
	if aBuiltin != bBuiltin {
		if aBuiltin {
			return 1
		}
		return -1
	}
	if d := compareInt(a.Priority, b.Priority); d != 0 {
		return d
	}
	// Smaller adapter key wins deterministically.
	if d := compareAdapterKey(b.Adapter, a.Adapter); d != 0 {
		return d
	}
	if a.SessionID != b.SessionID {
		if a.SessionID < b.SessionID {
			return 1
		}
		return -1
	}
	// Last resort: a stable evidence signature keeps the order total.
	return compareInt(evidenceSignature(a), evidenceSignature(b))
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// evidenceSignature gives a stable comparable string for identical claims.
func evidenceSignature(c PaneClaim) int {
	h := 0
	for _, e := range c.Evidence {
		h = h*31 + int(evidenceRank(e.Kind)) + len(e.Detail)
	}
	if c.SharedWriter {
		h++
	}
	return h
}

// decisiveReason names the first dimension where winner and runner-up differ.
func decisiveReason(winner, runner PaneClaim) string {
	switch {
	case claimEvidenceRank(winner) != claimEvidenceRank(runner):
		return "evidence"
	case confidenceRank(winner.Confidence) != confidenceRank(runner.Confidence):
		return "confidence"
	case (winner.RuntimeID == "") != (runner.RuntimeID == ""):
		return "builtin"
	case winner.Priority != runner.Priority:
		return "priority"
	case compareAdapterKey(winner.Adapter, runner.Adapter) != 0:
		return "adapter"
	case winner.SessionID != runner.SessionID:
		return "session"
	default:
		return "identical"
	}
}

// arbitrateClaims groups claims by pane, applies the shared-writer fail-closed
// rule and picks a deterministic winner per pane. It is pure and also used to
// re-arbitrate the cached set after a runtime revocation.
func arbitrateClaims(claims []PaneClaim) (winners []PaneClaim, conflicts []ClaimConflict, rejections []ClaimRejection) {
	byPane := map[PaneRef][]PaneClaim{}
	order := make([]PaneRef, 0)
	for _, c := range claims {
		// Normalize at the arbitration boundary so an empty Kind and "herdr"
		// group, conflict and win as the same pane.
		c.Pane = c.Pane.Canonical()
		if _, ok := byPane[c.Pane]; !ok {
			order = append(order, c.Pane)
		}
		byPane[c.Pane] = append(byPane[c.Pane], c)
	}
	slices.SortFunc(order, func(a, b PaneRef) int { return compareStrings(a.String(), b.String()) })

	for _, pane := range order {
		all := byPane[pane]
		eligible := make([]PaneClaim, 0, len(all))
		for _, c := range all {
			if c.SharedWriter && !c.hasExclusivePaneBinding() {
				rejections = append(rejections, ClaimRejection{
					Pane:      pane,
					Adapter:   c.Adapter,
					RuntimeID: c.RuntimeID,
					Reason:    RejectSharedWriter,
					Detail:    "shared writer claim has no explicit per-pane argv/resume",
				})
				continue
			}
			eligible = append(eligible, c)
		}
		if len(eligible) == 0 {
			continue
		}
		// compareClaims returns >0 when a outranks b; SortFunc expects <0 to
		// place a first, so negate to put the winner at index zero.
		slices.SortFunc(eligible, func(a, b PaneClaim) int { return -compareClaims(a, b) })
		winner := eligible[0].Clone()
		winners = append(winners, winner)
		if len(eligible) > 1 {
			contenders := make([]PaneClaim, len(eligible))
			for i, c := range eligible {
				contenders[i] = c.Clone()
			}
			conflicts = append(conflicts, ClaimConflict{
				Pane:       pane,
				Winner:     winner.Clone(),
				Contenders: contenders,
				DecidedBy:  decisiveReason(eligible[0], eligible[1]),
			})
		}
	}
	return winners, conflicts, rejections
}

func compareStrings(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// claimBook keeps the latest normalized claim set and its winners. All access is
// guarded; stored claims are copied on the way in and out.
type claimBook struct {
	mu      sync.RWMutex
	all     []PaneClaim
	winners []PaneClaim
}

func newClaimBook() *claimBook { return &claimBook{} }

func (b *claimBook) replace(all []PaneClaim) []PaneClaim {
	all = canonicalizeClaims(all)
	winners, _, _ := arbitrateClaims(all)
	b.mu.Lock()
	b.all = cloneClaims(all)
	b.winners = cloneClaims(winners)
	b.mu.Unlock()
	return cloneClaims(winners)
}

func canonicalizeClaims(in []PaneClaim) []PaneClaim {
	if in == nil {
		return nil
	}
	out := make([]PaneClaim, len(in))
	for i, c := range in {
		c.Pane = c.Pane.Canonical()
		out[i] = c
	}
	return out
}

func (b *claimBook) revoke(runtimeID string) (removed []PaneRef, winners []PaneClaim) {
	b.mu.Lock()
	defer b.mu.Unlock()
	want := RuntimeID(runtimeID)
	kept := make([]PaneClaim, 0, len(b.all))
	seen := map[PaneRef]bool{}
	for _, c := range b.all {
		if c.RuntimeID == want {
			if !seen[c.Pane] {
				seen[c.Pane] = true
				removed = append(removed, c.Pane)
			}
			continue
		}
		kept = append(kept, c)
	}
	w, _, _ := arbitrateClaims(kept)
	b.all = kept
	b.winners = w
	return removed, cloneClaims(w)
}

func (b *claimBook) claim(pane PaneRef) (PaneClaim, bool) {
	pane = pane.Canonical()
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, c := range b.winners {
		if c.Pane == pane {
			return c.Clone(), true
		}
	}
	return PaneClaim{}, false
}

func (b *claimBook) snapshotWinners() []PaneClaim {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return cloneClaims(b.winners)
}

func cloneClaims(in []PaneClaim) []PaneClaim {
	if in == nil {
		return nil
	}
	out := make([]PaneClaim, len(in))
	for i, c := range in {
		out[i] = c.Clone()
	}
	return out
}
