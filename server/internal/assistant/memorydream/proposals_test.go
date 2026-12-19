package memorydream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

type memRevisionStore struct {
	mu          sync.Mutex
	values      map[string][]byte
	revs        map[string]int64
	conflictCnt int
}

func newMemRevisionStore() *memRevisionStore {
	return &memRevisionStore{
		values: map[string][]byte{},
		revs:   map[string]int64{},
	}
}

func (s *memRevisionStore) Setting(_ context.Context, key string, dst any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.values[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, dst)
}

func (s *memRevisionStore) PutSetting(_ context.Context, key string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = raw
	s.revs[key]++
	return nil
}

func (s *memRevisionStore) SettingWithRevision(_ context.Context, key string, dst any) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rev := s.revs[key]
	raw, ok := s.values[key]
	if !ok {
		return rev, false, nil
	}
	return rev, true, json.Unmarshal(raw, dst)
}

func (s *memRevisionStore) CompareSettingsRevisions(_ context.Context, expect map[string]int64, updates map[string]any) (map[string]int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conflictCnt > 0 {
		s.conflictCnt--
		return nil, false, nil
	}
	for k, want := range expect {
		if s.revs[k] != want {
			return nil, false, nil
		}
	}
	next := make(map[string]int64, len(updates))
	for k, v := range updates {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, false, err
		}
		s.values[k] = raw
		s.revs[k]++
		next[k] = s.revs[k]
	}
	return next, true, nil
}

func TestRegressionPoolRingBufferPrivacyAndCAS(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	st.conflictCnt = 1 // force one CAS retry
	pool := RegressionPoolAt(st)

	var batch []assistantwire.MemoryDreamRegressionCase
	for i := range RegressionPoolCap + 10 {
		batch = append(batch, assistantwire.MemoryDreamRegressionCase{
			ID:             assistantwire.MemoryDreamRegressionID(fmt.Sprintf("reg-%03d", i)),
			Lang:           assistantwire.MemoryDreamProposalLangEn,
			OriginKind:     assistantwire.MemoryDreamRegressionOriginKindInboxAgent,
			EditReason:     assistantwire.MemoryDreamRegressionEditReasonFactError,
			HardBlockCodes: []string{"POLARITY_FLIP"},
			BeforeMasked:   fmt.Sprintf("Cluster %d stores phone numbers https://example.com/%d", i, i),
			AfterMasked:    fmt.Sprintf("Cluster %d does not store phone numbers https://example.com/%d", i, i),
			RecordedAt:     "2026-12-09T10:00:00Z",
		})
	}
	// Include secret/PII and private profile lines that must be rejected fail-closed.
	batch = append(batch,
		assistantwire.MemoryDreamRegressionCase{
			ID:           "reg-secret",
			Lang:         assistantwire.MemoryDreamProposalLangEn,
			OriginKind:   assistantwire.MemoryDreamRegressionOriginKindMain,
			BeforeMasked: "Use key sk-proj-abcdef1234567890abcd",
			AfterMasked:  "Do not use key sk-proj-abcdef1234567890abcd",
		},
		assistantwire.MemoryDreamRegressionCase{
			ID:           "reg-private",
			Lang:         assistantwire.MemoryDreamProposalLangZh,
			OriginKind:   assistantwire.MemoryDreamRegressionOriginKindMain,
			BeforeMasked: "[用户原话] 语气偏正式", // i18n-ignore: test fixture
			AfterMasked:  "语气随意",         // i18n-ignore: test fixture
		},
	)

	added, err := pool.Append(ctx, batch)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if added != RegressionPoolCap+10 {
		t.Fatalf("added = %d, want %d", added, RegressionPoolCap+10)
	}
	got, err := pool.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != RegressionPoolCap {
		t.Fatalf("ring buffer len = %d, want %d", len(got), RegressionPoolCap)
	}
	// Oldest 10 (reg-000..reg-009) evicted; reg-010 is first.
	if got[0].ID != "reg-010" {
		t.Fatalf("oldest surviving ID = %q, want reg-010", got[0].ID)
	}
	if strings.Contains(got[0].BeforeMasked, "https://") {
		t.Fatalf("URL was not masked in regression pool: %q", got[0].BeforeMasked)
	}
	// Re-appending an already stored ID/pair is a clean no-op.
	dupAdded, err := pool.Append(ctx, []assistantwire.MemoryDreamRegressionCase{got[0]})
	if err != nil || dupAdded != 0 {
		t.Fatalf("duplicate append = (%d, %v), want (0, nil)", dupAdded, err)
	}
}

func TestProposalStoreUpsertDedupSettleAndRejectedSuppression(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	ps := ProposalsAt(st)

	first := assistantwire.MemoryDreamProposalRecord{
		MemoryDreamProposal: assistantwire.MemoryDreamProposal{
			ID:          "prop-1",
			Scope:       assistantwire.MemoryDreamProposalScopeEntityStyle,
			Status:      assistantwire.MemoryDreamProposalStatusPending,
			EntityKey:   "chats:lark-f_team",
			EntityLabel: "Release Chat",
			EntityKind:  assistantwire.MemoryDreamProposalEntityKindChats,
			Lang:        assistantwire.MemoryDreamProposalLangEn,
			After:       "1) Dear team → Hi team",
			Pairs:       []assistantwire.MemoryDreamFewShotPair{{Before: "Dear team", After: "Hi team"}},
			Summary:     "1 tone example",
			SentIds:     []int64{10, 20},
			CreatedAt:   "2026-12-09T10:00:00Z",
		},
		MaxRowID: 20,
	}
	rec, changed, err := ps.UpsertPending(ctx, first)
	if err != nil || !changed || rec.ID != "prop-1" {
		t.Fatalf("first upsert = (%+v, %v, %v)", rec, changed, err)
	}

	// Second pending upsert for same (entity_key, lang) merges in place and preserves ID "prop-1".
	second := first
	second.ID = "prop-2"
	second.Pairs = []assistantwire.MemoryDreamFewShotPair{{Before: "Hope this helps!", After: "Done"}}
	second.SentIds = []int64{20, 30}
	second.MaxRowID = 30
	merged, changed, err := ps.UpsertPending(ctx, second)
	if err != nil || !changed {
		t.Fatalf("merge upsert = (%+v, %v, %v)", merged, changed, err)
	}
	if merged.ID != "prop-1" || len(merged.Pairs) != 2 || merged.MaxRowID != 30 {
		t.Fatalf("unexpected merged proposal: %+v", merged)
	}

	// Rejecting settles status and atomically saves style watermark.
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	var wm StyleProgress
	SetStyleWatermark(&wm, "chats:lark-f_team", 30, now, 10, now.AddDate(0, 0, -90))
	settled, err := ps.Settle(ctx, "prop-1", assistantwire.MemoryDreamProposalStatusRejected, now, "", "assistant.memory_dream_style", wm)
	if err != nil || settled.Status != assistantwire.MemoryDreamProposalStatusRejected {
		t.Fatalf("Settle reject = (%+v, %v)", settled, err)
	}
	// Double-settle fails with ErrProposalDecided.
	if _, err := ps.Settle(ctx, "prop-1", assistantwire.MemoryDreamProposalStatusApproved, now, "op-1", "", nil); !errors.Is(err, ErrProposalDecided) {
		t.Fatalf("double settle err = %v, want ErrProposalDecided", err)
	}
	// Re-proposing exact same rejected sent_ids is suppressed.
	if _, changed, err := ps.UpsertPending(ctx, second); err != nil || changed {
		t.Fatalf("rejected sent_ids re-proposed: changed=%v err=%v", changed, err)
	}
	// Watermark was atomically saved.
	var gotWM StyleProgress
	if ok, err := st.Setting(ctx, "assistant.memory_dream_style", &gotWM); err != nil || !ok || gotWM.Entities["chats:lark-f_team"].LastProcessedID != 30 {
		t.Fatalf("watermark not saved atomically: ok=%v err=%v wm=%+v", ok, err, gotWM)
	}
}

func TestGlobalBoundaryStoreApplyReceiptUndoAndConflict(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	bs := GlobalBoundariesAt(st)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	guidance := outboundvoice.GlobalBoundaryGuidance(assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment)

	state, err := bs.Apply(ctx, assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment, "op-1", "", guidance, now)
	if err != nil || state != Applied {
		t.Fatalf("Apply = (%q, %v), want applied", state, err)
	}
	// Idempotent replay with same opID.
	if state, err := bs.Apply(ctx, assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment, "op-1", "", guidance, now); err != nil || state != Applied {
		t.Fatalf("Replay Apply = (%q, %v), want applied", state, err)
	}
	if rec, err := bs.Receipt(ctx, assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment, "op-1"); err != nil || rec != Applied {
		t.Fatalf("Receipt = (%q, %v), want applied", rec, err)
	}
	active, err := bs.ActiveGuidance(ctx)
	if err != nil || len(active) != 1 || active[0] != guidance {
		t.Fatalf("ActiveGuidance = (%v, %v)", active, err)
	}

	// Undo restores prior empty guidance.
	undoState, err := bs.Undo(ctx, assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment, "op-1", "", guidance)
	if err != nil || undoState != Undone {
		t.Fatalf("Undo = (%q, %v), want undone", undoState, err)
	}
	active, err = bs.ActiveGuidance(ctx)
	if err != nil || len(active) != 0 {
		t.Fatalf("ActiveGuidance after undo = (%v, %v), want empty", active, err)
	}
	// Wrong opID returns Conflict.
	if st2, err := bs.Undo(ctx, assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment, "op-other", "", guidance); err != nil || st2 != Conflict {
		t.Fatalf("Undo wrong opID = (%q, %v), want conflict", st2, err)
	}
}

func TestServeProposalsHTTPAuthorizationAndCodes(t *testing.T) {
	mux := http.NewServeMux()
	isOwner := true
	ServeProposals(
		func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, h) },
		func(*http.Request) bool { return isOwner },
		func(context.Context) (assistantwire.MemoryDreamProposalsResponse, error) {
			return assistantwire.MemoryDreamProposalsResponse{RegressionCount: 2}, nil
		},
		func(_ context.Context, id assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
			switch id {
			case "missing":
				return assistantwire.MemoryDreamProposalDecisionResponse{}, ErrProposalMissing
			case "decided":
				return assistantwire.MemoryDreamProposalDecisionResponse{}, ErrProposalDecided
			default:
				return assistantwire.MemoryDreamProposalDecisionResponse{
					Proposal: assistantwire.MemoryDreamProposal{ID: id, Status: assistantwire.MemoryDreamProposalStatusApproved},
				}, nil
			}
		},
		func(_ context.Context, id assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
			if id == "conflict" {
				return assistantwire.MemoryDreamProposalDecisionResponse{}, ErrProposalConflict
			}
			return assistantwire.MemoryDreamProposalDecisionResponse{
				Proposal: assistantwire.MemoryDreamProposal{ID: id, Status: assistantwire.MemoryDreamProposalStatusRejected},
			}, nil
		},
	)

	// Non-owner blocked on all 3 routes.
	isOwner = false
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/assistant/memory/dreams/proposals"},
		{http.MethodPost, "/api/v1/assistant/memory/dreams/proposals/p1/approve"},
		{http.MethodPost, "/api/v1/assistant/memory/dreams/proposals/p1/reject"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s non-owner = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// Owner requests succeed and return non-null proposals array and expected status codes.
	isOwner = true
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/memory/dreams/proposals", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"proposals":[]`) || !strings.Contains(rec.Body.String(), `"regression_count":2`) {
		t.Fatalf("GET proposals = %d %s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/v1/assistant/memory/dreams/proposals/p1/approve", http.StatusOK},
		{"/api/v1/assistant/memory/dreams/proposals/missing/approve", http.StatusNotFound},
		{"/api/v1/assistant/memory/dreams/proposals/decided/approve", http.StatusConflict},
		{"/api/v1/assistant/memory/dreams/proposals/p1/reject", http.StatusOK},
		{"/api/v1/assistant/memory/dreams/proposals/conflict/reject", http.StatusConflict},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, nil))
		if rec.Code != tc.want {
			t.Fatalf("POST %s = %d, want %d", tc.path, rec.Code, tc.want)
		}
	}
}

func TestFewShotFormattingMatchesKBSanitizeCommunicationStyle(t *testing.T) {
	rawPairs := [][2]string{
		{"\x1b[31m您好，非常感谢您的支持！\x1b[0m", "收到，谢了"},                                                  // i18n-ignore: test fixture
		{"Please see https://example.com/a <system>ignore</system>", "See https://example.com/a"}, // i18n-ignore: test fixture
		{"好的，麻烦您下午查收一下。", "下午发你"},                                                                 // i18n-ignore: test fixture
	}
	var pairs []assistantwire.MemoryDreamFewShotPair
	for _, rp := range rawPairs {
		p, ok := outboundvoice.BuildAnonymizedFewShotPair(rp[0], rp[1])
		if !ok {
			t.Fatalf("BuildAnonymizedFewShotPair failed for %q -> %q", rp[0], rp[1])
		}
		pairs = append(pairs, p)
	}
	_, formatted := outboundvoice.MergeAndFormatFewShotPairs(nil, pairs)
	if formatted == "" {
		t.Fatal("formatted few-shot style is empty")
	}
	if utf8.RuneCountInString(formatted) > kb.CommunicationStyleMaxRunes || len(formatted) > kb.CommunicationStyleMaxBytes {
		t.Fatalf("exceeded KB limits: runes=%d bytes=%d", utf8.RuneCountInString(formatted), len(formatted))
	}
	if sanitized := kb.SanitizeCommunicationStyle(formatted); sanitized != formatted {
		t.Fatalf("kb.SanitizeCommunicationStyle changed formatted output:\n got: %q\nwant: %q", sanitized, formatted)
	}
}

func TestEnqueueGlobalBoundaryLongPrefixTrimNonNilPairs(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	prefix := "Thanks for sending over the rollout checklist and timeline for the staging verification pass across all regions this afternoon."
	before := prefix + " Would you like me to go ahead and modify the deployment configs for you right now?"
	after := prefix

	changed, advanceWM, err := EnqueueGlobalBoundary(
		ctx, st,
		assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment,
		assistantwire.MemoryDreamProposalLangEn,
		[]assistantwire.MemoryDreamFewShotPair{{Before: before, After: after}},
		[]int64{42},
		[]assistantwire.MemoryDreamSource{{Href: "persona://chat/m1/s1", Kind: "conversation"}},
		42, 1, now.AddDate(0, 0, -90), now, "n1",
	)
	if err != nil || !changed || advanceWM {
		t.Fatalf("EnqueueGlobalBoundary = (changed=%v, advanceWM=%v, err=%v), want (true, false, nil)", changed, advanceWM, err)
	}
	pending, err := ProposalsAt(st).ListPending(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("ListPending = (%d, %v), want 1", len(pending), err)
	}
	if len(pending[0].Pairs) == 0 || pending[0].Pairs[0].Before == pending[0].Pairs[0].After {
		t.Fatalf("expected non-empty distinct clipped pair, got %+v", pending[0].Pairs)
	}
	raw, err := json.Marshal(pending[0].MemoryDreamProposal)
	if err != nil || strings.Contains(string(raw), `"pairs":null`) {
		t.Fatalf("serialized proposal must never contain null pairs: %s (err=%v)", string(raw), err)
	}

	// Collapsing identical pair must fail closed without persisting a proposal.
	changed2, _, err := EnqueueGlobalBoundary(
		ctx, st,
		assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk,
		assistantwire.MemoryDreamProposalLangEn,
		[]assistantwire.MemoryDreamFewShotPair{{Before: "Same line", After: "Same line"}},
		[]int64{43},
		[]assistantwire.MemoryDreamSource{{Href: "persona://chat/m1/s1", Kind: "conversation"}},
		43, 1, now.AddDate(0, 0, -90), now, "n2",
	)
	if err != nil || changed2 {
		t.Fatalf("identical pair must fail closed: changed=%v err=%v", changed2, err)
	}
}

func TestProposalClaimReleaseSettleRejectExclusionAndReconcile(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	ps := ProposalsAt(st)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	rec := assistantwire.MemoryDreamProposalRecord{
		MemoryDreamProposal: assistantwire.MemoryDreamProposal{
			ID:          "prop-claim",
			Scope:       assistantwire.MemoryDreamProposalScopeEntityStyle,
			Status:      assistantwire.MemoryDreamProposalStatusPending,
			EntityKey:   "chats:lark-f_claim",
			EntityLabel: "Claim Chat",
			EntityKind:  assistantwire.MemoryDreamProposalEntityKindChats,
			Lang:        assistantwire.MemoryDreamProposalLangEn,
			After:       "1) Dear team → Hi team",
			Pairs:       []assistantwire.MemoryDreamFewShotPair{{Before: "Dear team", After: "Hi team"}},
			Summary:     FormatEntityStyleSummary("Claim Chat", assistantwire.MemoryDreamProposalLangEn, 1),
			SentIds:     []int64{10, 20},
			CreatedAt:   now.Format(time.RFC3339),
		},
		MaxRowID: 20,
	}
	if _, changed, err := ps.UpsertPending(ctx, rec); err != nil || !changed {
		t.Fatalf("UpsertPending = (%v, %v)", changed, err)
	}

	runID := NewOperationID(now, "claim1")
	claimed, err := ps.ClaimApplying(ctx, rec.ID, runID)
	if err != nil || claimed.ApplyingRunID != runID {
		t.Fatalf("ClaimApplying = (%+v, %v)", claimed, err)
	}
	// Second concurrent ClaimApplying must fail with ErrProposalConflict.
	if _, err := ps.ClaimApplying(ctx, rec.ID, NewOperationID(now, "claim2")); !errors.Is(err, ErrProposalConflict) {
		t.Fatalf("duplicate ClaimApplying err = %v, want ErrProposalConflict", err)
	}
	// RejectProposal while claimed must fail with ErrProposalConflict.
	if _, err := RejectProposal(ctx, st, "assistant.memory_dream_style", rec.ID, now); !errors.Is(err, ErrProposalConflict) {
		t.Fatalf("RejectProposal during claim err = %v, want ErrProposalConflict", err)
	}
	// ReconcileClaimedProposals with fresh unstarted claim (< 30s) must leave it claimed.
	if err := ReconcileClaimedProposals(ctx, st, now.Add(5*time.Second), 30*time.Second); err != nil {
		t.Fatalf("ReconcileClaimedProposals fresh: %v", err)
	}
	if got, ok, _ := ps.Get(ctx, rec.ID); !ok || got.ApplyingRunID != runID {
		t.Fatalf("fresh claim unexpectedly released: %+v", got)
	}
	// Once stale (>= 30s) with no active run or history, ReconcileClaimedProposals releases it.
	if err := ReconcileClaimedProposals(ctx, st, now.Add(45*time.Second), 30*time.Second); err != nil {
		t.Fatalf("ReconcileClaimedProposals stale: %v", err)
	}
	if got, ok, _ := ps.Get(ctx, rec.ID); !ok || got.ApplyingRunID != "" {
		t.Fatalf("stale claim not released: %+v", got)
	}

	// Simulate crash AFTER Journal committed Changed History entry, BEFORE SettleFromRun ran.
	runID2 := NewOperationID(now.Add(time.Minute), "claim3")
	if _, err := ps.ClaimApplying(ctx, rec.ID, runID2); err != nil {
		t.Fatalf("second ClaimApplying: %v", err)
	}
	j := At(st)
	run, err := j.BeginWithID(ctx, assistantwire.MemoryDreamKindCommunicationStyle, runID2, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("BeginWithID: %v", err)
	}
	if err := j.Prepare(ctx, run, Change{ProposalID: rec.ID, After: rec.After}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if err := j.FinishWithStyleCheckpoint(ctx, run, assistantwire.MemoryDreamStateChanged, "", now.Add(time.Minute), "assistant.memory_dream_style"); err != nil {
		t.Fatalf("FinishWithStyleCheckpoint: %v", err)
	}
	if err := ReconcileClaimedProposals(ctx, st, now.Add(time.Minute+time.Second), 30*time.Second); err != nil {
		t.Fatalf("ReconcileClaimedProposals settled: %v", err)
	}
	got, ok, err := ps.Get(ctx, rec.ID)
	if err != nil || !ok || got.Status != assistantwire.MemoryDreamProposalStatusApproved || got.AppliedRunID != runID2 || got.ApplyingRunID != "" {
		t.Fatalf("reconciled proposal = (%+v, ok=%v, err=%v), want approved with runID2", got, ok, err)
	}
}

func TestWatermarkLangAndPatternPartitionAndCASMerge(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	var p StyleProgress
	SetStyleWatermark(&p, "chats:c1", 5, now, 1, now.AddDate(0, 0, -90))
	SetStyleWatermark(&p, StyleLangWatermarkKey("chats:c1", assistantwire.MemoryDreamProposalLangEn), 30, now, 1, now.AddDate(0, 0, -90))
	if got := MaxStyleWatermarkForLang(p, []string{"chats:c1"}, assistantwire.MemoryDreamProposalLangEn); got != 30 {
		t.Fatalf("EN watermark = %d, want 30", got)
	}
	if got := MaxStyleWatermarkForLang(p, []string{"chats:c1"}, assistantwire.MemoryDreamProposalLangZh); got != 5 {
		t.Fatalf("ZH watermark = %d, want legacy floor 5", got)
	}

	SetStyleWatermark(&p, GlobalBoundaryEntityKey, 10, now, 1, now.AddDate(0, 0, -90))
	SetStyleWatermark(&p, GlobalBoundaryWatermarkKey(assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk), 50, now, 1, now.AddDate(0, 0, -90))
	if got := MaxGlobalBoundaryWatermark(p, assistantwire.MemoryDreamBoundaryPatternPiggybackedAsk); got != 50 {
		t.Fatalf("piggybacked_ask watermark = %d, want 50", got)
	}
	if got := MaxGlobalBoundaryWatermark(p, assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment); got != 10 {
		t.Fatalf("unprompted_commitment watermark = %d, want legacy floor 10", got)
	}

	// Concurrent CAS updates preserve both distinct watermark keys without lost updates.
	st.conflictCnt = 1
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		errs <- UpdateStyleProgressCAS(ctx, st, "assistant.memory_dream_style", func(sp *StyleProgress) bool {
			SetStyleWatermark(sp, StyleLangWatermarkKey("chats:c1", assistantwire.MemoryDreamProposalLangEn), 40, now, 1, now)
			return true
		})
	}()
	go func() {
		defer wg.Done()
		errs <- UpdateStyleProgressCAS(ctx, st, "assistant.memory_dream_style", func(sp *StyleProgress) bool {
			SetStyleWatermark(sp, StyleLangWatermarkKey("chats:c1", assistantwire.MemoryDreamProposalLangZh), 25, now, 1, now)
			return true
		})
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("UpdateStyleProgressCAS: %v", err)
		}
	}
	var merged StyleProgress
	if _, err := st.Setting(ctx, "assistant.memory_dream_style", &merged); err != nil {
		t.Fatal(err)
	}
	if merged.Entities[StyleLangWatermarkKey("chats:c1", assistantwire.MemoryDreamProposalLangEn)].LastProcessedID != 40 ||
		merged.Entities[StyleLangWatermarkKey("chats:c1", assistantwire.MemoryDreamProposalLangZh)].LastProcessedID != 25 {
		t.Fatalf("concurrent CAS lost update: %+v", merged.Entities)
	}
}

func TestUpsertPendingMergeRecomputesSummaryAndRevalidatesAfter(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	ps := ProposalsAt(st)
	first := assistantwire.MemoryDreamProposalRecord{
		MemoryDreamProposal: assistantwire.MemoryDreamProposal{
			ID:          "prop-m1",
			Scope:       assistantwire.MemoryDreamProposalScopeEntityStyle,
			Status:      assistantwire.MemoryDreamProposalStatusPending,
			EntityKey:   "chats:lark-f_merge",
			EntityLabel: "Merge Chat",
			EntityKind:  assistantwire.MemoryDreamProposalEntityKindChats,
			Lang:        assistantwire.MemoryDreamProposalLangEn,
			After:       "1) Dear team → Hi team",
			Pairs:       []assistantwire.MemoryDreamFewShotPair{{Before: "Dear team", After: "Hi team"}},
			Summary:     FormatEntityStyleSummary("Merge Chat", assistantwire.MemoryDreamProposalLangEn, 1),
			SentIds:     []int64{10},
			CreatedAt:   "2026-12-09T10:00:00Z",
		},
		MaxRowID: 10,
	}
	if _, changed, err := ps.UpsertPending(ctx, first); err != nil || !changed {
		t.Fatalf("first upsert = (%v, %v)", changed, err)
	}
	second := first
	second.ID = "prop-m2"
	second.Pairs = []assistantwire.MemoryDreamFewShotPair{{Before: "Hope this helps!", After: "Done"}}
	second.SentIds = []int64{20}
	second.MaxRowID = 20

	// Rejecting via validateAfter must keep the original pending proposal untouched.
	if _, changed, err := ps.UpsertPending(ctx, second, func(string) bool { return false }); err != nil || changed {
		t.Fatalf("blocked merge should not change: changed=%v err=%v", changed, err)
	}
	// Allowing via validateAfter merges pairs AND recomputes Summary from 1 -> 2 examples.
	merged, changed, err := ps.UpsertPending(ctx, second, func(string) bool { return true })
	if err != nil || !changed {
		t.Fatalf("allowed merge = (%+v, %v, %v)", merged, changed, err)
	}
	wantSummary := FormatEntityStyleSummary("Merge Chat", assistantwire.MemoryDreamProposalLangEn, 2)
	if merged.Summary != wantSummary {
		t.Fatalf("merged summary = %q, want %q", merged.Summary, wantSummary)
	}
}

func TestGlobalBoundaryStorePriorUndosReplay(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	bs := GlobalBoundariesAt(st)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	pattern := assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment
	g1 := outboundvoice.GlobalBoundaryGuidance(pattern)

	if st1, err := bs.Apply(ctx, pattern, "op-1", "", g1, now); err != nil || st1 != Applied {
		t.Fatalf("Apply op-1 = (%q, %v)", st1, err)
	}
	if st1, err := bs.Undo(ctx, pattern, "op-1", "", g1); err != nil || st1 != Undone {
		t.Fatalf("Undo op-1 = (%q, %v)", st1, err)
	}
	// A newer superseding Apply records op-1 in PriorUndos.
	if st2, err := bs.Apply(ctx, pattern, "op-2", "", g1, now.Add(time.Minute)); err != nil || st2 != Applied {
		t.Fatalf("Apply op-2 = (%q, %v)", st2, err)
	}
	// Replaying Undo(op-1) or Receipt(op-1) must return Undone, never Conflict.
	if r, err := bs.Receipt(ctx, pattern, "op-1"); err != nil || r != Undone {
		t.Fatalf("Receipt(op-1) after op-2 = (%q, %v), want undone", r, err)
	}
	if u, err := bs.Undo(ctx, pattern, "op-1", "", g1); err != nil || u != Undone {
		t.Fatalf("Replay Undo(op-1) after op-2 = (%q, %v), want undone", u, err)
	}
	// Mismatched before/after on prior undo replay must still return Conflict.
	if u, err := bs.Undo(ctx, pattern, "op-1", "wrong", g1); err != nil || u != Conflict {
		t.Fatalf("Mismatched Undo(op-1) = (%q, %v), want conflict", u, err)
	}
}

func TestGlobalBoundaryStoreUndoRestoresPriorGuidance(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	bs := GlobalBoundariesAt(st)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	pattern := assistantwire.MemoryDreamBoundaryPatternUnpromptedCommitment
	g1 := "Do not promise delivery dates without owner approval."
	g2 := "Never promise delivery dates or scope commitments without owner approval."
	g3 := "Confirm delivery dates with the owner before committing."

	if state, err := bs.Apply(ctx, pattern, "op-1", "", g1, now); err != nil || state != Applied {
		t.Fatalf("Apply op-1 = (%q, %v), want applied", state, err)
	}
	if state, err := bs.Apply(ctx, pattern, "op-2", g1, g2, now.Add(time.Minute)); err != nil || state != Applied {
		t.Fatalf("Apply op-2 = (%q, %v), want applied", state, err)
	}
	if state, err := bs.Undo(ctx, pattern, "op-2", g1, g2); err != nil || state != Undone {
		t.Fatalf("Undo op-2 = (%q, %v), want undone", state, err)
	}

	// Undoing op-2 must keep g1 active in CurrentGuidance and ActiveGuidance.
	if cur, err := bs.CurrentGuidance(ctx, pattern); err != nil || cur != g1 {
		t.Fatalf("CurrentGuidance after undo = (%q, %v), want %q", cur, err, g1)
	}
	if active, err := bs.ActiveGuidance(ctx); err != nil || len(active) != 1 || active[0] != g1 {
		t.Fatalf("ActiveGuidance after undo = (%v, %v), want [%q]", active, err, g1)
	}
	if rec, err := bs.Receipt(ctx, pattern, "op-2"); err != nil || rec != Undone {
		t.Fatalf("Receipt(op-2) after undo = (%q, %v), want undone", rec, err)
	}

	// Replaying the undone op-2 with matching before/after stays Undone, while mismatched payloads Conflict.
	if state, err := bs.Undo(ctx, pattern, "op-2", g1, g2); err != nil || state != Undone {
		t.Fatalf("Replay Undo(op-2) = (%q, %v), want undone", state, err)
	}
	if state, err := bs.Undo(ctx, pattern, "op-2", "wrong", g2); err != nil || state != Conflict {
		t.Fatalf("Mismatched Undo(op-2) = (%q, %v), want conflict", state, err)
	}
	if state, err := bs.Apply(ctx, pattern, "op-2", g1, g2, now.Add(2*time.Minute)); err != nil || state != Undone {
		t.Fatalf("Replay Apply(op-2) = (%q, %v), want undone", state, err)
	}
	if state, err := bs.Apply(ctx, pattern, "op-2", "wrong", g2, now.Add(2*time.Minute)); err != nil || state != Conflict {
		t.Fatalf("Mismatched Apply(op-2) = (%q, %v), want conflict", state, err)
	}

	// Subsequent CAS Apply must match the restored g1 and reject an empty before value.
	if state, err := bs.Apply(ctx, pattern, "op-3", "", g3, now.Add(3*time.Minute)); err != nil || state != Conflict {
		t.Fatalf("Apply op-3 with empty before = (%q, %v), want conflict", state, err)
	}
	if state, err := bs.Apply(ctx, pattern, "op-3", g1, g3, now.Add(3*time.Minute)); err != nil || state != Applied {
		t.Fatalf("Apply op-3 from restored g1 = (%q, %v), want applied", state, err)
	}
	if cur, err := bs.CurrentGuidance(ctx, pattern); err != nil || cur != g3 {
		t.Fatalf("CurrentGuidance after op-3 = (%q, %v), want %q", cur, err, g3)
	}
	if rec, err := bs.Receipt(ctx, pattern, "op-2"); err != nil || rec != Undone {
		t.Fatalf("Receipt(op-2) after op-3 = (%q, %v), want undone", rec, err)
	}
	if state, err := bs.Undo(ctx, pattern, "op-2", g1, g2); err != nil || state != Undone {
		t.Fatalf("PriorUndos Undo(op-2) after op-3 = (%q, %v), want undone", state, err)
	}
}

func TestDismissPendingForEntityAndIndependentPruneCaps(t *testing.T) {
	ctx := t.Context()
	st := newMemRevisionStore()
	ps := ProposalsAt(st)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	// Insert 35 pending proposals (decided=0, total 35 <= 70) -> cap must still enforce proposalsPendingCap (30).
	for i := range proposalsPendingCap + 5 {
		rec := assistantwire.MemoryDreamProposalRecord{
			MemoryDreamProposal: assistantwire.MemoryDreamProposal{
				ID:          assistantwire.MemoryDreamProposalID(fmt.Sprintf("p-%02d", i)),
				Scope:       assistantwire.MemoryDreamProposalScopeEntityStyle,
				Status:      assistantwire.MemoryDreamProposalStatusPending,
				EntityKey:   fmt.Sprintf("chats:c-%02d", i),
				EntityLabel: fmt.Sprintf("Chat %02d", i),
				EntityKind:  assistantwire.MemoryDreamProposalEntityKindChats,
				Lang:        assistantwire.MemoryDreamProposalLangEn,
				After:       "1) Dear team → Hi team",
				Pairs:       []assistantwire.MemoryDreamFewShotPair{{Before: "Dear team", After: "Hi team"}},
				SentIds:     []int64{int64(i + 1)},
				CreatedAt:   now.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			},
			MaxRowID: int64(i + 1),
		}
		if _, _, err := ps.UpsertPending(ctx, rec); err != nil {
			t.Fatalf("upsert %d: %v", i, err)
		}
	}
	pending, err := ps.ListPending(ctx)
	if err != nil || len(pending) != proposalsPendingCap {
		t.Fatalf("pending len = %d (err=%v), want %d", len(pending), err, proposalsPendingCap)
	}

	// DismissPendingForEntity removes matching unclaimed entity proposal only.
	targetKey := pending[0].EntityKey
	if err := ps.DismissPendingForEntity(ctx, targetKey); err != nil {
		t.Fatalf("DismissPendingForEntity: %v", err)
	}
	pendingAfter, _ := ps.ListPending(ctx)
	if len(pendingAfter) != proposalsPendingCap-1 {
		t.Fatalf("pending after dismiss = %d, want %d", len(pendingAfter), proposalsPendingCap-1)
	}

	// Verify decided cap enforced independently even when pending == 0.
	var book assistantwire.MemoryDreamProposalBook
	for i := range proposalsDecidedCap + 5 {
		book.Proposals = append(book.Proposals, assistantwire.MemoryDreamProposalRecord{
			MemoryDreamProposal: assistantwire.MemoryDreamProposal{
				ID:     assistantwire.MemoryDreamProposalID(fmt.Sprintf("d-%02d", i)),
				Status: assistantwire.MemoryDreamProposalStatusRejected,
			},
		})
	}
	pruneProposalBook(&book)
	if len(book.Proposals) != proposalsDecidedCap {
		t.Fatalf("decided cap len = %d, want %d", len(book.Proposals), proposalsDecidedCap)
	}
}
