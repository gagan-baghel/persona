package proposalbrief

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

func longBody() string {
	return "We propose to adopt the new review flow. The team will roll it out in two stages and keep the old path available."
}

func TestPrepareDocumentReturnsPrechecks(t *testing.T) {
	h := newBriefHandler()
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "document", Purpose: "review", Text: longBody(),
	})
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, a := range res.Annotations {
		codes[a.Code] = true
		if a.Severity != "soft" && a.Severity != "info" {
			t.Fatalf("bad severity %q", a.Severity)
		}
	}
	if !codes["brief.objective_missing"] {
		t.Fatalf("expected objective_missing annotation, got %+v", res.Annotations)
	}
	if res.Text != "" {
		t.Fatalf("already-normal body should yield no candidate text, got %q", res.Text)
	}
	if got := h.stats.snapshot(); got.PrepareCalls != 1 || got.Prechecks != int64(len(res.Annotations)) {
		t.Fatalf("stats = %+v", got)
	}
}

func TestPrepareSignoffFlagsUnstatedDecision(t *testing.T) {
	h := newBriefHandler()
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "document", Purpose: "signoff", Ask: "Please approve", Text: longBody(),
	})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range res.Annotations {
		if a.Code == "brief.decision_unstated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected decision_unstated for a sign-off without the word decision: %+v", res.Annotations)
	}
}

func TestPrepareLeavesTextEmptyWhenNotComposedWithTrailingWhitespace(t *testing.T) {
	h := newBriefHandler()
	for _, tc := range []struct {
		name    string
		purpose string
		raw     string
	}{
		{"inform with trailing whitespace", "inform", "Title   \n\n\n\nBody line   \n"},
		{"proposal_review without model and trailing whitespace", "proposal_review", "# Proposal   \n\n## Background\nDetails with trailing spaces.   \n\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
				Surface: "document", Purpose: tc.purpose, Ask: "summarize", Text: tc.raw,
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != "" {
				t.Fatalf("when !outcome.composed, out.Text must be empty (avoid spurious doc_guard_rejected), got %q", res.Text)
			}
		})
	}
}

func TestPrepareRejectsInvalidDocumentContext(t *testing.T) {
	cases := []struct {
		name   string
		params wire.OutboundPrepareParams
	}{
		{"empty body", wire.OutboundPrepareParams{Surface: "document", Purpose: "review", Text: "  "}},
		{"unknown purpose", wire.OutboundPrepareParams{Surface: "document", Purpose: "celebrate", Text: longBody()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newBriefHandler()
			_, err := h.Prepare(context.Background(), tc.params)
			var coded *ext.Error
			if !errors.As(err, &coded) || coded.Code != "invalid_params" {
				t.Fatalf("want invalid_params, got %v", err)
			}
		})
	}
}

func TestPrepareAcceptsCoreIntentPurposes(t *testing.T) {
	// Every Core visiblewrite IntentPurpose string must pass the gate; the
	// proposal_review value is the engine's primary generation trigger and must
	// not be rejected as unknown. Matching is case/space tolerant like Core's
	// ParseIntentPurpose.
	for _, purpose := range []string{"inform", "ask", "review", "signoff", "proposal_review", "PROPOSAL_REVIEW"} {
		h := newBriefHandler()
		_, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
			Surface: "document", Purpose: purpose, Text: longBody(),
		})
		if err != nil {
			t.Fatalf("purpose %q must be accepted, got %v", purpose, err)
		}
	}
}

func TestPrepareIgnoresMessageSurface(t *testing.T) {
	h := newBriefHandler()
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "message", Purpose: "inform", Text: "hi",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Annotations) != 0 || res.Text != "" {
		t.Fatalf("message calls must be ignored by the document extension: %+v", res)
	}
}

func TestObserveLedgerCountsDocWrites(t *testing.T) {
	h := newBriefHandler()
	ev := func(ref string) wire.OutboundObserveParams {
		return wire.OutboundObserveParams{
			Surface: "document", Kind: "doc_write", DocRef: ref, Timestamp: time.Now(),
		}
	}
	if err := h.Observe(context.Background(), ev("doc-1")); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(context.Background(), ev("doc-1")); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(context.Background(), ev("doc-2")); err != nil {
		t.Fatal(err)
	}
	// Other surfaces/kinds are ignored.
	if err := h.Observe(context.Background(), wire.OutboundObserveParams{Surface: "message", Kind: "sent"}); err != nil {
		t.Fatal(err)
	}
	if got := h.stats.snapshot(); got.DocWrites != 3 {
		t.Fatalf("stats = %+v, want 3 doc writes", got)
	}
	if _, count, ok := h.writes.Lookup("doc-1"); !ok || count != 2 {
		t.Fatalf("doc-1 count = %d ok=%v, want 2", count, ok)
	}
	if _, count, ok := h.writes.Lookup("doc-2"); !ok || count != 1 {
		t.Fatalf("doc-2 count = %d ok=%v, want 1", count, ok)
	}
}

func TestObserveRequiresDocRef(t *testing.T) {
	h := newBriefHandler()
	err := h.Observe(context.Background(), wire.OutboundObserveParams{Surface: "document", Kind: "doc_write"})
	var coded *ext.Error
	if !errors.As(err, &coded) || coded.Code != "invalid_params" {
		t.Fatalf("want invalid_params for missing doc_ref, got %v", err)
	}
	if got := h.stats.snapshot(); got.DocWrites != 0 {
		t.Fatalf("rejected event must not be ledgered: %+v", got)
	}
}

func TestObserveLedgerBoundsDistinctDocs(t *testing.T) {
	h := newBriefHandler()
	// Exercise the anonymous ledger's own capacity with a smaller cap so the
	// test stays fast while proving FIFO bound behavior through Observe.
	h.writes.maxCap = 256
	for i := 0; i < 306; i++ {
		if err := h.Observe(context.Background(), wire.OutboundObserveParams{
			Surface: "document", Kind: "doc_write", DocRef: "doc-" + strconv.Itoa(i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.writes.Len(); got > 256 {
		t.Fatalf("ledger keys = %d, bound 256", got)
	}
	if got := h.stats.snapshot(); got.DocWrites != 306 {
		t.Fatalf("total = %d, want every event counted", got.DocWrites)
	}
}

func TestObserveNeverRetainsRawReference(t *testing.T) {
	h := newBriefHandler()
	const secretToken = "DOCTOKENRAWSECRET999"
	rawURL := "https://team.feishu.cn/docx/" + secretToken
	if err := h.Observe(context.Background(), wire.OutboundObserveParams{
		Surface: "document", Kind: "doc_write", DocRef: rawURL,
	}); err != nil {
		t.Fatal(err)
	}
	for key := range h.writes.snapshotCounts() {
		if strings.Contains(key, secretToken) || strings.Contains(key, "feishu") || strings.Contains(key, "http") {
			t.Fatalf("ledger retained non-anonymous key %q", key)
		}
	}
}

func TestPrepareWithoutCorpusDoesNotFlagUndefinedCodename(t *testing.T) {
	h := newBriefHandler()
	// outbound.prepare carries no conversation corpus, so the handler passes nil.
	doc := "# Rollout Proposal\n\n## Background\nWe are migrating KRONOS and Track Z9 next quarter.\n"
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "document", Purpose: "review", Ask: "Review", Text: doc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if containsCode(res.GuardCodes, "undefined_codename") {
		t.Fatalf("nil corpus must not produce undefined_codename guard code: %v", res.GuardCodes)
	}
	for _, a := range res.Annotations {
		if a.Code == "undefined_codename" {
			t.Fatalf("nil corpus must not produce undefined_codename annotation: %+v", a)
		}
	}
}

func TestPrepareNewDraftLinkingStaleNotionDocIsNotSelfStale(t *testing.T) {
	h := newBriefHandler()
	const staleRef = "https://team.notion.so/Old-Proposal-A-abc123"
	old := time.Now().Add(-12 * 24 * time.Hour)
	if err := h.Observe(context.Background(), wire.OutboundObserveParams{
		Surface: "document", Kind: "doc_write", DocRef: staleRef, Timestamp: old,
	}); err != nil {
		t.Fatal(err)
	}

	// Proposal B is a brand-new draft that only references the old Notion doc A.
	body := "# New Proposal B\n\n## Background\nThis plan builds on the older analysis in " +
		staleRef + " but is a fresh document.\n"
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "document", Purpose: "review", Ask: "Review", Text: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	if containsCode(res.GuardCodes, "stale_agent_doc_gt_7d") {
		t.Fatalf("new draft B referencing stale A must not report the draft itself stale: %v", res.GuardCodes)
	}
	var currentStale, referencedStale bool
	for _, a := range res.Annotations {
		if a.Code == "stale_agent_doc_gt_7d" {
			currentStale = true
		}
		if a.Code == "brief.referenced_doc_stale" {
			referencedStale = true
		}
	}
	if currentStale {
		t.Fatalf("current-draft stale annotation must be absent: %+v", res.Annotations)
	}
	if !referencedStale {
		t.Fatalf("expected a referenced-document stale hint, got %+v", res.Annotations)
	}
}

func TestPrepareRecentReferencedDocIsNotFlaggedStale(t *testing.T) {
	h := newBriefHandler()
	const ref = "https://docs.google.com/document/d/recentDoc123/edit"
	if err := h.Observe(context.Background(), wire.OutboundObserveParams{
		Surface: "document", Kind: "doc_write", DocRef: ref, Timestamp: time.Now().Add(-2 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	body := "# Proposal\n\n## Background\nSee " + ref + " for the recent context.\n"
	res, err := h.Prepare(context.Background(), wire.OutboundPrepareParams{
		Surface: "document", Purpose: "review", Text: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range res.Annotations {
		if a.Code == "brief.referenced_doc_stale" || a.Code == "stale_agent_doc_gt_7d" {
			t.Fatalf("a recently updated referenced doc must not be stale: %+v", a)
		}
	}
}

func TestLedgerConcurrent(t *testing.T) {
	stats := newLedger()
	writes := newWriteLedger(time.Now)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stats.recordDocWrite()
			stats.recordPrepare()
			writes.Record("doc-shared", time.Now())
		}()
	}
	wg.Wait()
	got := stats.snapshot()
	if got.DocWrites != 32 || got.PrepareCalls != 32 {
		t.Fatalf("concurrent stats = %+v", got)
	}
	if _, count, ok := writes.Lookup("doc-shared"); !ok || count != 32 {
		t.Fatalf("concurrent writes count = %d ok=%v", count, ok)
	}
}
