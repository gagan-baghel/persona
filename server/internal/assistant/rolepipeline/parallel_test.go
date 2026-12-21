package rolepipeline

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func parallelRoles() []assistantwire.CollaborationRole {
	return []assistantwire.CollaborationRole{
		FromTier("codeinsight", assistantwire.ModelTier{Launcher: "claude", DisplayName: "Code Insight"}),
		FromTier("dev", assistantwire.ModelTier{Launcher: "isoline-claude", DisplayName: "Developer"}),
		FromTier("review", assistantwire.ModelTier{Launcher: "claude", DisplayName: "Reviewer"}),
		FromTier("qa", assistantwire.ModelTier{Launcher: "codex", DisplayName: "QA"}),
		FromTier("sec", assistantwire.ModelTier{Launcher: "claude", DisplayName: "Security"}),
	}
}

func parallelPipeline(t *testing.T, maxRework int, roles ...string) *assistantwire.RolePipeline {
	t.Helper()
	slugs := make([]assistantwire.CollaborationRoleSlug, len(roles))
	for i, r := range roles {
		slugs[i] = assistantwire.CollaborationRoleSlug(r)
	}
	now := time.Now()
	p, err := Normalize("t1", "Parallel verify", assistantwire.RolePipelineStartRequest{
		MaxReworkRounds: &maxRework,
		Stages: []assistantwire.RolePipelineStage{
			{Role: "@dev", Kind: assistantwire.RoleStageImplement, Prompt: "fix it"},
			{Role: "@review", Kind: assistantwire.RoleStageReview, ParallelRoles: slugs, Prompt: "verify it"},
		},
	}, maxRework, now, parallelRoles())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptDone, Head: strings.Repeat("a", 40)}, now); err != nil {
		t.Fatal(err)
	}
	return p
}

func seatReceipt(stage int, role, head, verdict string, findings ...string) assistantwire.RolePipelineReceipt {
	return assistantwire.RolePipelineReceipt{StageIndex: stage, Kind: assistantwire.RoleReceiptDone, SeatRole: assistantwire.CollaborationRoleSlug(role),
		Head: head, Verdict: verdict, Summary: verdict + " summary", Findings: findings}
}

func TestNormalizeParallelRolesValidationAndDowngrade(t *testing.T) {
	now := time.Now()
	base := []assistantwire.RolePipelineStage{{Role: "@dev", Kind: assistantwire.RoleStageImplement, Prompt: "fix"}}
	with := func(st assistantwire.RolePipelineStage) assistantwire.RolePipelineStartRequest {
		return assistantwire.RolePipelineStartRequest{Stages: append(append([]assistantwire.RolePipelineStage{}, base...), st)}
	}
	p, err := Normalize("t1", "ok", with(assistantwire.RolePipelineStage{Role: "@review", Kind: assistantwire.RoleStageReview,
		ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review", "@dev"}, Prompt: "verify"}), 2, now, parallelRoles())
	if err != nil {
		t.Fatal(err)
	}
	st := p.Stages[1]
	if !st.ReadOnly || st.Worktree || !st.Contract.Commit || !st.Contract.Verdict || len(st.VerifySeats) != 2 {
		t.Fatalf("parallel stage = %+v", st)
	}
	for _, seat := range st.VerifySeats {
		if seat.State != assistantwire.RolePipelineSeatStatePending {
			t.Fatalf("seat = %+v", seat)
		}
	}
	if st.VerifySeats[1].Role != "@dev" {
		t.Fatalf("writable role was not kept as a downgraded read-only seat: %+v", st.VerifySeats)
	}
	cases := []struct {
		name string
		req  assistantwire.RolePipelineStartRequest
	}{
		{"too few", with(assistantwire.RolePipelineStage{Role: "@review", Kind: assistantwire.RoleStageReview, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review"}, Prompt: "v"})},
		{"too many", with(assistantwire.RolePipelineStage{Role: "@review", Kind: assistantwire.RoleStageReview, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review", "@qa", "@sec", "@dev", "@codeinsight"}, Prompt: "v"})},
		{"duplicate", with(assistantwire.RolePipelineStage{Role: "@review", Kind: assistantwire.RoleStageReview, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review", "@review"}, Prompt: "v"})},
		{"wrong kind", with(assistantwire.RolePipelineStage{Role: "@dev", Kind: assistantwire.RoleStageImplement, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@dev", "@review"}, Prompt: "v"})},
		{"worktree", with(assistantwire.RolePipelineStage{Role: "@review", Kind: assistantwire.RoleStageReview, Worktree: true, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review", "@qa"}, Prompt: "v"})},
		{"unknown role", with(assistantwire.RolePipelineStage{Role: "@review", Kind: assistantwire.RoleStageReview, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review", "@ghost"}, Prompt: "v"})},
		{"first stage", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{{Role: "@review", Kind: assistantwire.RoleStageReview, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review", "@qa"}, Prompt: "v"}}}},
		{"no producer before", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{
			{Role: "@codeinsight", Kind: assistantwire.RoleStageInvestigate, Prompt: "look"},
			{Role: "@review", Kind: assistantwire.RoleStageReview, ParallelRoles: []assistantwire.CollaborationRoleSlug{"@review", "@qa"}, Prompt: "v"},
		}}},
	}
	for _, tc := range cases {
		if _, err := Normalize("t1", "bad", tc.req, 2, now, parallelRoles()); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", tc.name, err)
		}
	}
}

func TestParallelAllPassConverges(t *testing.T) {
	p := parallelPipeline(t, 2, "@review", "@qa", "@sec")
	head := strings.Repeat("a", 40)
	for i, role := range []string{"@review", "@qa"} {
		dec, err := Decide(p, seatReceipt(1, role, head, assistantwire.RoleVerdictPass), time.Now())
		if err != nil || !dec.Accepted || !dec.Waiting || dec.WaitReview || p.State != assistantwire.RolePipelineRunning {
			t.Fatalf("seat %d: dec=%+v err=%v state=%s", i, dec, err, p.State)
		}
	}
	dec, err := Decide(p, seatReceipt(1, "@sec", head, assistantwire.RoleVerdictPass), time.Now())
	if err != nil || !dec.Accepted || dec.Waiting || !dec.WaitReview || p.State != assistantwire.RolePipelinePendingReview {
		t.Fatalf("last pass: dec=%+v err=%v state=%s", dec, err, p.State)
	}
	for _, seat := range p.Stages[1].VerifySeats {
		if seat.State != assistantwire.RolePipelineSeatStatePassed || seat.Head != head {
			t.Fatalf("passed seat = %+v", seat)
		}
	}
}

func TestParallelWrongCommitIsRefusedAndSeatStaysOutstanding(t *testing.T) {
	p := parallelPipeline(t, 2, "@review", "@qa")
	head := strings.Repeat("a", 40)
	wrong := strings.Repeat("b", 40)
	dec, err := Decide(p, seatReceipt(1, "@review", wrong, assistantwire.RoleVerdictPass), time.Now())
	if !errors.Is(err, ErrInvalid) || dec.Accepted {
		t.Fatalf("wrong commit: dec=%+v err=%v", dec, err)
	}
	if p.Stages[1].VerifySeats[0].State != assistantwire.RolePipelineSeatStatePending || len(p.Attempts) != 2 || p.Attempts[1].Accepted {
		t.Fatalf("refusal changed seat or attempt: %+v %+v", p.Stages[1].VerifySeats, p.Attempts)
	}
	if _, err := Decide(p, seatReceipt(1, "@review", "abc123", assistantwire.RoleVerdictPass), time.Now()); err == nil {
		t.Fatal("short SHA was accepted")
	}
	if _, err := Decide(p, seatReceipt(1, "@review", head, "maybe"), time.Now()); err == nil {
		t.Fatal("invalid verdict was accepted")
	}
}

func TestParallelMergedReworkIsOneRoundWithDedupedRolePrefixes(t *testing.T) {
	p := parallelPipeline(t, 2, "@review", "@qa")
	head := strings.Repeat("a", 40)
	if dec, err := Decide(p, seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass), time.Now()); err != nil || !dec.Waiting {
		t.Fatalf("pass seat: %+v %v", dec, err)
	}
	dec, err := Decide(p, seatReceipt(1, "@qa", head, assistantwire.RoleVerdictChanges, "timer leak", "missing test"), time.Now())
	if err != nil || !dec.Accepted || !dec.Rework || dec.ReworkRound != 1 || dec.NextStage != 0 || p.State != assistantwire.RolePipelineStateRework {
		t.Fatalf("changes seat: dec=%+v err=%v state=%s", dec, err, p.State)
	}
	if p.ReworkRounds != 1 || len(p.Reworks) != 1 {
		t.Fatalf("rework rounds = %d records=%+v; want one merged round", p.ReworkRounds, p.Reworks)
	}
	rw := p.Reworks[0]
	if rw.FromStage != 1 || rw.ToStage != 0 || rw.Head != head || len(rw.Findings) != 2 ||
		!strings.HasPrefix(rw.Findings[0], "[@qa] ") || !strings.Contains(rw.Findings[0], "timer leak") {
		t.Fatalf("merged rework = %+v", rw)
	}
	merged, _ := MergeVerifyRework([]assistantwire.RolePipelineVerifySeat{
		{Role: "@review", State: assistantwire.RolePipelineSeatStateChanges, Findings: []string{"same bug", "only review"}},
		{Role: "@qa", State: assistantwire.RolePipelineSeatStateChanges, Findings: []string{"same bug", "only qa"}},
	})
	if len(merged) != 3 || merged[0] != "[@review] [@qa] same bug" || merged[1] != "[@review] only review" || merged[2] != "[@qa] only qa" {
		t.Fatalf("deduped merge = %v", merged)
	}

	// A second round after the writer produces a new commit starts fresh seats locked to that commit and does not
	// create an extra rework round when all seats pass.
	second := strings.Repeat("c", 40)
	if dec, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptDone, Head: second}, time.Now()); err != nil || !dec.Accepted || p.Current != 1 {
		t.Fatalf("writer fix: %+v %v current=%d", dec, err, p.Current)
	}
	for _, seat := range p.Stages[1].VerifySeats {
		if seat.State != assistantwire.RolePipelineSeatStatePending || seat.Head != second || seat.SessionID != "" {
			t.Fatalf("re-entered seat = %+v", seat)
		}
	}
	for _, role := range []string{"@review", "@qa"} {
		if dec, err := Decide(p, seatReceipt(1, role, second, assistantwire.RoleVerdictPass), time.Now()); err != nil || !dec.Accepted {
			t.Fatalf("round 2 %s: %+v %v", role, dec, err)
		}
	}
	if p.State != assistantwire.RolePipelinePendingReview || p.ReworkRounds != 1 {
		t.Fatalf("final state=%s reworks=%d", p.State, p.ReworkRounds)
	}
}

func TestParallelBlockedReceiptKeepsLockedHead(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, reported string
		refuse         bool
	}{
		{"missing", "", false},
		{"matching", strings.ToUpper(head), false},
		{"short", head[:8], true},
		{"other commit", strings.Repeat("b", 40), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parallelPipeline(t, 2, "@review", "@qa")
			store := newTestCASStore(p)
			in := assistantwire.RolePipelineReceipt{StageIndex: 1, SeatRole: "@review", Kind: assistantwire.RoleReceiptBlocked, Head: tc.reported, Summary: "checkout unavailable"}
			_, decision, err := ApplyReceipt(store.load, store.save, in, 0, time.Now())
			got, _ := store.load()
			seat := got.Stages[1].VerifySeats[0]
			if seat.Head != head {
				t.Fatalf("blocked receipt changed the locked head to %q", seat.Head)
			}
			if tc.refuse {
				if !errors.Is(err, ErrInvalid) || got.Revision != 0 || seat.State != assistantwire.RolePipelineSeatStatePending {
					t.Fatalf("stale report changed the round: %v %+v", err, seat)
				}
				return
			}
			if err != nil || !decision.Waiting || seat.State != assistantwire.RolePipelineSeatStateFailed {
				t.Fatalf("valid block did not leave the other seat outstanding: %v %+v", err, decision)
			}
		})
	}
}

func TestParallelDegradesOnFailureAndTimeout(t *testing.T) {
	now := time.Now()
	p := parallelPipeline(t, 2, "@review", "@qa")
	head := strings.Repeat("a", 40)
	if dec, err := Decide(p, seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass), now); err != nil || !dec.Waiting {
		t.Fatalf("pass seat: %+v %v", dec, err)
	}
	if !SeatFailed(p, 1, "@qa", "session refused", now) {
		t.Fatal("seat failure was not recorded")
	}
	dec, resolved := SettleSeats(p, now)
	if !resolved || dec.Waiting || p.State != assistantwire.RolePipelineNeedsUser || dec.Reason == "" {
		t.Fatalf("failed seat without changes: dec=%+v resolved=%v state=%s", dec, resolved, p.State)
	}

	// A seat that changes while another timed out still yields one merged rework naming both non-passing seats.
	p = parallelPipeline(t, 3, "@review", "@qa")
	role := assistantwire.CollaborationRoleSlug("@review")
	machine := assistantwire.RolePipelineMachineID("mac")
	session := assistantwire.RolePipelineSessionID("s1")
	if !SeatStarted(p, 1, role, machine, session, now.Add(-SeatTimeout-time.Second)) {
		t.Fatal("seat did not start")
	}
	expired, changed := ExpireSeats(p, now, SeatTimeout)
	if !changed || !expired.Accepted || !expired.Waiting {
		t.Fatalf("partial timeout: dec=%+v changed=%v", expired, changed)
	}
	if p.Stages[1].VerifySeats[0].State != assistantwire.RolePipelineSeatStateFailed {
		t.Fatalf("timed out seat = %+v", p.Stages[1].VerifySeats[0])
	}
	dec, err := Decide(p, seatReceipt(1, "@qa", head, assistantwire.RoleVerdictChanges, "breaks the build"), now)
	if err != nil || !dec.Rework || p.ReworkRounds != 1 {
		t.Fatalf("change after timeout: %+v %v", dec, err)
	}
	if len(p.Reworks[0].Findings) != 2 || !strings.Contains(p.Reworks[0].Findings[0], "[@review]") || !strings.Contains(p.Reworks[0].Findings[1], "[@qa]") {
		t.Fatalf("merged timeout + change findings = %v", p.Reworks[0].Findings)
	}

	// A seat that times out along with a passing seat degrades to needs_user, never passing or waiting forever.
	p = parallelPipeline(t, 2, "@review", "@qa")
	SeatStarted(p, 1, "@review", machine, session, now.Add(-SeatTimeout))
	if dec, err := Decide(p, seatReceipt(1, "@qa", head, assistantwire.RoleVerdictPass), now.Add(-SeatTimeout/2)); err != nil || !dec.Waiting {
		t.Fatalf("qa pass: %+v %v", dec, err)
	}
	dec, changed = ExpireSeats(p, now, SeatTimeout)
	if !changed || dec.Waiting || p.State != assistantwire.RolePipelineNeedsUser {
		t.Fatalf("timeout+pass: dec=%+v changed=%v state=%s", dec, changed, p.State)
	}
}

func TestParallelSeatReceiptsConcurrentlyWithCASAreLossless(t *testing.T) {
	for _, roles := range [][]string{{"@review", "@qa"}, {"@review", "@qa", "@sec"}} {
		p := parallelPipeline(t, 2, roles...)
		head := strings.Repeat("a", 40)
		store := newTestCASStore(p)
		var wg sync.WaitGroup
		errs := make([]error, len(roles))
		for i, role := range roles {
			wg.Go(func() {
				_, _, err := ApplyReceipt(store.load, store.save, seatReceipt(1, role, head, assistantwire.RoleVerdictPass), 0, time.Now())
				errs[i] = err
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("%v seat %s: %v", roles, roles[i], err)
			}
		}
		got, err := store.load()
		if err != nil {
			t.Fatal(err)
		}
		if got.State != assistantwire.RolePipelinePendingReview || len(got.Stages[1].VerifySeats) != len(roles) {
			t.Fatalf("%d seats final = state %s seats=%+v", len(roles), got.State, got.Stages[1].VerifySeats)
		}
		passed := 0
		for _, seat := range got.Stages[1].VerifySeats {
			if seat.State == assistantwire.RolePipelineSeatStatePassed && seat.Head == head {
				passed++
			}
		}
		accepted := 0
		for _, a := range got.Attempts {
			if a.StageIndex == 1 && a.Accepted && a.Kind == assistantwire.RoleReceiptDone {
				accepted++
			}
		}
		if passed != len(roles) || accepted != len(roles) {
			t.Fatalf("%d seats: passed=%d accepted=%d attempts=%+v", len(roles), passed, accepted, got.Attempts)
		}
	}

	// Concurrent pass and changes produce exactly one rework round, with every seat's receipt recorded.
	p := parallelPipeline(t, 2, "@review", "@qa")
	head := strings.Repeat("a", 40)
	store := newTestCASStore(p)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() {
		_, _, errs[0] = ApplyReceipt(store.load, store.save, seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass), 0, time.Now())
	})
	wg.Go(func() {
		_, _, errs[1] = ApplyReceipt(store.load, store.save, seatReceipt(1, "@qa", head, assistantwire.RoleVerdictChanges, "race condition"), 0, time.Now())
	})
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("concurrent pass/changes: %v", errs)
	}
	got, _ := store.load()
	if got.State != assistantwire.RolePipelineStateRework || got.ReworkRounds != 1 || len(got.Reworks) != 1 ||
		!strings.Contains(got.Reworks[0].Findings[0], "race condition") {
		t.Fatalf("concurrent pass/changes pipeline = %+v", got)
	}
}

func TestParallelPersistedStateSurvivesRestart(t *testing.T) {
	p := parallelPipeline(t, 2, "@review", "@qa")
	head := strings.Repeat("a", 40)
	now := time.Now()
	SeatStarted(p, 1, "@review", "mac", "s1", now)
	SeatStarted(p, 1, "@qa", "mac", "s2", now)
	if dec, err := Decide(p, seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass), now); err != nil || !dec.Waiting {
		t.Fatalf("before restart: %+v %v", dec, err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var restored assistantwire.RolePipeline
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored.Stages[1].VerifySeats) != 2 || restored.Stages[1].VerifySeats[0].State != assistantwire.RolePipelineSeatStatePassed ||
		restored.Stages[1].VerifySeats[1].State != assistantwire.RolePipelineSeatStateRunning || restored.Stages[1].VerifySeats[1].SessionID != "s2" {
		t.Fatalf("restored seats = %+v", restored.Stages[1].VerifySeats)
	}
	seat, ok := SeatForSession(&restored.Stages[1], "mac", "s2")
	if !ok || seat != "@qa" {
		t.Fatalf("seat for restored session = %s %v", seat, ok)
	}
	dec, err := Decide(&restored, seatReceipt(1, "@qa", head, assistantwire.RoleVerdictChanges, "still leaking"), now)
	if err != nil || !dec.Rework || restored.State != assistantwire.RolePipelineStateRework || restored.ReworkRounds != 1 {
		t.Fatalf("after restart: %+v %v state=%s", dec, err, restored.State)
	}
}

func TestSummaryProjectsCompactVerifySeats(t *testing.T) {
	p := parallelPipeline(t, 2, "@review", "@qa")
	now := time.Now()
	head := strings.Repeat("a", 40)
	SeatStarted(p, 1, "@review", "mac", "s1", now)
	if _, err := Decide(p, seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass), now); err != nil {
		t.Fatal(err)
	}
	s := SummaryOf(p)
	if len(s.Stages) != 2 || len(s.Stages[1].VerifySeats) != 2 {
		t.Fatalf("summary = %+v", s)
	}
	if s.Stages[1].Done {
		t.Fatalf("a partially reported parallel stage must not project done: %+v", s.Stages[1])
	}
	if s.Stages[1].VerifySeats[0].State != assistantwire.RolePipelineSeatStatePassed || s.Stages[1].VerifySeats[1].State != assistantwire.RolePipelineSeatStatePending {
		t.Fatalf("compact seats = %+v", s.Stages[1].VerifySeats)
	}
	if _, err := Decide(p, seatReceipt(1, "@qa", head, assistantwire.RoleVerdictPass), now); err != nil {
		t.Fatal(err)
	}
	s = SummaryOf(p)
	if s.State != assistantwire.RolePipelinePendingReview || !s.Stages[1].Done || s.Stages[1].VerifySeats[0].State != assistantwire.RolePipelineSeatStatePassed {
		t.Fatalf("passed summary = %+v", s)
	}
	if !FinalPassed(p) {
		t.Fatal("final parallel pass not recognized")
	}
}

// testCASStore is an in-memory compare-and-set store with the same JSON document semantics as the durable row.
type testCASStore struct {
	mu  sync.Mutex
	doc assistantwire.RolePipeline
	rev int64
}

func newTestCASStore(p *assistantwire.RolePipeline) *testCASStore {
	doc := *Clone(p)
	doc.Revision = 0
	return &testCASStore{doc: doc}
}

func (s *testCASStore) load() (*assistantwire.RolePipeline, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Clone(&s.doc), nil
}

func (s *testCASStore) save(p *assistantwire.RolePipeline, expected int64, now time.Time) (*assistantwire.RolePipeline, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rev != expected {
		return nil, ErrConflict
	}
	p.Revision = s.rev + 1
	p.UpdatedAt = now
	s.rev++
	raw, _ := json.Marshal(p)
	var out assistantwire.RolePipeline
	if json.Unmarshal(raw, &out) != nil {
		return nil, errors.New("marshal")
	}
	s.doc = out
	return Clone(&s.doc), nil
}

func TestParallelConcurrentReceiptsWithoutSeatRoleClaimDistinctSeats(t *testing.T) {
	p := parallelPipeline(t, 2, "@review", "@qa", "@sec")
	head := strings.Repeat("a", 40)
	store := newTestCASStore(p)
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range 3 {
		wg.Go(func() {
			in := assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptDone, Head: head,
				Verdict: assistantwire.RoleVerdictPass, Summary: "ok"}
			_, _, errs[i] = ApplyReceipt(store.load, store.save, in, 0, time.Now())
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("receipt without seat_role: %v", err)
		}
	}
	got, _ := store.load()
	if got.State != assistantwire.RolePipelinePendingReview {
		t.Fatalf("state = %s seats = %+v", got.State, got.Stages[1].VerifySeats)
	}
	for _, seat := range got.Stages[1].VerifySeats {
		if seat.State != assistantwire.RolePipelineSeatStatePassed || seat.Head != head {
			t.Fatalf("seat = %+v", seat)
		}
	}
}

func TestParallelReceiptPreservesArtifactAndSummaryContract(t *testing.T) {
	now := time.Now()
	p := parallelPipeline(t, 2, "@review", "@qa")
	p.Stages[1].Contract.Artifact, p.Stages[1].Contract.Summary = true, true
	head := strings.Repeat("a", 40)
	in := seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass)
	if _, err := Decide(p, in, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing artifact_ref: err=%v", err)
	}
	// A summary-only contract requires a summary or artifact_ref, matching a single-role stage.
	sp := parallelPipeline(t, 2, "@review", "@qa")
	sp.Stages[1].Contract.Summary = true
	empty := seatReceipt(1, "@review", head, assistantwire.RoleVerdictPass)
	empty.Summary = ""
	if _, err := Decide(sp, empty, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing summary: err=%v", err)
	}
	in.ArtifactRef = "reports/review.md"
	in.Summary = "checked the timer and the retry path"
	dec, err := Decide(p, in, now)
	if err != nil || !dec.Accepted || !dec.Waiting {
		t.Fatalf("valid artifact+summary receipt: dec=%+v err=%v", dec, err)
	}
	seat := p.Stages[1].VerifySeats[0]
	if seat.State != assistantwire.RolePipelineSeatStatePassed || seat.Summary != in.Summary {
		t.Fatalf("seat after artifact receipt = %+v", seat)
	}
	last := p.Attempts[len(p.Attempts)-1]
	if !last.Accepted || last.ArtifactRef != "reports/review.md" || last.Summary != in.Summary {
		t.Fatalf("accepted attempt lost artifact/summary: %+v", last)
	}
	if s := SummaryOf(p); s.LastArtifact != "reports/review.md" {
		t.Fatalf("summary last_artifact = %q, want reports/review.md", s.LastArtifact)
	}
	second := seatReceipt(1, "@qa", head, assistantwire.RoleVerdictPass)
	second.ArtifactRef, second.Summary = "reports/qa.md", "qa ok"
	if dec, err := Decide(p, second, now); err != nil || !dec.WaitReview {
		t.Fatalf("second valid receipt: dec=%+v err=%v", dec, err)
	}
	if s := SummaryOf(p); s.LastArtifact != "reports/qa.md" {
		t.Fatalf("final last_artifact = %q, want reports/qa.md", s.LastArtifact)
	}
}

func TestSeatWritesRefuseTerminalPipeline(t *testing.T) {
	now := time.Now()
	for _, state := range []assistantwire.RolePipelineState{assistantwire.RolePipelineCancelled, assistantwire.RolePipelineNeedsUser, assistantwire.RolePipelinePendingReview} {
		p := parallelPipeline(t, 2, "@review", "@qa")
		p.State = state
		before, _ := json.Marshal(p)
		dec, changed := ApplySeatStarts(p, 1, []SeatStartResult{
			{Role: "@review", MachineID: "mac", SessionID: "s1"},
			{Role: "@qa", Err: "no session"},
		}, now)
		if changed || dec.State != "" {
			t.Fatalf("%s: batch changed=%v dec=%+v", state, changed, dec)
		}
		if p.State != state {
			t.Fatalf("%s: state overwritten to %s", state, p.State)
		}
		after, _ := json.Marshal(p)
		if string(before) != string(after) {
			t.Fatalf("%s: terminal document was mutated: %s", state, after)
		}
		if _, changed := ApplySeatStart(p, 1, SeatStartResult{Role: "@qa", Err: "boom"}, now); changed {
			t.Fatalf("%s: single terminal seat write changed the document", state)
		}
		if SeatStarted(p, 1, "@review", "mac", "s2", now) || SeatFailed(p, 1, "@review", "boom", now) {
			t.Fatalf("%s: terminal seat mutated", state)
		}
	}
}

func TestPendingSeatTimeoutWithoutStartedAtUsesLastUpdate(t *testing.T) {
	now := time.Now()
	p := parallelPipeline(t, 2, "@review", "@qa")
	if _, ok := NextSeatDeadline(p, 1, SeatTimeout); !ok {
		t.Fatal("pending seats without StartedAt have no timeout deadline")
	}
	p.UpdatedAt = now.Add(-SeatTimeout - time.Second)
	deadline, ok := NextSeatDeadline(p, 1, SeatTimeout)
	if !ok || deadline.After(now) {
		t.Fatalf("pending deadline = %v ok=%v, want expired", deadline, ok)
	}
	dec, changed := ExpireSeats(p, now, SeatTimeout)
	if !changed || p.State != assistantwire.RolePipelineNeedsUser || dec.State != assistantwire.RolePipelineNeedsUser {
		t.Fatalf("expired pending seats: changed=%v state=%s dec=%+v", changed, p.State, dec)
	}
	for _, seat := range p.Stages[1].VerifySeats {
		if seat.State != assistantwire.RolePipelineSeatStateFailed || seat.Summary != "verification seat timed out" {
			t.Fatalf("expired seat = %+v", seat)
		}
	}
	p.State = assistantwire.RolePipelineCancelled
	if _, ok := NextSeatDeadline(p, 1, SeatTimeout); ok {
		t.Fatal("cancelled pipeline still exposes a seat deadline")
	}
}

func TestNormalizeAnyStageTopologyAndReadonlyCeiling(t *testing.T) {
	roles := append(parallelRoles(), assistantwire.CollaborationRole{
		Role: "@architect", Name: "architect", Purpose: "custom", Kind: assistantwire.RoleStageDesign,
		Capability: string(assistantwire.RoleStageDesign), DefaultKind: assistantwire.RoleStageDesign,
		Runtime: "claude", ReadOnly: true, DefaultContract: ContractForKind(assistantwire.RoleStageDesign),
	})
	now := time.Now()
	research, err := Normalize("research", "Research", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{
		{Role: "@codeinsight", Kind: assistantwire.RoleStageInvestigate, Prompt: "find it"},
		{Role: "@architect", Kind: assistantwire.RoleStageDesign, Prompt: "shape it"},
	}}, 1, now, roles)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := Decide(research, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptDone, ArtifactRef: "a.md"}, now)
	if err != nil || !dec.Accepted || research.Current != 1 {
		t.Fatalf("research stage 1: %+v %v", dec, err)
	}
	dec, err = Decide(research, assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptDone, ArtifactRef: "design.md"}, now)
	if err != nil || !dec.WaitReview || research.State != assistantwire.RolePipelinePendingReview {
		t.Fatalf("research final stage: %+v %v state=%s", dec, err, research.State)
	}
	four, err := Normalize("four", "QA flow", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{
		{Role: "@codeinsight", Kind: assistantwire.RoleStageInvestigate, Prompt: "find it"},
		{Role: "@dev", Kind: assistantwire.RoleStageImplement, Prompt: "fix it"},
		{Role: "@qa", Kind: assistantwire.RoleStageVerify, Prompt: "verify it"},
		{Role: "@review", Kind: assistantwire.RoleStageReview, Prompt: "review it"},
	}}, 2, now, roles)
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("d", 40)
	for _, r := range []assistantwire.RolePipelineReceipt{
		{StageIndex: 0, Kind: assistantwire.RoleReceiptDone, ArtifactRef: "a.md"},
		{StageIndex: 1, Kind: assistantwire.RoleReceiptDone, Head: head},
		{StageIndex: 2, Kind: assistantwire.RoleReceiptDone, Head: head, Verdict: assistantwire.RoleVerdictPass},
	} {
		if _, err := Decide(four, r, now); err != nil {
			t.Fatalf("four-stage receipt %+v: %v", r, err)
		}
	}
	dec, err = Decide(four, assistantwire.RolePipelineReceipt{StageIndex: 3, Kind: assistantwire.RoleReceiptDone,
		Head: head, Verdict: assistantwire.RoleVerdictChanges, Findings: []string{"qa missed the timer leak"}}, now)
	if err != nil || !dec.Rework || four.Current != 1 || four.Reworks[0].ToStage != 1 {
		t.Fatalf("four-stage rework: %+v %v current=%d reworks=%+v", dec, err, four.Current, four.Reworks)
	}
	if _, err := Normalize("bad", "Bad", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{
		{Role: "@architect", Kind: assistantwire.RoleStageImplement, Worktree: true, Prompt: "write it"},
	}}, 1, now, roles); err == nil {
		t.Fatal("a readonly role was allowed to write in a worktree")
	}
}

func TestParallelReportRetriesOnlySameAssignment(t *testing.T) {
	now := time.Now()
	origin := parallelPipeline(t, 2, "@review", "@qa")
	if !SeatStarted(origin, 1, "@review", "runner-a", "worker", now) {
		t.Fatal("could not bind reviewer")
	}
	in := assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptBlocked, SeatRole: "@review"}
	for _, tc := range []struct {
		name   string
		change func(*assistantwire.RolePipeline)
		accept bool
	}{
		{"sibling", func(p *assistantwire.RolePipeline) { SeatStarted(p, 1, "@qa", "runner-a", "other", now) }, true},
		{"machine", func(p *assistantwire.RolePipeline) { p.Stages[1].VerifySeats[0].MachineID = "runner-b" }, false},
		{"session", func(p *assistantwire.RolePipeline) { p.Stages[1].VerifySeats[0].SessionID = "other" }, false},
		{"round", func(p *assistantwire.RolePipeline) { p.ReworkRounds++ }, false},
		{"new start", func(p *assistantwire.RolePipeline) { p.Stages[1].VerifySeats[0].StartedAt = now.Add(time.Second) }, false},
		{"commit", func(p *assistantwire.RolePipeline) { p.Stages[1].VerifySeats[0].Head = strings.Repeat("b", 40) }, false},
		{"replacement", func(p *assistantwire.RolePipeline) { p.CreatedAt = now.Add(time.Second) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestCASStore(origin)
			load := func() (*assistantwire.RolePipeline, error) {
				p, err := store.load()
				if err != nil {
					return nil, err
				}
				return p, checkReportAssignment(origin, p, in)
			}
			// A different write wins between authorization and the first save.
			save := func(p *assistantwire.RolePipeline, rev int64, at time.Time) (*assistantwire.RolePipeline, error) {
				if rev == 0 {
					other := Clone(origin)
					tc.change(other)
					if _, err := store.save(other, 0, at); err != nil {
						t.Fatal(err)
					}
				}
				return store.save(p, rev, at)
			}
			_, _, err := ApplyReceipt(load, save, in, 0, now)
			got, _ := store.load()
			if tc.accept {
				if err != nil || got.Revision != 2 || got.Stages[1].VerifySeats[0].State != assistantwire.RolePipelineSeatStateFailed {
					t.Fatalf("sibling prevented reporting: %v", err)
				}
			} else if !errors.Is(err, ErrConflict) || got.Revision != 1 || len(got.Attempts) != len(origin.Attempts) {
				t.Fatalf("a stale receipt crossed assignments: %v, revision %d", err, got.Revision)
			}
		})
	}
}
