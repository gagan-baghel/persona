package permconfirm_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	placementrank "github.com/nwverse/persona/server/internal/assistant/placement"
	"github.com/nwverse/persona/server/internal/assistant/task/permconfirm"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSupportsConfirmedMode(t *testing.T) {
	for _, tc := range []struct {
		agent, host, source string
		autoAccept          bool
		mode                string
		want                bool
	}{
		{"agy", "", "zshrc", false, "auto", false},
		{"codex", "", "zshrc", false, "auto", false},
		{"claude", proto.EnginePaseo, "zshrc", false, "auto", false},
		{"claude", "", "zshrc", false, "auto", true},
		{"claude", "", "zshrc", true, "auto", false},
		{"codex", "", "zshrc", false, proto.ModeBypass, true},
		{"agy", proto.HostAgy, "zshrc", false, proto.ModeBypass, true},
		// A resolved launch names the Antigravity companion "companion" (launchadapt), with its own launcher (source agy).
		{"agy", "companion", "agy", false, proto.ModeBypass, true},
		{"agy", "companion", "agy", false, proto.ModeDefault, false},
		{"agy", "companion", "agy", false, "auto", false},
		{"agy", proto.EngineHerdr, "agy", false, proto.ModeBypass, false},
	} {
		launch := assistantwire.ResolvedLaunchWire{LegacyLauncher: tc.agent, Host: tc.host}
		fit := models.StartAgent{Agent: tc.agent, Snapshot: tc.agent, Source: tc.source, AutoAccept: tc.autoAccept}
		if got := permconfirm.SupportsConfirmedMode("", launch, fit, tc.mode); got != tc.want {
			t.Fatalf("SupportsConfirmedMode(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// A plan task for the Antigravity companion with Full access can start: the preview offers bypass and reports no
// reason, as for any launch the policy supports.
func TestEvaluateResolvedPermissionAntigravityCompanionFullAccess(t *testing.T) {
	r := assistantwire.ResolvedLaunchWire{Runtime: "agy", Host: "companion", LegacyMode: proto.ModeBypass}
	fit := models.StartAgent{Agent: "agy", Snapshot: "agy", Source: "agy"}
	var p assistantwire.TaskPermissionPreview
	permconfirm.EvaluateResolvedPermission(&p, "box", "", r, fit, false, false, proto.ModeBypass, "", "", "", "", "", nil,
		func() string { return "" }, func() bool { return false })
	if p.Reason != "" || p.Effective != proto.ModeBypass || len(p.AllowedModes) != 1 || p.AllowedModes[0] != proto.ModeBypass {
		t.Fatalf("companion Full access preview = %+v, want effective %q with only it allowed and no reason", p, proto.ModeBypass)
	}
}

func TestValidateExecutionGrantAndStart(t *testing.T) {
	grant := db.TodoDecisionRow{
		ID:                 "dec_1",
		ExecutionMode:      proto.ModeDefault,
		ExecutionWorkspace: "/code/app",
		ExecutionRole:      "dev",
		ExecutionAgent:     "claude",
		ExecutionLauncher:  "claude",
		ExecutionHost:      "herdr",
	}
	if err := permconfirm.ValidateExecutionGrant(grant, "claude", "herdr", "different", "/code/app", "/code/app", true, true, "", "", false, false, ""); !errors.Is(err, permconfirm.ErrExecutionPermissionChanged) {
		t.Fatalf("changed role accepted: %v", err)
	}
	if err := permconfirm.ValidateExecutionGrant(grant, "claude", "herdr", "dev", "/code/app", "/code/app", true, true, proto.ModeDefault, "", false, false, ""); err != nil {
		t.Fatalf("matching grant refused: %v", err)
	}
	launch := assistantwire.ResolvedLaunchWire{Preset: "dev", LegacyLauncher: "claude", Host: "herdr", LegacyMode: proto.ModeDefault}
	fit := models.StartAgent{Agent: "claude", Snapshot: "claude", Source: "zshrc"}
	if err := permconfirm.ValidateExecutionStart(false, proto.ModeDefault, "box", "herdr", "box", "dec_1", launch, fit, grant, true); err != nil {
		t.Fatalf("matching execution start refused: %v", err)
	}
	if err := permconfirm.ValidateExecutionStart(false, proto.ModeBypass, "box", "herdr", "box", "dec_1", launch, fit, grant, true); !errors.Is(err, permconfirm.ErrExecutionPermissionChanged) {
		t.Fatalf("mismatched mode accepted: %v", err)
	}
}

func TestValidateTaskPermissionStart(t *testing.T) {
	r := assistantwire.ResolvedLaunchWire{Preset: "dev", LegacyLauncher: "claude", LegacyMode: proto.ModeBypass}
	fit := models.StartAgent{Agent: "claude", Snapshot: "claude", Source: "zshrc"}
	p := assistantwire.TaskPermissionPreview{Effective: proto.ModeBypass, AllowedModes: []string{proto.ModeBypass}, Workspace: "/code/app", Revision: "v1"}
	permconfirm.FillTarget(&p, "box", "", r, fit)
	if err := permconfirm.ValidateTaskPermissionStart(&p, false, proto.ModeBypass, "box", "", "/code/app", "", r, fit); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*assistantwire.ResolvedLaunchWire){
		func(r *assistantwire.ResolvedLaunchWire) { r.LegacyMode = proto.ModeDefault },
		func(r *assistantwire.ResolvedLaunchWire) { r.Preset = "different" },
		func(r *assistantwire.ResolvedLaunchWire) { r.Host = proto.EnginePaseo },
	} {
		other := r
		change(&other)
		if err := permconfirm.ValidateTaskPermissionStart(&p, false, proto.ModeBypass, "box", "", "/code/app", "", other, fit); !errors.Is(err, permconfirm.ErrExecutionPermissionChanged) {
			t.Fatalf("drift accepted: %+v", other)
		}
	}
}

func TestBuildExecutionOfferAndBlockDependents(t *testing.T) {
	preview := assistantwire.TaskPermissionPreview{
		Effective: proto.ModeBypass, Source: "agent", RoleLabel: "Dev", RoleHandle: "dev",
		Machine: "box", Launcher: "claude", Agent: "claude", Workspace: "/code/app",
		AllowedModes: []string{proto.ModeDefault, proto.ModeBypass}, Revision: "rev1",
	}
	offer := permconfirm.BuildExecutionOffer(preview, "sess1", time.Unix(100, 0).UTC(), "scope1")
	if offer.RoleLabel != "Dev" || offer.RoleHandle != "dev" || offer.Revision == "" {
		t.Fatalf("unexpected offer: %+v", offer)
	}

	previews := []assistantwire.TaskPermissionPreview{
		{Revision: "a"},
		{Revision: "b"},
		{Revision: "c", Reason: "readonly"},
		{},
	}
	afters := [][]string{{}, {"todo_c"}, {}, {}}
	partOfs := []string{"todo_b", "", "", ""}
	reserved := []string{"todo_a", "todo_b", "todo_c", ""}
	reuse := []string{"", "", "", ""}
	ready, blocked := permconfirm.BlockDependents(previews, afters, partOfs, reserved, reuse)
	if ready != 0 || blocked != 3 || previews[0].Reason != "blocked_dependency" || previews[1].Reason != "blocked_dependency" {
		t.Fatalf("ready=%d blocked=%d previews=%+v", ready, blocked, previews)
	}
}

func TestHandleStartGuards(t *testing.T) {
	lang := func(*http.Request) i18n.Lang { return i18n.Lang("en") }
	owner := func(ctx context.Context) context.Context { return ctx }
	writeErr := func(w http.ResponseWriter, _ *http.Request, err error) {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}

	// Read-only role -> 403
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/start", strings.NewReader(`{}`))
	permconfirm.HandleStart[struct{}](w, r, true, func(*http.Request) bool { return false }, owner, lang, nil, writeErr)
	if w.Code != http.StatusForbidden {
		t.Fatalf("readonly = %d, want 403", w.Code)
	}

	// Missing preview on reviewed start -> 409 permission_preview_required
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodPost, "/start", strings.NewReader(`{}`))
	permconfirm.HandleStart[struct{}](w, r, true, func(*http.Request) bool { return true }, owner, lang, nil, writeErr)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "permission_preview_required") {
		t.Fatalf("missing preview = %d %s", w.Code, w.Body.String())
	}

	// Conflict review -> 409 permission_preview_changed with counts
	w = httptest.NewRecorder()
	body, _ := json.Marshal(map[string]any{"permissions": []assistantwire.TaskPermissionPreview{{Revision: "old"}}})
	r = httptest.NewRequest(http.MethodPost, "/start", strings.NewReader(string(body)))
	permconfirm.HandleStart[struct{}](w, r, true, func(*http.Request) bool { return true }, owner, lang,
		func(context.Context, string, []struct{}, bool, []int, []int, []assistantwire.TaskPermissionPreview, bool) (any, error) {
			return nil, permconfirm.CheckConfirmedReview(
				[]assistantwire.TaskPermissionPreview{{Revision: "old"}},
				[]assistantwire.TaskPermissionPreview{{Revision: "new", Reason: "unsupported"}},
				0, 1, false,
			)
		}, writeErr)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "permission_preview_changed") || !strings.Contains(w.Body.String(), `"blocked_count":1`) {
		t.Fatalf("conflict = %d %s", w.Code, w.Body.String())
	}
}

func TestContinuationHelpersAndRetrySave(t *testing.T) {
	linked := time.Unix(100, 0).UTC()
	asked := linked.Add(10 * time.Second)
	decided := asked.Add(5 * time.Second)
	scopeAt := decided.Add(5 * time.Second)
	rows := []db.TodoDecisionRow{{
		ID: "dec1", TodoID: "t1", GrantsExecute: true, Source: db.DecisionCard,
		SourceMachine: "box", SourceSession: "s1", SourceMessage: "ask:decision:" + asked.Format(time.RFC3339Nano),
		CreatedAt: decided, ExecutionMode: proto.ModeDefault,
	}}
	if got, ok := permconfirm.FindContinuationDecision(rows, "t1", "dec1", "box", "s1", "ask:decision:", linked, scopeAt); !ok || got.ID != "dec1" {
		t.Fatalf("FindContinuationDecision = %+v, %v", got, ok)
	}
	if !permconfirm.ContinuationPermissionAllowed("plan", proto.ModeDefault, true, false, false, "box", "box", true, rows[0]) {
		t.Fatal("approved continuation refused")
	}
	if permconfirm.ContinuationPermissionAllowed("plan", proto.ModeBypass, true, false, false, "box", "box", true, rows[0]) {
		t.Fatal("escalated continuation allowed")
	}
	attempts := 0
	saved, err := permconfirm.RetrySavePlan(3, func() (bool, error) {
		attempts++
		return attempts == 2, nil
	})
	if err != nil || !saved || attempts != 2 {
		t.Fatalf("RetrySavePlan = %v %v %d", saved, err, attempts)
	}
}

func TestApplyPlanEditFieldsClearsRepoOnAuto(t *testing.T) {
	machine, policy, title, prompt, cwd := "box", "", "Fix", "Run", "/repo"
	launcher, model, tier, effort, speed, permission := "", "", "", "", "", ""
	forceMachine, forceReason, repo := true, "pin", "github.com/org/repo"
	var callerPerm *string
	inferredCleared := false

	// Switching to auto clears ForceMachine, ForceReason, Repo, and inferred workspace.
	loc := placementrank.NewWorkspaceLocality(false, false, false, "existing", true, false)
	if err := permconfirm.ApplyPlanEditFields(
		&machine, &policy, "auto", "", loc,
		&title, &prompt, &cwd, &launcher, &model, &tier, &effort, &speed, &permission,
		"", "", "", "", "", "", "", "", "",
		&callerPerm, &forceMachine, &forceReason, &repo, false, "",
		func() {}, func() {}, func() { inferredCleared = true }, func() {}, func() {},
	); err != nil {
		t.Fatalf("ApplyPlanEditFields(auto): %v", err)
	}
	if repo != "" || forceMachine || forceReason != "" || machine != "" || !inferredCleared {
		t.Fatalf("after auto: machine=%q repo=%q force=%v reason=%q inferredCleared=%v", machine, repo, forceMachine, forceReason, inferredCleared)
	}

	// Keeping a pinned machine preserves Repo.
	machine, repo = "box", "github.com/org/repo"
	if err := permconfirm.ApplyPlanEditFields(
		&machine, &policy, "box", "", placementrank.WorkspaceLocality{},
		&title, &prompt, &cwd, &launcher, &model, &tier, &effort, &speed, &permission,
		"", "", "", "", "", "", "", "", "",
		&callerPerm, &forceMachine, &forceReason, &repo, false, "",
		func() {}, func() {}, func() {}, func() {}, func() {},
	); err != nil {
		t.Fatalf("ApplyPlanEditFields(pinned): %v", err)
	}
	if repo != "github.com/org/repo" {
		t.Fatalf("pinned edit cleared repo: %q", repo)
	}
}
