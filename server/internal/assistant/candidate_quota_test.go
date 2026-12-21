//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestQuotaDispatchExplanationSurvivesCardAndReceiptProjection(t *testing.T) {
	now := time.Now().UTC()
	pick := models.TierPick{Candidate: 1, Of: 2, Tier: models.ModelTier{Launcher: "backup"}, Reason: models.TierReasonUnavailable,
		Checks: []models.TierCandidateCheck{{Launcher: "preferred", QuotaReset: now.Add(2 * time.Hour)}, {Launcher: "backup", Available: true}}}
	pick.QuotaNote, pick.QuotaBlocked = pick.QuotaExplanation(i18n.En, now)
	const want = "Using backup instead. preferred is expected to recover in about 2 hr."
	card := PlanTask{Title: "Check the files", Dispatch: pick.Dispatch()}
	raw, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	var restored PlanTask
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Dispatch == nil || restored.Dispatch.QuotaNote != want {
		t.Fatalf("card lacks quota note: %s", raw)
	}
	if receipt := taskPlanRoutingNotes([]PlanTask{restored}); !strings.Contains(receipt, want) {
		t.Fatalf("receipt lacks quota note: %q", receipt)
	}
	if receipt := quotaPreviewNotes(i18n.En, []PlanTask{{Title: card.Title}}, []string{want}); !strings.Contains(receipt, "Current route estimate. "+want) {
		t.Fatalf("queued receipt lacks estimated route: %q", receipt)
	}
}

func TestTaskPlanAccountQuotaReachesNodeAndCard(t *testing.T) {
	for _, allLimited := range []bool{false, true} {
		t.Run(map[bool]string{false: "fallback", true: "all_limited"}[allLimited], func(t *testing.T) {
			s, f, _ := newProfileTaskService(t)
			f.launcherList = []proto.Launcher{
				{Name: "primary", Agent: "codex", QuotaScope: "account-a"},
				{Name: "backup", Agent: "codex", QuotaScope: "account-b"},
			}
			putTierProfiles(t, s, "economy", map[string]models.ModelTier{
				"dev": {Candidates: []models.TierCandidate{{Launcher: "primary"}, {Launcher: "backup"}}},
			}, nil)
			now := time.Now()
			reset := now.Add(2 * time.Hour)
			row := proto.Session{SessionID: "exhausted", Launcher: "primary", UpdatedAt: now,
				TurnError: "You've hit your usage limit.", TurnErrorKind: proto.TurnErrorUsageLimit, TurnErrorResetsAt: &reset}
			row.SetQuotaScope("account-a")
			rows := []proto.Session{row}
			if allLimited {
				early := now.Add(time.Hour)
				row.SessionID, row.Launcher, row.TurnErrorResetsAt = "also-exhausted", "backup", &early
				row.SetQuotaScope("account-b")
				rows = append(rows, row)
			}
			s.devs.(*fleetDevs).setSessions("box", rows)
			task := profilePlanTask()
			task.Tier = "dev"
			res := profileMCPCall(t, s, "main", "task_plan", map[string]any{"tasks": []PlanTask{task}}, true, false)
			if res.IsError || len(res.Content) != 1 {
				t.Fatalf("task_plan: %+v", res)
			}
			receipt := res.Content[0].Text
			id := regexp.MustCompile(`plan_[0-9a-f]+`).FindString(receipt)
			if id == "" || !allLimited && (!strings.Contains(receipt, "backup") || !strings.Contains(receipt, "primary")) {
				t.Fatalf("unexpected route receipt: %s", receipt)
			}
			ctx := context.Background()
			if _, err := s.startPlan(ctx, id, nil, false); err != nil {
				t.Fatal(err)
			}
			var plan *TaskPlan
			waitFor(t, "quota dispatch on the plan card", func() bool {
				plan, _ = s.loadPlan(ctx, id)
				if plan == nil || plan.Tasks[0].Dispatch == nil {
					return false
				}
				return !allLimited || plan.Tasks[0].Error != ""
			})
			picked := plan.Tasks[0].Dispatch
			calls := profileNodeStarts(f)
			if allLimited {
				if len(calls) != 0 || !strings.Contains(picked.QuotaNote, "1") || picked.QuotaNote != plan.Tasks[0].Error {
					t.Fatalf("expected earliest reset and no node start, got %+v (%+v)", plan.Tasks[0], calls)
				}
			} else if len(calls) != 1 || picked.Launcher != "backup" || !strings.Contains(picked.QuotaNote, "backup") ||
				!strings.Contains(picked.QuotaNote, "primary") || !strings.Contains(picked.QuotaNote, "2") {
				t.Fatalf("expected one backup start and its recovery note: %+v (%+v)", picked, calls)
			}
		})
	}
}

func TestTaskDispatchUsageWindows(t *testing.T) {
	const claude, gemini = "claude-opus", "gemini-pro"
	for _, tc := range []struct {
		name, tier, launcher, model, scope string
		claudeUsed, geminiUsed             float64
		stale, missing                     bool
		wantModel                          string
		wait                               time.Duration
		wantReason                         string
	}{
		{name: "single exhausted", tier: "single", claudeUsed: 100, wait: 3 * time.Hour},
		{name: "stamped agy scope exhausted", tier: "single", scope: proto.RuntimeAccountQuotaScope("agy", "agy", "file:acct-a"), claudeUsed: 100, wait: 3 * time.Hour},
		{name: "stamped agy scope ordered detour", tier: "ordered", scope: proto.RuntimeAccountQuotaScope("agy", "agy", "file:acct-a"), claudeUsed: 100, wantModel: gemini},
		{name: "single healthy bucket", tier: "single", model: gemini, claudeUsed: 100, wantModel: gemini},
		{name: "explicit exhausted", launcher: "agy", model: claude, claudeUsed: 100, wait: 3 * time.Hour},
		{name: "explicit bypass", tier: "different", launcher: "agy", model: claude, claudeUsed: 100, wait: 3 * time.Hour},
		{name: "ordered detour", tier: "ordered", claudeUsed: 100, wantModel: gemini},
		{name: "all exhausted", tier: "ordered", claudeUsed: 100, geminiUsed: 100, wait: time.Hour},
		{name: "remaining below reserve", tier: "ordered", claudeUsed: 100, geminiUsed: 99, wantModel: gemini},
		{name: "over pace with quota", tier: "paced", claudeUsed: 84, geminiUsed: 99, wantModel: claude, wantReason: models.DispatchOverPace},
		{name: "unknown", tier: "single", missing: true, wantModel: claude},
		{name: "stale", tier: "single", stale: true, claudeUsed: 100, wantModel: claude},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, st := newProfileTaskService(t)
			agyScope := tc.scope
			if agyScope == "" {
				agyScope = proto.RuntimeQuotaScope("agy", "agy")
			}
			f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", QuotaScope: agyScope}, {Name: "codex", Agent: "codex"}}
			putRcLaunchers(t, s, map[string][]proto.Launcher{"box": f.launcherList})
			list := []models.TierCandidate{{Launcher: "agy", Model: claude}, {Launcher: "agy", Model: gemini}}
			putTierProfiles(t, s, "economy", map[string]models.ModelTier{
				"single": {Launcher: "agy", Model: claude}, "different": {Launcher: "codex"},
				"ordered": {Candidates: list, CandidatePolicy: models.CandidatePolicyOrdered}, "paced": {Candidates: list},
			}, nil)
			task := profilePlanTask()
			task.Tier, task.Launcher, task.Model = tc.tier, tc.launcher, tc.model
			plan := dispatchProfilePlan(t, s, st, task)
			now := time.Now()
			if !tc.missing {
				active := proto.UsageAccount{
					Provider: "antigravity", Local: true, Origin: "box/source/runtime:agy:active", CodexAccountKey: "active", SampledAt: now, Stale: tc.stale,
					Windows: []proto.UsageWindow{
						paceAt(now, "5h", 300, 2*time.Hour, tc.claudeUsed, "Third party"),
						paceAt(now, "5h", 300, 4*time.Hour, tc.geminiUsed, "Gemini models"),
					},
				}
				sibling := proto.UsageAccount{Provider: "agy", Local: true, Origin: "box/source/" + proto.AgyLauncherUsageSource("backup"),
					Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "Claude and GPT models")}}
				s.devs.(*fleetDevs).accounts = []proto.UsageAccount{active, sibling}
			}
			task = plan.Tasks[0]
			_, _, err := s.startTaskAgent(context.Background(), &task, false)
			starts := profileNodeStarts(f)
			if tc.wait > 0 {
				if task.tierChoice == nil || !task.tierChoice.QuotaBlocked {
					t.Fatalf("quota did not block the task: %+v", task.tierChoice)
				}
				reset := now.Add(tc.wait).UTC().Format(time.RFC3339)
				if task.Dispatch != nil && task.Dispatch.Args["recovers_at"] != reset {
					t.Errorf("dispatch recovery = %v, want %v", task.Dispatch.Args, reset)
				}
				if err == nil || !strings.Contains(err.Error(), reset) || len(starts) != 0 {
					t.Fatalf("want refusal with %s recovery and no node start, got err=%v starts=%d", tc.wait, err, len(starts))
				}
			} else if err != nil || len(starts) != 1 || task.Model != tc.wantModel || (tc.wantReason != "" && task.Dispatch.Reason != tc.wantReason) {
				t.Fatalf("want one %s start, got model=%s err=%v starts=%d", tc.wantModel, task.Model, err, len(starts))
			}
		})
	}
}

func TestTaskDispatchQuotaUsesResolvedLaunch(t *testing.T) {
	const claude = "claude-opus"
	for _, tc := range []struct {
		name, tier, launcher, runtime, channel, model string
		defaultLauncher, defaultModel, wantModel      string
		wantStart                                     bool
	}{
		{name: "launcher without model uses plan window", launcher: "codex", defaultLauncher: "codex"},
		{name: "launcher without model keeps unknown bucket available", launcher: "agy", defaultLauncher: "agy", wantStart: true},
		{name: "launcher with resolved model uses its bucket", launcher: "agy", defaultLauncher: "agy", defaultModel: claude, wantModel: claude},
		{name: "runtime and channel without legacy launcher", runtime: "agy", channel: "native:agy", model: claude, defaultLauncher: "agy", wantModel: claude},
		{name: "coding default supplies launcher and model", defaultLauncher: "agy", defaultModel: claude, wantModel: claude},
		{name: "tier bypass without model uses plan window", tier: "standard", launcher: "codex", defaultLauncher: "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := newProfileTaskService(t)
			f.launcherList = []proto.Launcher{
				{Name: "agy", Agent: "agy", QuotaScope: proto.RuntimeQuotaScope("agy", "agy")},
				{Name: "codex", Agent: "codex", QuotaScope: "codex:profile"},
			}
			putRcLaunchers(t, s, map[string][]proto.Launcher{"box": f.launcherList})
			setModel(t, s, "agent.new", ModelBinding{Provider: "launcher." + tc.defaultLauncher, Model: tc.defaultModel})
			reset := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
			s.devs.(*fleetDevs).accounts = []proto.UsageAccount{
				{Provider: "codex", Local: true, Origin: "box/source/profile", Windows: []proto.UsageWindow{{WindowMinutes: 300, ResetsAt: &reset, UsedPercent: 100}}},
				{Provider: "agy", Local: true, Origin: "box/source/runtime:agy", Windows: []proto.UsageWindow{{Model: "Third-party", WindowMinutes: 300, ResetsAt: &reset, UsedPercent: 100}}},
			}
			task := profilePlanTask()
			task.Tier, task.Launcher, task.Runtime, task.Channel, task.Model = tc.tier, tc.launcher, tc.runtime, tc.channel, tc.model
			_, _, err := s.startTaskAgent(t.Context(), &task, false)
			if task.Resolved == nil || task.Resolved.EffectiveModel() != tc.wantModel || task.Launcher != tc.defaultLauncher {
				t.Fatalf("unexpected resolved launch: %+v, launcher=%q, err=%v", task.Resolved, task.Launcher, err)
			}
			starts := profileNodeStarts(f)
			if tc.wantStart {
				if err != nil || len(starts) != 1 {
					t.Fatalf("unresolved model bucket: starts=%d err=%v", len(starts), err)
				}
			} else if task.tierChoice == nil || !task.tierChoice.QuotaBlocked || err == nil || !strings.Contains(err.Error(), reset.Format(time.RFC3339)) || len(starts) != 0 {
				t.Fatalf("want quota refusal until %s before node start, got pick=%+v starts=%d err=%v", reset, task.tierChoice, len(starts), err)
			}
		})
	}
}

func TestTaskQuotaBlockWithoutUsageSkipsNodeCalls(t *testing.T) {
	s, f, _ := newProfileTaskService(t)
	before := f.callCount()
	block := s.models().TaskQuotaBlock(t.Context(), "box", "codex", "")
	if calls := f.callCount() - before; block != nil || calls != 0 {
		t.Fatalf("no usage accounts: block=%+v, node calls=%d", block, calls)
	}
}

func TestTaskDispatchRechecksQuotaAfterRerouteWithoutModel(t *testing.T) {
	s, f, d := admissionHub(t)
	healthyIdle(d)
	d.machines["busy"] = admissionMachine(8)
	d.samples["busy"] = admissionSample(40, 16<<30, 15<<30, 2)
	f.launcherList = []proto.Launcher{{Name: "codex", Agent: "codex", QuotaScope: "codex:profile"}}
	reset := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	d.accounts = []proto.UsageAccount{{Provider: "codex", Local: true, Origin: "idle/source/profile",
		Windows: []proto.UsageWindow{{WindowMinutes: 300, ResetsAt: &reset, UsedPercent: 100}}}}
	task := admissionPlanTask("busy", machineFlexible)
	task.Launcher, task.Runtime = "", "codex"
	_, _, err := s.startTaskAgent(t.Context(), task, false)
	if task.Resolved == nil || string(task.Resolved.Machine) != "idle" || task.Machine != "idle" {
		t.Fatalf("expected placement on the second machine, got %s, resolved=%+v err=%v", task.Machine, task.Resolved, err)
	}
	if starts := profileNodeStarts(f); err == nil || !strings.Contains(err.Error(), reset.Format(time.RFC3339)) || len(starts) != 0 {
		t.Fatalf("want quota refusal on the landing machine until %s, got starts=%d err=%v", reset, len(starts), err)
	}
}

func TestTaskWindowResetIndependentOfAntigravityText(t *testing.T) {
	ctx := t.Context()
	s, f, _ := newProfileTaskService(t)
	const model = "claude-opus"
	f.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", QuotaScope: proto.RuntimeQuotaScope("agy", "agy")}}
	putRcLaunchers(t, s, map[string][]proto.Launcher{"box": f.launcherList})
	now := time.Now()
	estimate := now.Add(4 * time.Hour)
	s.models().RecordHealth(ctx, "box", "agy", models.HealthResult{Agent: "agy", Model: model, Source: models.HealthSourceCheck,
		Kind: models.ErrKindUsageLimit, Err: "Individual quota reached. Resets in 4h.", ResetsAt: &estimate})
	if c := s.models().TaskQuotaCheck(ctx, "box", "agy", model); c.Available || !c.QuotaReset.IsZero() {
		t.Fatalf("the model health failure supplied a window reset: %+v", c)
	}
	reset := now.Add(time.Hour)
	s.devs.(*fleetDevs).accounts = []proto.UsageAccount{{Provider: "agy", Local: true, Origin: "box/source/runtime:agy",
		Windows: []proto.UsageWindow{{WindowMinutes: 300, Model: "Claude and GPT models", UsedPercent: 100, ResetsAt: &reset}}}}
	if c := s.models().TaskQuotaCheck(ctx, "box", "agy", model); c.Available || !c.QuotaReset.Equal(reset) {
		t.Fatalf("window reset was lost behind the model health failure: %+v", c)
	}
}
