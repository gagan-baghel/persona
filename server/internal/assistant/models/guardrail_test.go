package models

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/quotaroute"
)

func TestGuardrailWorkloadMatrix(t *testing.T) {
	person := WithPersonStart(context.Background())
	tests := []struct {
		name  string
		ctx   context.Context
		facts TierFacts
		want  string
	}{
		{name: "empty defaults to interactive", ctx: context.Background(), want: quotaroute.WorkloadInteractiveMain},
		{name: "person start wins over subagent entry", ctx: person, facts: TierFacts{}, want: quotaroute.WorkloadInteractiveMain},
		{name: "person start wins over scheduled flag", ctx: person, facts: TierFacts{ScheduledChat: true}, want: quotaroute.WorkloadInteractiveMain},
		{name: "http session", ctx: withEntryPoint(context.Background(), "http_sessions"), want: quotaroute.WorkloadInteractiveMain},
		{name: "lark main chat", ctx: withEntryPoint(context.Background(), "lark_start"), want: quotaroute.WorkloadInteractiveMain},
		{name: "manual scheduled run", ctx: context.Background(), facts: TierFacts{ScheduledChat: true, Manual: true}, want: quotaroute.WorkloadInteractiveMain},
		{name: "scheduled chat", ctx: context.Background(), facts: TierFacts{ScheduledChat: true}, want: quotaroute.WorkloadBackgroundRoutine},
		{name: "auto review", ctx: withEntryPoint(context.Background(), "auto_review"), want: quotaroute.WorkloadBackgroundRoutine},
		{name: "launcher repair", ctx: withEntryPoint(context.Background(), "launcher_repair"), want: quotaroute.WorkloadBackgroundRoutine},
		{name: "explicit background scheduler", ctx: WithGuardrailWorkload(context.Background(), quotaroute.WorkloadBackgroundRoutine), want: quotaroute.WorkloadBackgroundRoutine},
		{name: "explicit background cannot override person", ctx: WithGuardrailWorkload(person, quotaroute.WorkloadBackgroundRoutine), want: quotaroute.WorkloadInteractiveMain},
	}
	for _, ep := range []string{"task_plan", "agent_start", "task_spawn", "dispatch_start", "a2a_send", "backend_workspace", "session_review", "todo_handoff", "task_successor", "timeout_continue"} {
		tests = append(tests, struct {
			name  string
			ctx   context.Context
			facts TierFacts
			want  string
		}{name: ep, ctx: withEntryPoint(context.Background(), ep), want: quotaroute.WorkloadSubagentBatch})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := guardrailWorkload(tc.ctx, tc.facts); got != tc.want {
				t.Fatalf("guardrailWorkload() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGuardrailPreviewIsInteractive(t *testing.T) {
	in := TierRankInput{preview: true, workload: quotaroute.WorkloadBackgroundRoutine}
	if got := in.workloadClass(); got != quotaroute.WorkloadInteractiveMain {
		t.Fatalf("preview workload = %q, want interactive_main", got)
	}
	in.preview = false
	if got := in.workloadClass(); got != quotaroute.WorkloadBackgroundRoutine {
		t.Fatalf("scheduled workload = %q, want background_routine", got)
	}
	in.workload = "unexpected"
	if got := in.workloadClass(); got != quotaroute.WorkloadInteractiveMain {
		t.Fatalf("unknown workload = %q, want interactive_main", got)
	}
}

func TestGuardrailIncompleteKnownLevelAndFailOpen(t *testing.T) {
	readAt := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	raw := []byte(`{"schema":"quota/1","pools":[{"id":"example-pool","provider":"example","pool_kind":"metered"}],"guardrails":[{"id":"example-weekly","provider":"example","mode":"soft_tiered","level":"pause_background","paused_workloads":["background_routine"],"incomplete":true}]}`)
	snap, ok := quotaroute.Parse(raw, readAt)
	if !ok {
		t.Fatal("quota document did not parse")
	}
	g, ok := snap.PoolGuardrail(snap.Pools()[0])
	if !ok {
		t.Fatal("provider guardrail did not attach")
	}
	if d := quotaroute.EvaluateGuardrail(g, quotaroute.WorkloadBackgroundRoutine, false); !d.Blocked() || !d.Soft() || d.Level() != quotaroute.GuardrailLevelPauseBackground {
		t.Fatalf("incomplete known-level guardrail decision = %+v, want a soft background block", d)
	}
	if d := quotaroute.EvaluateGuardrail(g, quotaroute.WorkloadInteractiveMain, false); d.Blocked() {
		t.Fatalf("soft guardrail blocked interactive main: %+v", d)
	}
	if d := quotaroute.EvaluateGuardrail(g, quotaroute.WorkloadBackgroundRoutine, true); d.Blocked() || d.Level() != "" {
		t.Fatalf("stale guardrail must fail open, got %+v", d)
	}

	unknownRaw := []byte(`{"schema":"quota/1","pools":[{"id":"example-pool","provider":"example","pool_kind":"metered"}],"guardrails":[{"provider":"example","mode":"soft_tiered","level":"future_level","paused_workloads":["background_routine"]}]}`)
	unknown, ok := quotaroute.Parse(unknownRaw, readAt)
	if !ok {
		t.Fatal("unknown level document did not parse")
	}
	ug, _ := unknown.PoolGuardrail(unknown.Pools()[0])
	if d := quotaroute.EvaluateGuardrail(ug, quotaroute.WorkloadBackgroundRoutine, false); d.Blocked() {
		t.Fatalf("unknown level must fail open, got %+v", d)
	}

	missing, ok := quotaroute.Parse([]byte(`{"schema":"quota/1","pools":[{"id":"example-pool","provider":"example","pool_kind":"metered"}]}`), readAt)
	if !ok {
		t.Fatal("old extension document did not parse")
	}
	if _, ok := missing.PoolGuardrail(missing.Pools()[0]); ok {
		t.Fatal("a document without guardrails must not invent one")
	}
}

func TestHardPoolBlocksInteractiveAndCannotBecomeJudgmentFallback(t *testing.T) {
	readAt := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	raw := []byte(`{"schema":"quota/1","pools":[{"id":"example-pool","provider":"example","pool_kind":"metered","guardrail":{"mode":"hard_pool","level":"blocked","paused_workloads":["interactive_main"]}}]}`)
	snap, ok := quotaroute.Parse(raw, readAt)
	if !ok {
		t.Fatal("hard-pool document did not parse")
	}
	pool := snap.Pools()[0]
	query := quotaroute.NewQuery(readAt, "", quotaroute.ClassJudgment, quotaroute.DefaultParams()).
		ForWorkload(quotaroute.WorkloadInteractiveMain).WithGuardrails(snap.Guardrails())
	score := quotaroute.ScorePool(pool, query)
	if score.State() != quotaroute.StateBlocked {
		t.Fatalf("hard-pool score state=%s, want blocked", score.State())
	}
	ranking := quotaroute.Rank([]quotaroute.Candidate{quotaroute.NewCandidate(0, true, 1, score)},
		quotaroute.ClassJudgment, quotaroute.DefaultParams())
	if ranking.Reason() != quotaroute.RankWait || ranking.Index() != -1 {
		t.Fatalf("judgment ranking reason=%s index=%d, want wait with no fallback", ranking.Reason(), ranking.Index())
	}
	if decision, ok := score.Guardrail(); !ok || !decision.Blocked() {
		t.Fatalf("guardrail decision=%+v present=%v, want blocked", decision, ok)
	}
}

func TestMarkGuardrailBlockedUsesBoundedQuotaHold(t *testing.T) {
	now := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	check := TierCandidateCheck{Available: true, CapacityCooldown: true}
	markGuardrailBlocked(&check, guardrailRetryAt(now))
	if check.Available || check.CapacityCooldown {
		t.Fatalf("guardrail block did not take over the candidate: %+v", check)
	}
	if got := check.QuotaReset.Sub(now); got != guardrailRetryAfter {
		t.Fatalf("guardrail retry = %s, want %s", got, guardrailRetryAfter)
	}
	if guardrailRetryAfter != 10*time.Minute {
		t.Fatalf("guardrail retry = %s, want 10m", guardrailRetryAfter)
	}
}
