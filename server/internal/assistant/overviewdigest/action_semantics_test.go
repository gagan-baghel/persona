package overviewdigest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestAcceptanceHydrationStaysDistinctFromOwnerDecision(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	askedAt := now.Add(-26 * time.Hour)
	acceptance := assistantwire.OverviewDigestItem{
		ID: "todo_synthetic_verification", Kind: overviewdigest.KindForID("todo_synthetic_verification", true),
		Title: "Synthetic accepted work", Open: true, CreatedAt: now.Add(-48 * time.Hour),
	}
	overviewdigest.ApplyAskHydration(&acceptance, string(acceptance.ID), assistantwire.TodoDecisionAsk{Verdict: "accepted", AskedAt: askedAt})
	decision := assistantwire.OverviewDigestItem{
		ID: "todo_synthetic_decision", Kind: overviewdigest.KindForID("todo_synthetic_decision", true),
		Title: "Synthetic owner decision", Open: true, CreatedAt: acceptance.CreatedAt,
	}
	overviewdigest.ApplyAskHydration(&decision, string(decision.ID), assistantwire.TodoDecisionAsk{Verdict: "needs_user", Outcome: "decide", AskedAt: askedAt})

	if acceptance.Kind != assistantwire.OverviewDigestKindAcceptance || acceptance.WaitingKind != assistantwire.OverviewDigestWaitAcceptance || acceptance.AskWaiting {
		t.Fatalf("acceptance hydration = %+v", acceptance)
	}
	if decision.Kind != assistantwire.OverviewDigestKindAsk || decision.WaitingKind != assistantwire.OverviewDigestWaitDecision || !decision.AskWaiting {
		t.Fatalf("decision hydration = %+v", decision)
	}

	digest := overviewdigest.Build(assistantwire.OverviewDigestInput{Now: now, TopNLimit: 10, Items: []assistantwire.OverviewDigestItem{acceptance, decision}})
	gotAcceptance, gotDecision := findItem(t, digest, string(acceptance.ID)), findItem(t, digest, string(decision.ID))
	if gotAcceptance.Kind != assistantwire.OverviewDigestKindAcceptance || gotAcceptance.WaitKind != assistantwire.OverviewDigestWaitAcceptance ||
		!slices.Equal(codes(gotAcceptance), []string{overviewdigest.CodeAcceptanceWaitingAge}) {
		t.Fatalf("acceptance priority = %+v", gotAcceptance)
	}
	if gotDecision.WaitKind != assistantwire.OverviewDigestWaitDecision || !slices.Equal(codes(gotDecision), []string{overviewdigest.CodeOwnerDecisionWaitingAge}) {
		t.Fatalf("decision priority = %+v", gotDecision)
	}
	if !gotAcceptance.ObservedAt.Equal(askedAt) || !gotDecision.ObservedAt.Equal(askedAt) {
		t.Fatalf("observation clocks = acceptance %s decision %s, want %s", gotAcceptance.ObservedAt, gotDecision.ObservedAt, askedAt)
	}
	// The new signal changes semantics only: both 26-hour waits retain the pre-existing 100 + 26 deterministic score.
	if gotAcceptance.Score != 126 || gotDecision.Score != gotAcceptance.Score || gotAcceptance.WaitingSeconds != gotDecision.WaitingSeconds {
		t.Fatalf("deterministic scoring changed: acceptance=%+v decision=%+v", gotAcceptance, gotDecision)
	}
	if gotAcceptance.DeepLink == nil || gotAcceptance.DeepLink.TodoID != acceptance.ID || gotDecision.DeepLink == nil || gotDecision.DeepLink.TodoID != decision.ID {
		t.Fatalf("deep links = acceptance %+v decision %+v", gotAcceptance.DeepLink, gotDecision.DeepLink)
	}
	if digest.Totals == nil || digest.Totals.WaitingOnOwner != 1 || digest.Totals.AcceptancePending != 1 {
		t.Fatalf("typed totals = %+v", digest.Totals)
	}
}

func TestAskPrefixAndLegacyWaitingRemainDecisions(t *testing.T) {
	for _, id := range []string{"todo_ask_synthetic", "todo_od_synthetic"} {
		item := assistantwire.OverviewDigestItem{ID: assistantwire.OverviewDigestID(id)}
		overviewdigest.ApplyAskHydration(&item, id, assistantwire.TodoDecisionAsk{AskedAt: fixedNow})
		if item.WaitingKind != assistantwire.OverviewDigestWaitDecision || item.Kind == assistantwire.OverviewDigestKindAcceptance {
			t.Fatalf("reserved question id %s became acceptance: %+v", id, item)
		}
	}
	legacy := overviewdigest.Build(assistantwire.OverviewDigestInput{Now: fixedNow, Items: []assistantwire.OverviewDigestItem{{
		ID: "todo_legacy_decision", Kind: assistantwire.OverviewDigestKindAsk, Open: true, AskWaiting: true,
		CreatedAt: fixedNow.Add(-time.Hour), WaitingSince: fixedNow.Add(-time.Hour),
	}}})
	if legacy.Totals.WaitingOnOwner != 1 || legacy.Totals.AcceptancePending != 0 || len(legacy.TopN) != 1 ||
		legacy.TopN[0].WaitKind != assistantwire.OverviewDigestWaitDecision {
		t.Fatalf("legacy decision fallback changed: %+v", legacy)
	}
}

func TestAcceptanceThroughServiceAssembly(t *testing.T) {
	ctx := context.Background()
	store := &platformtest.MemStore{}
	hub := assistant.NewBusHub(assistant.BusOptions{Hub: "http://127.0.0.1:1", Token: "jb_test", Logf: func(string, ...any) {}})
	service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Logf: func(string, ...any) {}})
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	create := func(title string) string {
		t.Helper()
		res := httptest.NewRecorder()
		service.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api/v1/todos", strings.NewReader(`{"title":`+strconvQuote(title)+`}`)))
		if res.Code != http.StatusOK {
			t.Fatalf("create %q = %d: %s", title, res.Code, res.Body)
		}
		var out struct {
			Todo struct {
				ID string `json:"id"`
			} `json:"todo"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Todo.ID
	}
	acceptanceID := create("Synthetic accepted work")
	if err := store.PutSetting(ctx, "assistant.acceptance", map[string]any{
		acceptanceID: map[string]any{"asked_at": now.Add(-26 * time.Hour), "no_card": true},
	}); err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	service.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/overview-digest?limit=10", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("digest = %d: %s", res.Code, res.Body)
	}
	var digest assistantwire.OverviewDigest
	if err := json.Unmarshal(res.Body.Bytes(), &digest); err != nil {
		t.Fatal(err)
	}
	acceptance := findItem(t, digest, acceptanceID)
	if acceptance.Kind != assistantwire.OverviewDigestKindAcceptance || acceptance.WaitKind != assistantwire.OverviewDigestWaitAcceptance ||
		!slices.Equal(codes(acceptance), []string{overviewdigest.CodeAcceptanceWaitingAge}) {
		t.Fatalf("assembled acceptance = %+v", acceptance)
	}
	if len(digest.TopN) != 1 || digest.Totals == nil || digest.Totals.AcceptancePending != 1 || digest.Totals.WaitingOnOwner != 0 {
		t.Fatalf("assembled totals = %+v", digest.Totals)
	}
	if acceptance.DeepLink == nil || acceptance.DeepLink.TodoID != assistantwire.OverviewDigestID(acceptanceID) {
		t.Fatalf("assembled acceptance deep link = %+v", acceptance.DeepLink)
	}
}

func strconvQuote(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
