// Package proposalbrief implements proposal-brief, the document-surface
// Decision Brief extension for the domain-neutral outbound contract.
//
// Prepare runs the deterministic four-rule document precheck and returns
// advisory annotations plus stable guard codes. When a model is configured and
// the document is decision-review eligible, it additionally runs the single-pass
// Decision Brief loop and returns the marker-enveloped candidate; any model or
// guard failure fails open to the deterministic result and never blocks send.
// Observe records doc_write events in a bounded anonymous ledger keyed by
// non-reversible document hashes.
//
// The extension depends only on the public SDK and the standard library and
// never writes or sends anything itself.
package proposalbrief

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

const (
	extensionID      = "proposal-brief"
	extensionVersion = "0.1.0"

	surfaceDocument = "document"
	kindDocWrite    = "doc_write"

	// minBodyRunes is the skeleton's minimum useful brief length.
	minBodyRunes = 40
	// wirePrepareTextMaxRunes/ModelMaxRunes mirror OutboundPrepareResult's
	// schema bounds so an oversized candidate can never invalidate the whole
	// result and lose the deterministic annotations.
	wirePrepareTextMaxRunes  = 100000
	wirePrepareModelMaxRunes = 128
)

// knownPurposes are the document intents this extension validates. They mirror
// the Core communication-intent closed set (visiblewrite IntentPurpose); the
// wire vocabulary itself is open, but an intent outside this set is rejected as
// invalid context so the hub fails open rather than applying document rules to
// an unknown form.
var knownPurposes = map[string]bool{
	"inform":          true,
	"ask":             true,
	"review":          true,
	"signoff":         true,
	"proposal_review": true,
}

// ledger holds process-local call counters. It never retains document content
// or references; the privacy-safe document ledger is writeLedger.
type ledger struct {
	mu sync.Mutex

	prepareCalls int64
	prechecks    int64
	docWrites    int64
}

func newLedger() *ledger {
	return &ledger{}
}

type ledgerSnapshot struct {
	PrepareCalls int64
	Prechecks    int64
	DocWrites    int64
}

func (l *ledger) snapshot() ledgerSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ledgerSnapshot{
		PrepareCalls: l.prepareCalls,
		Prechecks:    l.prechecks,
		DocWrites:    l.docWrites,
	}
}

func (l *ledger) recordPrepare() {
	l.mu.Lock()
	l.prepareCalls++
	l.mu.Unlock()
}

func (l *ledger) recordPrechecks(n int) {
	l.mu.Lock()
	l.prechecks += int64(n)
	l.mu.Unlock()
}

func (l *ledger) recordDocWrite() {
	l.mu.Lock()
	l.docWrites++
	l.mu.Unlock()
}

// briefHandler answers outbound.prepare and outbound.observe for documents.
type briefHandler struct {
	stats  *ledger
	writes *writeLedger
	engine *documentBriefEngine
	now    func() time.Time
}

func newBriefHandler() *briefHandler {
	return &briefHandler{
		stats:  newLedger(),
		writes: newWriteLedger(time.Now),
		engine: newDocumentBriefEngine(nil),
		now:    time.Now,
	}
}

// Prepare runs the document prechecks and optionally composes a Decision Brief.
func (h *briefHandler) Prepare(ctx context.Context, p wire.OutboundPrepareParams) (wire.OutboundPrepareResult, error) {
	h.stats.recordPrepare()

	if p.Surface != surfaceDocument {
		return wire.OutboundPrepareResult{}, nil
	}

	body := strings.TrimSpace(p.Text)
	if body == "" {
		return wire.OutboundPrepareResult{}, &ext.Error{
			Code:    "invalid_params",
			Message: "proposal-brief: document text must not be empty",
		}
	}
	purpose := strings.ToLower(strings.TrimSpace(p.Purpose))
	if !knownPurposes[purpose] {
		return wire.OutboundPrepareResult{}, &ext.Error{
			Code:    "invalid_params",
			Message: "proposal-brief: unknown purpose " + p.Purpose,
		}
	}

	now := h.now()
	// The neutral prepare contract carries no reference for the document being
	// prepared, so its own staleness cannot be resolved here. Links found in the
	// body are REFERENCES to other documents and must never be passed as the
	// current document's localRecord: a new draft linking an old doc would
	// otherwise be falsely told that the draft itself is stale.
	report := PrecheckProposalDoc(body, nil, nil, now)

	annotations := skeletonPrecheck(p, body)
	annotations = append(annotations, precheckAnnotations(report)...)
	annotations = append(annotations, referencedDocStaleAnnotations(h.staleReferencedDocs(body, now))...)
	h.stats.recordPrechecks(len(annotations))

	// Deterministic rule codes are stable machine signals regardless of whether
	// the model runs.
	guardCodes := sortedUniqueCodes(report.Codes())
	out := wire.OutboundPrepareResult{
		Annotations: annotations,
		GuardCodes:  guardCodes,
	}

	outcome := h.engine.compose(ctx, p, body, report)
	if model := boundedRunes(outcome.model, wirePrepareModelMaxRunes); model != "" {
		out.Model = model
	}
	if len(outcome.guardCodes) > 0 {
		out.GuardCodes = sortedUniqueCodes(out.GuardCodes, outcome.guardCodes)
	}
	if outcome.composed && utf8.RuneCountInString(outcome.finalText) <= wirePrepareTextMaxRunes {
		// A validated brief is the candidate; the hub re-validates the envelope
		// through its authoritative visible-write airlock.
		out.Text = outcome.finalText
		return out, nil
	}

	// No usable brief candidate (no model, ineligible, guard rejection, or the
	// envelope would exceed the wire text bound): leave out.Text empty so Core
	// classifies it as empty_candidate rather than screening the whole raw
	// document as a bare brief candidate.
	return out, nil
}

// Observe records document-write events. A doc_write must carry an opaque
// document reference; an event without one is malformed context. The reference
// is reduced to an anonymous hash before storage.
func (h *briefHandler) Observe(_ context.Context, ev wire.OutboundObserveParams) error {
	if ev.Surface != surfaceDocument || ev.Kind != kindDocWrite {
		return nil
	}
	ref := strings.TrimSpace(ev.DocRef)
	if ref == "" {
		return &ext.Error{Code: "invalid_params", Message: "proposal-brief: doc_write requires doc_ref"}
	}
	h.stats.recordDocWrite()
	at := ev.Timestamp
	if at.IsZero() {
		at = h.now()
	}
	h.writes.Record(ref, at)
	return nil
}

// staleReferencedDocs resolves the anonymous ledger records for document links
// extracted from the body that are agent-written and unchanged for more than the
// stale threshold. These are linked/referenced documents, not the document being
// prepared: every extension-observed write originates from an agent document
// operation, but a body link points at another document. The returned records
// therefore drive a clearly-attributed referenced-document hint and are never
// used as the current draft's localRecord.
func (h *briefHandler) staleReferencedDocs(body string, now time.Time) []DocWriteRecord {
	keys := ExtractDocRefKeys(body)
	if len(keys) == 0 || now.IsZero() {
		return nil
	}
	var stale []DocWriteRecord
	for _, key := range keys {
		at, _, ok := h.writes.LookupNormalized(key)
		if !ok || at.IsZero() {
			continue
		}
		if now.Sub(at) <= docPrecheckStaleThreshold {
			continue
		}
		stale = append(stale, NewDocWriteRecord(key, at, "", DocOriginAgent, "doc_write"))
	}
	return stale
}

// referencedDocStaleAnnotations maps stale linked documents onto a gentle,
// explicitly-attributed annotation. It deliberately uses a code distinct from
// stale_agent_doc_gt_7d, which means the document currently being drafted.
func referencedDocStaleAnnotations(records []DocWriteRecord) []wire.OutboundAnnotation {
	if len(records) == 0 {
		return nil
	}
	return []wire.OutboundAnnotation{{
		Code:     "brief.referenced_doc_stale",
		Severity: "info",
		Message:  "A document referenced (linked) from this draft was last updated by an agent more than 7 days ago; verify the linked document is still current before relying on it.",
	}}
}

// precheckAnnotations maps the four deterministic engine findings onto the
// neutral annotation contract.
func precheckAnnotations(report DocPrecheckReport) []wire.OutboundAnnotation {
	findings := report.Findings()
	if len(findings) == 0 {
		return nil
	}
	out := make([]wire.OutboundAnnotation, 0, len(findings))
	for _, f := range findings {
		severity := "soft"
		if f.Code() == DocPrecheckStaleAgentDoc {
			severity = "info"
		}
		message := f.Guidance()
		if token := f.Token(); token != "" {
			message = message + ": " + token
		}
		out = append(out, wire.OutboundAnnotation{
			Code:     f.Code().String(),
			Severity: severity,
			Message:  message,
		})
	}
	return out
}

// skeletonPrecheck is the lightweight structural checklist the extension
// shipped with. Each finding is advisory: severity soft/info and a stable code
// the hub can display or aggregate.
func skeletonPrecheck(p wire.OutboundPrepareParams, body string) []wire.OutboundAnnotation {
	var out []wire.OutboundAnnotation
	if strings.TrimSpace(p.Ask) == "" {
		out = append(out, wire.OutboundAnnotation{
			Code: "brief.objective_missing", Severity: "soft",
			Message: "No objective or ask was provided for this brief.",
		})
	}
	if utf8.RuneCountInString(body) < minBodyRunes {
		out = append(out, wire.OutboundAnnotation{
			Code: "brief.body_too_short", Severity: "info",
			Message: "The document body is too short to summarize a decision.",
		})
	}
	if strings.EqualFold(strings.TrimSpace(p.Purpose), "signoff") && !strings.Contains(strings.ToLower(body), "decision") {
		out = append(out, wire.OutboundAnnotation{
			Code: "brief.decision_unstated", Severity: "soft",
			Message: "A sign-off brief should state the decision being approved.",
		})
	}
	return out
}

// boundedRunes truncates s to at most max runes without adding an ellipsis.
func boundedRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
