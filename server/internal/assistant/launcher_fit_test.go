//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A new Agent's launcher on the computer it starts on (#2640, launcher_fit.go).

func scopedLauncherFitHub(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	s, f := launcherFitHub(t)
	addProvider(t, s, `{"name":"managed","base_url":"https://provider.example.com","model":"managed-model","api_key":"test-key","share":"selected","scope_machines":["box"]}`)
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.managed", Model: "managed-model", Effort: "high"})
	return s, f
}

func TestScopedManagedDefaultIsSwappedForTask(t *testing.T) {
	s, f := scopedLauncherFitHub(t)
	ctx := t.Context()
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"l4","cwd":"~/code/app","why":"A quick check"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	p, err := s.loadPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if task := p.Tasks[0]; task.Machine != "l4" || task.Launcher != "claude" ||
		!strings.Contains(task.Why, "managed") || !strings.Contains(task.Why, "claude") {
		t.Fatalf("task placement = %+v, want claude on l4 with a swap note", task)
	}
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	todoID := todoIDOfPlan(t, s, id)
	waitFor(t, "the swapped agent linked", func() bool { return len(todoNow(s, todoID).Agents) == 1 })
	if st := startsOf(f); len(st) != 1 || st[0]["launcher"] != "claude" ||
		!unset(st[0]["model"]) || !unset(st[0]["effort"]) || !slices.Equal(taskStartMachines(f), []string{"l4"}) {
		t.Fatalf("starts = %v on %v, want l4's claude with its own defaults", st, taskStartMachines(f))
	}
}

func TestScopedManagedExplicitStartIsRefused(t *testing.T) {
	s, f := scopedLauncherFitHub(t)
	saveTier(t, s, "strong", models.ModelTier{Launcher: "managed", Model: "managed-model"})
	for _, tc := range []struct {
		key, value string
	}{
		{"launcher", "managed"},
		{"tier", "strong"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			params := map[string]any{"machine": "l4", "cwd": "/home/me/code", "prompt": "Reply with pong", tc.key: tc.value}
			raw, err := json.Marshal(params)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if _, err := s.runTool(ctx, "server", "conv9", "agent_start", raw); err == nil || !strings.Contains(err.Error(), "managed") {
				t.Fatalf("agent_start refusal = %v", err)
			}
			if _, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: params}); codeOf(err) != proto.CodeLauncherOutOfScope {
				t.Fatalf("app start refusal = %v, want %s", err, proto.CodeLauncherOutOfScope)
			}
			if len(startsOf(f)) != 0 {
				t.Fatalf("a start reached the node: %v", startsOf(f))
			}
		})
	}
}

func TestScopedManagedLauncherAvailability(t *testing.T) {
	s, f := scopedLauncherFitHub(t)
	ctx := t.Context()
	saveTier(t, s, "strong", models.ModelTier{Candidates: []models.TierCandidate{{Launcher: "managed"}, {Launcher: "claude"}}})
	for _, tc := range []struct {
		name string
		list []proto.Launcher
	}{
		{"readable", []proto.Launcher{{Name: "claude", Source: "zshrc"}}},
		{"stale alias", []proto.Launcher{{Name: "managed", Source: "zshrc"}, {Name: "claude", Source: "zshrc"}}},
		{"unreadable", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.mu.Lock()
			f.zshrc["l4"] = tc.list
			f.mu.Unlock()
			if available, reason, agent := s.models().AvailabilityOn("l4").Check(ctx, "managed"); available || reason == "" || agent != "" {
				t.Errorf("l4 tier candidate = %v, %q, %q", available, reason, agent)
			}
			pick, err := s.models().PickTierCandidate(ctx, "strong", models.TierFacts{Machine: "l4"})
			if err != nil || pick.Tier.Launcher != "claude" || pick.Reason != models.TierReasonUnavailable {
				t.Errorf("l4 tier pick = %+v, %v", pick, err)
			}
			if names, _, err := s.models().HealthLaunchers(ctx, "l4"); err != nil || slices.Contains(names, "managed") {
				t.Errorf("l4 health launcher list = %v, %v", names, err)
			}
			if s.models().LauncherOn(ctx, "l4", "managed") {
				t.Error("l4 can receive a health detour for the scoped launcher")
			}
			if _, got := s.models().ProbeLauncherHealth(ctx, "l4", "managed"); got {
				t.Error("l4 returned a health probe for the out-of-scope launcher")
			}
			p := newPlacement("l4", "fixed")
			params := map[string]any{"launcher": "managed", "model": "managed-model"}
			m, _ := s.device(ctx, "l4")
			note, _, err := s.models().FitLauncher(context.WithValue(ctx, placementKey{}, p), m, models.StartPick{}, params)
			if err != nil || params["launcher"] != "claude" || note == "" ||
				!slices.ContainsFunc(p.candidate("l4").Hits, func(h placementHit) bool { return h.Key == "launcher_missing" && h.Args["launcher"] == "managed" }) {
				t.Errorf("l4 default fit = %v, note %q, error %v, placement %+v", params, note, err, p.Candidates)
			}
		})
	}
	if available, reason, agent := s.models().AvailabilityOn("box").Check(ctx, "managed"); !available || reason != "" || agent != "claude" {
		t.Errorf("box tier candidate = %v, %q, %q", available, reason, agent)
	}
	if names, _, err := s.models().HealthLaunchers(ctx, "box"); err != nil || !slices.Contains(names, "managed") {
		t.Errorf("box health launcher list = %v, %v", names, err)
	}
}

// A default the computer lacks: the plan card already names the launcher that will run there (claude, with its own
// default model) and its why says so; the task starts on it, even with the default's failed start on record there.
func TestDefaultLauncherTheComputerLacksIsSwappedAndSaid(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	// The first try, before this fix, failed in the terminal: a record that would hold the default there.
	s.models().RecordHealth(ctx, "l4", "gateway", models.HealthResult{Err: "zsh:1: command not found: gateway", Source: models.HealthSourceStart, Kind: models.ErrKindNotInTerminal})
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"l4","cwd":"~/code/app","why":"A quick check"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	p, err := s.loadPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	task := p.Tasks[0]
	if task.Machine != "l4" || task.Launcher != "claude" || task.Model != "" || task.Effort != "" ||
		!strings.HasPrefix(task.Why, "A quick check (") || !strings.Contains(task.Why, "gateway") || !strings.Contains(task.Why, "claude") {
		t.Fatalf("the card does not show what runs: %+v", task)
	}
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool { return len(startsOf(f)) == 1 })
	st := startsOf(f)[0]
	if _, model := st["model"]; st["launcher"] != "claude" || model || !unset(st["effort"]) || taskStartMachines(f)[0] != "l4" {
		t.Fatalf("started with %v", st)
	}
	todoID := todoIDOfPlan(t, s, id)
	waitFor(t, "the agent linked", func() bool { return len(todoNow(s, todoID).Agents) == 1 })
	if e := todoNow(s, todoID).StartError; e != "" {
		t.Fatalf("start error: %s", e)
	}

	// agent_start says so in its answer and starts claude; on box, which has it, the default runs as configured.
	out, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"l4","cwd":"/home/me/code","prompt":"Reply with pong"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Note: ") || !strings.Contains(out, "gateway") || !strings.Contains(out, "claude") {
		t.Fatalf("the answer does not say: %s", out)
	}
	if st := startsOf(f)[1]; st["launcher"] != "claude" || st["model"] != nil {
		t.Fatalf("agent_start started %v", st)
	}
	if out, err = s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"box","cwd":"/Users/me/code","prompt":"Reply with pong"}`)); err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[2]; st["launcher"] != "gateway" || st["model"] != "gw-model" || st["effort"] != "high" || strings.Contains(out, "Note: ") {
		t.Fatalf("box: %v\n%s", st, out)
	}

	// New Agent in the apps with no launcher picked, and a message resuming an Agent started outside Persona.
	params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: map[string]any{"cwd": "/home/me/code", "launcher": ""}})
	if err != nil || params["launcher"] != "claude" || params["model"] != nil || params["effort"] != nil {
		t.Fatalf("new agent: %v %v", params, err)
	}
	params, err = s.AgentResumeParams(ctx, AgentResumeParams{MachineID: "l4", SessionID: "outside-1", Params: map[string]any{}})
	if err != nil || params["launcher"] != "claude" || params["model"] != nil {
		t.Fatalf("resume: %v %v", params, err)
	}
	if params, _ = s.AgentResumeParams(ctx, AgentResumeParams{MachineID: "box", SessionID: "outside-2", Params: map[string]any{}}); params["launcher"] != "gateway" {
		t.Fatalf("resume on box: %v", params)
	}
}

// An explicit tier is a caller choice, not a default: where its launcher is not on the computer the start is refused
// before a tab opens and the computer's launchers are named; nothing is substituted and the preset is not cleared
// silently (#12032).
func TestExplicitTierLauncherTheComputerLacksIsRefused(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	saveTier(t, s, "strong", models.ModelTier{Launcher: "gateway", Model: "gw-big", Effort: "max"})
	// agent_start (the direct MCP path): no agent starts, the refusal says what l4 has.
	_, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"l4","cwd":"/home/me/code","prompt":"Reply with pong","tier":"strong"}`))
	if err == nil || !strings.Contains(err.Error(), "gateway") || !strings.Contains(err.Error(), "claude, other") ||
		!strings.Contains(err.Error(), "no agent was started") {
		t.Fatalf("agent_start: %v", err)
	}
	if starts := startsOf(f); len(starts) != 0 {
		t.Fatalf("a tab opened: %v", starts)
	}
	// New Agent in the apps: the same coded refusal as a launcher the computer lacks.
	_, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: map[string]any{"tier": "strong"}, Lang: "en"})
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != proto.CodeLauncherMissing || !strings.Contains(re.Message, "Launcher gateway isn’t on l4") ||
		!strings.Contains(re.Message, "claude, other") {
		t.Fatalf("new agent: %v", err)
	}
	if starts := startsOf(f); len(starts) != 0 {
		t.Fatalf("a tab opened: %v", starts)
	}
}

// An explicit tier whose launcher the computer has runs that preset unchanged: its launcher, model, effort and speed
// reach the start, with no swap note (#12032).
func TestExplicitTierWithItsLauncherPresentPreservesThePreset(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	f.mu.Lock()
	f.zshrc["box"] = []proto.Launcher{{Name: "gateway", Source: "zshrc", Agent: "codex"}}
	f.mu.Unlock()
	saveTier(t, s, "strong", models.ModelTier{Launcher: "gateway", Model: "gw-big", Effort: "max", Speed: "fast"})
	out, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"box","cwd":"/Users/me/code","prompt":"Reply with pong","tier":"strong"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Note: ") {
		t.Fatalf("a present launcher needs no swap note: %s", out)
	}
	if st := startsOf(f)[0]; st["launcher"] != "gateway" || st["model"] != "gw-big" || st["effort"] != "max" || st["speed"] != "fast" {
		t.Fatalf("the preset did not reach the start: %v", st)
	}
	// New Agent in the apps preserves the same preset.
	params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "box", Params: map[string]any{"tier": "strong"}, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if params["launcher"] != "gateway" || params["model"] != "gw-big" || params["effort"] != "max" || params["speed"] != "fast" {
		t.Fatalf("new agent lost the preset: %v", params)
	}
}

// A launcher named alongside a tier keeps the existing precedence: the caller's launcher runs when the computer has it,
// and a tier whose launcher differs gives nothing, so no new refusal is introduced (#12032).
func TestNamedLauncherKeepsPrecedenceOverATier(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	saveTier(t, s, "strong", models.ModelTier{Launcher: "gateway", Model: "gw-big", Effort: "max"})
	// l4 has claude, not the tier's gateway: claude is named explicitly and runs, the tier contributes nothing.
	if _, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(
		`{"machine":"l4","cwd":"/home/me/code","prompt":"Reply with pong","launcher":"claude","tier":"strong"}`)); err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[0]; st["launcher"] != "claude" || st["model"] != nil {
		t.Fatalf("the named launcher did not win: %v", st)
	}
}

func TestTaskPlanTierLauncherTheComputerLacksIsRefused(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	saveTier(t, s, "standard", models.ModelTier{Launcher: "gateway", Model: "gw-big", Effort: "max"})
	_, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"l4","cwd":"~/code/app","tier":"standard"}]}`))
	if err == nil || !strings.Contains(err.Error(), "task 1: ") || !strings.Contains(err.Error(), "gateway") ||
		!strings.Contains(err.Error(), "claude, other") {
		t.Fatalf("task_plan: %v", err)
	}
	if starts := startsOf(f); len(starts) != 0 {
		t.Fatalf("a tab opened: %v", starts)
	}
}

// A planned tier whose launcher the destination has is kept on the card and reaches the start with its whole preset.
func TestTaskPlanTierWithItsLauncherPresentKeepsThePreset(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	f.mu.Lock()
	f.zshrc["box"] = []proto.Launcher{{Name: "gateway", Source: "zshrc", Agent: "codex"}}
	f.mu.Unlock()
	saveTier(t, s, "standard", models.ModelTier{Launcher: "gateway", Model: "gw-big", Effort: "max", Speed: "fast"})
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"box","cwd":"~/code/app","tier":"standard"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	p, err := s.loadPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if task := p.Tasks[0]; task.Tier != "standard" || task.Launcher != "" {
		t.Fatalf("the card did not keep the explicit tier: %+v", task)
	}
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the preset's start", func() bool { return len(startsOf(f)) == 1 })
	if st := startsOf(f)[0]; st["launcher"] != "gateway" || st["model"] != "gw-big" || st["effort"] != "max" || st["speed"] != "fast" {
		t.Fatalf("the preset did not reach the start: %v", st)
	}
}

// Refusal at dispatch: a tier whose launcher was present while the card was made but is gone before session.start
// starts nothing and records the refusal on the to-do (#12032).
func TestExplicitTierRefusedAtDispatchWhenLauncherDisappears(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	saveTier(t, s, "standard", models.ModelTier{Launcher: "gateway", Model: "gw-big", Effort: "max"})
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"box","cwd":"~/code/app","tier":"standard"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	f.mu.Lock()
	f.zshrc["box"] = []proto.Launcher{{Name: "claude", Source: "zshrc"}}
	f.mu.Unlock()
	s.models().InvalidateLauncherListCache("box")
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	todoID := todoIDOfPlan(t, s, id)
	waitFor(t, "the refusal", func() bool { return todoNow(s, todoID).StartError != "" })
	if e := todoNow(s, todoID).StartError; !strings.Contains(e, "gateway") || len(startsOf(f)) != 0 {
		t.Fatalf("start error %q, starts %v", e, startsOf(f))
	}
}

// A tier on a computer whose launcher list cannot be read is not second-guessed: the start goes out with the preset,
// as a named launcher already does on an unreadable list (#12032).
func TestExplicitTierOnAnUnreadableLauncherListIsNotRefused(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	saveTier(t, s, "standard", models.ModelTier{Launcher: "gateway", Model: "gw-big", Effort: "max"})
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"server","cwd":"~/code/app","why":"A quick check","tier":"standard"}]}`))
	if err != nil {
		t.Fatalf("refused on a guess: %v", err)
	}
	id := planID(t, res)
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool { return len(startsOf(f)) == 1 })
	if st := startsOf(f)[0]; st["launcher"] != "gateway" || st["model"] != "gw-big" || st["effort"] != "max" {
		t.Fatalf("the preset did not reach the start: %v", st)
	}
}

// A tier the start-defaults policy selected for this start is a choice too: a preset whose launcher the computer lacks
// at fit time is refused rather than substituted (#12032). The candidate source says the preset can start (its view
// when the rule chose it), while the computer's live launcher list no longer has gateway: a stale read or a launcher
// removed between selection and the fit.
func TestStartDefaultsPresetTierMissingLauncherIsRefused(t *testing.T) {
	s, f := defaultsHub(t)
	stubStartDefaults(s, func(StartFacts) (StartDefaults, bool) { return fullDefaults("deep"), true })
	s.startCandidates = stubCandidateSource{rows: map[string]startCandidate{
		"deep": {Name: "deep", Launcher: "gateway", Agent: "codex", Available: true},
	}}
	task := defaultsTask()
	task.Machine, task.Cwd = "l4", "/home/me/code/app"
	_, _, err := s.startTaskAgent(context.Background(), &task, false)
	if err == nil || !strings.Contains(err.Error(), "gateway") || !strings.Contains(err.Error(), "claude, other") {
		t.Fatalf("policy start: %v", err)
	}
	if starts := startsOf(f); len(starts) != 0 {
		t.Fatalf("a tab opened: %v", starts)
	}
}

// A launcher the caller named that the computer lacks starts nothing, and the refusal lists what that computer has.
func TestNamedLauncherTheComputerLacksIsRefused(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	_, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"l4","cwd":"~/code/app","launcher":"gateway"}]}`))
	if err == nil || !strings.Contains(err.Error(), "task 1: ") || !strings.Contains(err.Error(), "gateway") || !strings.Contains(err.Error(), "claude, other") {
		t.Fatalf("task_plan: %v", err)
	}
	_, err = s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"l4","cwd":"/home/me/code","prompt":"Reply with pong","launcher":"gateway"}`))
	if err == nil || !strings.Contains(err.Error(), "claude, other") || !strings.Contains(err.Error(), "no agent was started") {
		t.Fatalf("agent_start: %v", err)
	}
	if starts := startsOf(f); len(starts) != 0 {
		t.Fatalf("a tab opened: %v", starts)
	}
	_, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: map[string]any{"launcher": "gateway"}, Lang: "en"})
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != proto.CodeLauncherMissing || !strings.Contains(re.Message, "Launcher gateway isn’t on l4") || !strings.Contains(re.Message, "claude, other") {
		t.Fatalf("new agent: %v", err)
	}
	// Where it is, it runs; so do claude and a managed launcher everywhere.
	if params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "box", Params: map[string]any{"launcher": "gateway"}}); err != nil || params["launcher"] != "gateway" {
		t.Fatalf("box: %v %v", params, err)
	}
	if params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: map[string]any{"launcher": "claude"}}); err != nil || params["launcher"] != "claude" {
		t.Fatalf("claude: %v %v", params, err)
	}
	// A plan the card moves to a computer that lacks the launcher it names fails that task, without a tab.
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"box","cwd":"~/code/app","launcher":"gateway"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	if _, err := s.startPlan(ctx, id, []PlanTask{{Machine: "l4"}}, false); err != nil {
		t.Fatal(err)
	}
	todoID := todoIDOfPlan(t, s, id)
	waitFor(t, "the refusal", func() bool { return todoNow(s, todoID).StartError != "" })
	if e := todoNow(s, todoID).StartError; !strings.Contains(e, "gateway") || len(startsOf(f)) != 0 {
		t.Fatalf("start error %q, starts %v", e, startsOf(f))
	}
}

// A computer whose list can't be read (offline, too slow, an old node) is not second-guessed: the default and a named
// launcher go out as they are.
func TestUnreadableLauncherListDoesNotBlock(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"server","cwd":"~/code/app","why":"A quick check"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	p, err := s.loadPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if task := p.Tasks[0]; task.Launcher != "" || task.Why != "A quick check" {
		t.Fatalf("changed on a guess: %+v", task)
	}
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool { return len(startsOf(f)) == 1 })
	if st := startsOf(f)[0]; st["launcher"] != "gateway" || st["model"] != "gw-model" {
		t.Fatalf("started with %v", st)
	}
	if _, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"server","cwd":"/home/me/code","prompt":"Reply with pong","launcher":"gateway"}`)); err != nil {
		t.Fatalf("refused on a guess: %v", err)
	}
	if st := startsOf(f)[1]; st["launcher"] != "gateway" {
		t.Fatalf("agent_start started %v", st)
	}
	if params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "server", Params: map[string]any{"launcher": "gateway"}}); err != nil || params["launcher"] != "gateway" {
		t.Fatalf("new agent: %v %v", params, err)
	}
	// An answer that names none of the node's own launchers is no list either (a node that read its shell names
	// claude at least): l4 says nothing now.
	f.mu.Lock()
	f.zshrc["l4"] = []proto.Launcher{}
	f.mu.Unlock()
	if params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: map[string]any{"launcher": "gateway"}}); err != nil || params["launcher"] != "gateway" {
		t.Fatalf("an empty answer: %v %v", params, err)
	}
	if params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "l4", Params: map[string]any{}}); err != nil || params["launcher"] != "gateway" || params["model"] != "gw-model" {
		t.Fatalf("an empty answer, the default: %v %v", params, err)
	}
}

// A plan made while the list could not be read swaps at dispatch, and the card then shows it.
func TestDispatchSwapsWhenThePreviewCouldNotTell(t *testing.T) {
	s, f := launcherFitHub(t)
	ctx := context.Background()
	l4 := f.zshrc["l4"]
	f.mu.Lock()
	delete(f.zshrc, "l4") // no list from l4 while the plan is made
	f.mu.Unlock()
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"l4","cwd":"~/code/app"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	f.mu.Lock()
	f.zshrc["l4"] = l4
	f.mu.Unlock()
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool { return len(startsOf(f)) == 1 })
	if st := startsOf(f)[0]; st["launcher"] != "claude" || st["model"] != nil {
		t.Fatalf("started with %v", st)
	}
	waitFor(t, "the card", func() bool {
		p, err := s.loadPlan(ctx, id)
		return err == nil && p.Tasks[0].Launcher == "claude" && strings.Contains(p.Tasks[0].Why, "gateway")
	})
}

// A new Agent on a computer whose engine is Paseo, which runs only its own providers (#8140, launcher_fit_engine.go).

// A task on pbox whose launcher Paseo does not have runs on Paseo's provider of the same kind: the card names it and its
// why says so before anything starts; the model the default named is the shell codex's, which codex-cpa does not offer,
// so it runs codex-cpa's own, while the effort goes with it (Paseo lowers one its model lacks, and says so).
func TestTaskOnPaseoGetsAProviderOfTheSameKind(t *testing.T) {
	s, f := paseoFitHub(t)
	ctx := context.Background()
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"pbox","cwd":"~/code/app","why":"A quick check"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	p, err := s.loadPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	task := p.Tasks[0]
	if task.Launcher != "codex-cpa" || task.Model != "" || task.Effort != "xhigh" || !strings.HasPrefix(task.Why, "A quick check (") ||
		!containsAll(task.Why, "Paseo", "pbox", "“codex”", "“codex-cpa”", "gpt-6") {
		t.Fatalf("the card does not show what runs: %+v", task)
	}
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool { return len(startsOf(f)) == 1 })
	if st := startsOf(f)[0]; st["launcher"] != "codex-cpa" || st["model"] != nil || st["effort"] != "xhigh" {
		t.Fatalf("started with %v", st)
	}

	// agent_start says so on its answer; one Paseo has (krcc, its own provider of the shell's name) runs as named.
	out, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"pbox","cwd":"/home/me/code","prompt":"Reply with pong"}`))
	if err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[1]; st["launcher"] != "codex-cpa" || !strings.Contains(out, "Note: ") || !strings.Contains(out, "codex-cpa") {
		t.Fatalf("agent_start: %v\n%s", st, out)
	}
	out, err = s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"pbox","cwd":"/home/me/code","prompt":"Reply with pong","launcher":"krcc"}`))
	if err != nil {
		t.Fatal(err)
	}
	if st := startsOf(f)[2]; st["launcher"] != "krcc" || strings.Contains(out, "Note: ") {
		t.Fatalf("krcc: %v\n%s", st, out)
	}

	// Plain claude (Claude Code's default): Paseo's first Claude Code provider, said.
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.claude"})
	params, err := s.AgentStartParams(ctx, AgentStartParams{MachineID: "pbox", Params: map[string]any{"cwd": "/home/me/code"}})
	if err != nil || params["launcher"] != "claude-sub" {
		t.Fatalf("new agent with claude: %v %v", params, err)
	}
}

// None of that kind on pbox: the task, agent_start and New Agent are refused with the reason, nothing starts, and no
// other kind of agent runs in its place.
func TestNoProviderOfTheKindOnPaseoIsRefused(t *testing.T) {
	s, f := paseoFitHub(t)
	ctx := context.Background()
	_, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"pbox","cwd":"/home/me/code","prompt":"Reply","launcher":"traex"}`))
	if err == nil || !containsAll(err.Error(), "Paseo", "pbox", "traex", "claude-sub, codex-cpa, krcc", "no agent was started") {
		t.Fatalf("agent_start: %v", err)
	}
	_, err = s.AgentStartParams(ctx, AgentStartParams{MachineID: "pbox", Params: map[string]any{"cwd": "/home/me/code", "launcher": "traex"}})
	if err == nil {
		t.Fatal("New Agent with traex was not refused")
	}
	if len(startsOf(f)) != 0 {
		t.Fatalf("started %v", startsOf(f))
	}
}

// What the engine ran in place of what was asked (a race the card could not see, or an effort the model lacks) comes
// back with the session: the task names what runs and says so, agent_start's answer too, and the health and use of
// the launcher that ran are recorded under it.
func TestEngineSaysWhatItRanInstead(t *testing.T) {
	s, f := paseoFitHub(t)
	ctx := context.Background()
	f.startReply = func(params map[string]any, sess *proto.Session) *proto.StartInstead {
		sess.Launcher, sess.Effort = "codex-cpa", "high"
		return &proto.StartInstead{Effort: "xhigh"}
	}
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Ping","permission":"bypassPermissions","prompt":"Reply with pong","machine":"pbox","cwd":"~/code/app","why":"A quick check"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := planID(t, res)
	if _, err := s.startPlan(ctx, id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the why updated", func() bool {
		p, err := s.loadPlan(ctx, id)
		return err == nil && strings.Contains(p.Tasks[0].Why, "xhigh") && p.Tasks[0].Effort == "high"
	})
	out, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"pbox","cwd":"/home/me/code","prompt":"Reply","launcher":"codex-cpa","effort":"xhigh"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !containsAll(out, "Note: ", "“codex-cpa”", "xhigh", " high") {
		t.Fatalf("agent_start's answer: %s", out)
	}
}

// New Agent's list on pbox is Paseo's providers alone: no provider kept in Persona, no plain claude, no launcher of the
// login shell's. The main chat's menu lists the computer's own, which the assistant runs on its command line.
func TestNewAgentListOnPaseoIsItsProviders(t *testing.T) {
	s, f := paseoFitHub(t)
	ctx := context.Background()
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "deepseek-gw", BaseURL: "https://gw.example", Model: "m"}})
	names := func(query string) []string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/machines/pbox/launchers"+query, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req.WithContext(ctx))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body)
		}
		var body struct {
			Launchers []struct {
				Name string `json:"name"`
			} `json:"launchers"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		var out []string
		for _, l := range body.Launchers {
			out = append(out, l.Name)
		}
		return out
	}
	if got := names(""); !slices.Equal(got, []string{"claude-sub", "codex-cpa", "krcc"}) {
		t.Fatalf("New Agent on pbox lists %v", got)
	}
	query := "?purpose=assistant&host=paseo"
	live := names(query)
	if slices.Contains(live, "claude-sub") || !slices.Contains(live, "krcc") ||
		!slices.Contains(live, "claude") || !slices.Contains(live, "deepseek-gw") {
		t.Fatalf("the main chat's machine-wide menu lists %v", live)
	}
	_ = s.models().ZshrcLaunchers(ctx, true)
	old := models.LauncherSyncTimeout
	models.LauncherSyncTimeout = 50 * time.Millisecond
	t.Cleanup(func() { models.LauncherSyncTimeout = old })
	f.mu.Lock()
	f.slowLaunchers = map[string]bool{"pbox": true}
	f.mu.Unlock()
	if got := names(query); !slices.Equal(got, live) {
		t.Fatalf("the main chat's menu during a shell timeout lists %v, want %v", got, live)
	}
	if f.agents != 0 {
		t.Fatal("listing started something")
	}
}

// Where the node does not answer for the engine host (an older node, or Paseo away), the start goes on as before: the
// computer's list holds it, and the engine itself refuses what it cannot run.
func TestPaseoListUnansweredKeepsTheOldRule(t *testing.T) {
	s, f := paseoFitHub(t)
	f.hostLaunchers = nil
	params, err := s.AgentStartParams(context.Background(), AgentStartParams{MachineID: "pbox", Params: map[string]any{"cwd": "/home/me/code", "launcher": "krcc"}})
	if err != nil || params["launcher"] != "krcc" {
		t.Fatalf("%v %v", params, err)
	}
	// The engine's own refusal of a launcher it has no provider of the kind of is the request's, not a broken launcher.
	refused := &rpc.Error{Code: proto.CodeLauncherKindMissing, Message: "Paseo has no provider traex"}
	if !models.StartRefused(refused) {
		t.Fatal("a launcher_kind_missing refusal would count against the launcher's health")
	}
	if !errors.As(error(refused), new(*rpc.Error)) {
		t.Fatal("not an rpc error")
	}
}

func TestFitRequiredPoolLauncher(t *testing.T) {
	s, f, _ := modelService(t)
	f.sessions["box"] = nil
	f.devices = []Device{{ID: "box", Name: "Box", Online: true, Engine: proto.EnginePaseo}}
	f.hostLaunchers = map[string][]proto.Launcher{"box": {{Name: "codex-cpa", Agent: "codex", Source: "paseo"}}}
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.codex"})
	start := func(params map[string]any) (map[string]any, error) {
		return s.AgentStartParams(t.Context(), AgentStartParams{MachineID: "box", Params: params, Lang: "en"})
	}
	if p, err := start(map[string]any{"launcher": "codex", "require_launcher": true}); err == nil || !containsAll(err.Error(), "codex", "Box") {
		t.Errorf("missing required launcher: params %v, err %v", p, err)
	}
	if p, err := start(map[string]any{"launcher": "codex"}); err != nil || p["launcher"] != "codex-cpa" {
		t.Errorf("ordinary start: params %v, err %v", p, err)
	}
	if p, err := start(map[string]any{"launcher": "codex-cpa", "require_launcher": true}); err != nil || p["launcher"] != "codex-cpa" {
		t.Errorf("available required launcher: params %v, err %v", p, err)
	}
	// A default that is missing from a terminal host must also respect the exact-launcher flag.
	f.launcherList = []proto.Launcher{{Name: "other", Source: "zshrc"}}
	params := map[string]any{"launcher": "missing", "require_launcher": true}
	if _, _, err := s.models().FitLauncher(t.Context(), Device{ID: "box"}, models.StartPick{}, params); err == nil || params["launcher"] != "missing" {
		t.Errorf("required terminal launcher: params %v, err %v", params, err)
	}
}

// A task from a pool holds the pool's launcher as a pool start over HTTP does: no provider of the same kind runs in
// its place (#18442).
func TestFitTaskLauncherKeepsThePoolsLauncher(t *testing.T) {
	s, f, _ := modelService(t)
	f.sessions["box"] = nil
	f.devices = []Device{{ID: "box", Name: "Box", Online: true, Engine: proto.EnginePaseo}}
	f.hostLaunchers = map[string][]proto.Launcher{"box": {{Name: "codex-cpa", Agent: "codex", Source: "paseo"}}}
	m := f.devices[0]
	fromPool := map[string]any{"launcher": "codex"}
	if _, err := s.fitTaskLauncher(t.Context(), &PlanTask{Pool: "coding"}, m, models.StartPick{}, fromPool); err == nil || fromPool["launcher"] != "codex" {
		t.Errorf("pool task: params %v, err %v", fromPool, err)
	}
	plain := map[string]any{"launcher": "codex"}
	if _, err := s.fitTaskLauncher(t.Context(), &PlanTask{}, m, models.StartPick{}, plain); err != nil || plain["launcher"] != "codex-cpa" {
		t.Errorf("task without a pool: params %v, err %v", plain, err)
	}
}
