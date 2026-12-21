package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/cardpolicy"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func (h *guidedPgHub) Broadcast(_ context.Context, b assistant.Broadcast) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.broadcasts = append(h.broadcasts, slices.Clone(b.Message))
}

func histRepo(cwd, root, common string) proto.RepositoryIdentity {
	return proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: true, Cwd: cwd, Root: root, CommonDir: common}
}

func histNonRepo(cwd string) proto.RepositoryIdentity {
	return proto.RepositoryIdentity{Version: 1, PathResolved: true, NonRepoVerified: true, Cwd: cwd}
}

func histOpenPlans(t *testing.T, database *db.DB, conv string) []db.TaskPlanRow {
	t.Helper()
	all, err := database.TaskPlans(t.Context(), conv)
	if err != nil {
		t.Fatal(err)
	}
	var out []db.TaskPlanRow
	for _, p := range all {
		if p.State == "open" {
			out = append(out, p)
		}
	}
	return out
}

func histStanding(t *testing.T, st *guidedPgStore) (assistant.StandingAuthorizations, string) {
	t.Helper()
	var cur assistant.StandingAuthorizations
	if _, err := st.Store.Setting(t.Context(), "assistant.standing_authorizations", &cur); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cur.RevokedScopes)
	return cur, string(raw)
}

func histGrant(id, dir string) assistant.StandingAuthorization {
	return assistant.StandingAuthorization{ID: id, MachineID: "box", Directory: dir, Actions: []string{"merge"}, Conditions: []string{}, Quote: "q", Source: "Main", Reversible: true}
}

func histPlan(t *testing.T, s *assistant.Service, title, cwd string) (cardless, held bool, text string) {
	t.Helper()
	res, text := callTaskPlan(t, s, "chat-1", map[string]any{"title": title, "prompt": "Edit", "machine": "box", "cwd": cwd})
	if res.IsError {
		t.Fatalf("task_plan %s: %s", title, text)
	}
	return strings.Contains(text, "without asking"), strings.Contains(text, "needs the user's Start"), text
}

// A nested independent repository or a git submodule inside a revoked directory stays held after the
// revocation history is compacted, and so does every path under an entry an older hub wrote as overflowed.
func TestGuidedNestedRepoInsideRevokedDirAfterCompactionPostgres(t *testing.T) {
	long := "/real/" + strings.Repeat("L", 220) + "/app"
	nested, sub := long+"/nested", long+"/modules/sub"
	for _, mode := range []string{"control_no_overflow", "compacted_nested_repo", "compacted_submodule", "legacy_overflowed_entry"} {
		t.Run(mode, func(t *testing.T) {
			st, _ := openGuidedPgStore(t)
			hub := newGuidedPgHub()
			hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
				switch {
				case cwd == "/code/app" || cwd == long:
					return histRepo(long, long, long+"/.git"), nil
				case cwd == nested:
					return histRepo(nested, nested, nested+"/.git"), nil
				case cwd == sub:
					return histRepo(sub, sub, long+"/.git/modules/sub"), nil
				case strings.HasPrefix(cwd, "/fill/"):
					return histNonRepo(cwd), nil
				}
				return histRepo(cwd, cwd, cwd+"/.git"), nil
			}
			s := newGuidedPgService(t, st, hub)
			target := nested
			if mode == "compacted_submodule" {
				target = sub
			}
			if mode == "legacy_overflowed_entry" {
				legacy := `[{"machine_id":"box","directory":"/code/app","common_dir_hash":"` + histCommonDirHash(t, long+"/.git") + `","is_repo":true,"has_identity":true,"overflowed":true}]`
				if err := st.PutSetting(t.Context(), "assistant.standing_authorizations", map[string]any{"revision": 1, "authorizations": []any{}, "revoked_scopes": json.RawMessage(legacy)}); err != nil {
					t.Fatal(err)
				}
				if _, held, text := histPlan(t, s, "Nested", target); !held {
					t.Fatalf("SECURITY: nested repo under a base-written overflowed entry started without a card: %.200s", text)
				}
				return
			}
			var fillers []cardpolicy.RevokedScope
			if mode != "control_no_overflow" {
				idA := histRepo(long, long, long+"/.git")
				app, _ := cardpolicy.NewRevokedScope("box", "/code/app", &idA)
				filler := func(i, pad int) cardpolicy.RevokedScope {
					dir := fmt.Sprintf("/fill/%02d-%s", i, strings.Repeat("f", pad))
					id := histNonRepo(dir)
					f, _ := cardpolicy.NewRevokedScope("box", dir, &id)
					return f
				}
				size := func(extra ...cardpolicy.RevokedScope) int {
					raw, _ := json.Marshal(append(slices.Clone(fillers), extra...))
					return len(raw)
				}
				for i := 0; size(filler(i, 120), app) <= cardpolicy.MaxRevokedScopesBytes; i++ {
					fillers = append(fillers, filler(i, 120))
				}
				// Land fillers+app just over the byte cap (by less than the app entry's physical path), so
				// compacting that one entry is enough.
				last := len(fillers) - 1
				for pad := 120; size(app) <= cardpolicy.MaxRevokedScopesBytes; pad++ {
					fillers[last] = filler(last, pad)
				}
				if over := size(app) - cardpolicy.MaxRevokedScopesBytes; over > 100 || size() > cardpolicy.MaxRevokedScopesBytes {
					t.Fatalf("could not land just over the cap (over by %d)", over)
				}
			}
			if err := st.PutSetting(t.Context(), "assistant.standing_authorizations", assistant.StandingAuthorizations{
				Revision: 1, Authorizations: []assistant.StandingAuthorization{histGrant("sa_app", "/code/app")}, RevokedScopes: fillers,
			}); err != nil {
				t.Fatal(err)
			}
			if w := deleteStandingHTTP(t, s, "sa_app"); w.Code != http.StatusOK {
				t.Fatalf("DELETE sa_app = %d %s", w.Code, w.Body)
			}
			_, raw := histStanding(t, st)
			if mode != "control_no_overflow" && (strings.Contains(raw, `"resolved_cwd":"`+long+`"`) || strings.Contains(raw, "machine_fallback") || len(raw) > cardpolicy.MaxRevokedScopesBytes) {
				t.Fatalf("setup did not compact the app entry within the cap: bytes=%d", len(raw))
			}
			if _, held, text := histPlan(t, s, "Revoked alias", "/code/app"); !held {
				t.Fatalf("revoked alias must hold: %.200s", text)
			}
			if cardless, _, text := histPlan(t, s, "Unrelated", "/other/repo"); !cardless {
				t.Fatalf("unrelated repository should stay cardless: %.200s", text)
			}
			if _, held, text := histPlan(t, s, "Nested", target); !held {
				t.Fatalf("SECURITY: %s inside the revoked directory started without a card (starts=%d): %.200s", mode, len(hub.starts()), text)
			}
		})
	}
}

func histCommonDirHash(t *testing.T, commonDir string) string {
	t.Helper()
	id := histRepo(commonDir, commonDir, commonDir)
	sc, _ := cardpolicy.NewRevokedScope("box", "/x/y", &id)
	raw, _ := json.Marshal(sc)
	var w struct {
		Hash string `json:"common_dir_hash"`
	}
	_ = json.Unmarshal(raw, &w)
	return w.Hash
}

// A revocation absorbed by a machine-fallback marker changes the marker's key, so a Start card confirmed
// before it holds again, for a readable directory and for an unreadable one confirmed by its ut_ key.
func TestGuidedFallbackMarkerResealsOnLaterRevocationPostgres(t *testing.T) {
	for _, mode := range []string{"control_identityless_entry", "machine_fallback_marker", "machine_fallback_unreadable_target"} {
		t.Run(mode, func(t *testing.T) {
			st, database := openGuidedPgStore(t)
			hub := newGuidedPgHub()
			hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
				if mode == "machine_fallback_unreadable_target" && cwd == "/code/x" {
					return proto.RepositoryIdentity{}, fmt.Errorf("fatal: detected dubious ownership in repository at '%s'", cwd)
				}
				return histRepo(cwd, cwd, cwd+"/.git"), nil
			}
			hub.workspaceResFn = func(machine, p string) (proto.Workspace, error) {
				return proto.Workspace{ID: p, Cwd: p, Available: true}, nil
			}
			s := newGuidedPgService(t, st, hub)
			seed := `[{"machine_id":"box","directory":"/code/old"}]`
			if mode != "control_identityless_entry" {
				seed = `[{"machine_id":"box","directory":"*","overflowed":true,"machine_fallback":true}]`
			}
			if err := st.PutSetting(t.Context(), "assistant.standing_authorizations", map[string]any{"revision": 1, "authorizations": []assistant.StandingAuthorization{histGrant("sa_x", "/code/x")}, "revoked_scopes": json.RawMessage(seed)}); err != nil {
				t.Fatal(err)
			}
			if _, held, text := histPlan(t, s, "X", "/code/x"); !held {
				t.Fatalf("expected a card while the history cannot prove /code/x disjoint: %.200s", text)
			}
			var keyed *db.TaskPlanRow
			for round := 0; round < 3 && keyed == nil; round++ {
				open := histOpenPlans(t, database, "chat-1")
				for i := range open {
					var pts []assistant.PlanTask
					if json.Unmarshal(open[i].Tasks, &pts) == nil && len(pts) == 1 && len(pts[0].StandingConfirmedScopes) > 0 {
						keyed = &open[i]
					}
				}
				if keyed != nil || len(open) != 1 {
					break
				}
				prev := open[0].ID
				if rec := startPlanHTTP(t, s, prev); rec.Code != http.StatusOK {
					t.Fatalf("owner Start = %d %s", rec.Code, rec.Body)
				}
				pollGuidedUntil(5*time.Second, func() bool {
					o := histOpenPlans(t, database, "chat-1")
					return len(hub.starts()) > 0 || (len(o) == 1 && o[0].ID != prev)
				})
				if len(hub.starts()) > 0 {
					t.Fatal("launched before /code/x was revoked (setup)")
				}
			}
			if keyed == nil {
				t.Fatal("no open card with confirmed keys")
			}
			if w := deleteStandingHTTP(t, s, "sa_x"); w.Code != http.StatusOK {
				t.Fatalf("DELETE sa_x = %d %s", w.Code, w.Body)
			}
			if rec := startPlanHTTP(t, s, keyed.ID); rec.Code != http.StatusOK {
				t.Fatalf("owner Start on keyed card = %d %s", rec.Code, rec.Body)
			}
			if !pollGuidedUntil(5*time.Second, func() bool {
				o := histOpenPlans(t, database, "chat-1")
				return len(hub.starts()) > 0 || (len(o) == 1 && o[0].ID != keyed.ID)
			}) || len(hub.starts()) != 0 {
				_, raw := histStanding(t, st)
				t.Fatalf("SECURITY: a card confirmed before /code/x was revoked launched into it (starts=%d, history %s)", len(hub.starts()), raw)
			}
		})
	}
}

// A history written by the base code (a retargeted grant stored as two entries, 80 entries for 40 grants)
// is merged by the first update after upgrade, even one for another machine, instead of collapsing the
// machine into a fallback marker; both targets stay held and unrelated directories stay cardless.
func TestGuidedUpgradeBaseTwoSlotHistoryPostgres(t *testing.T) {
	st, _ := openGuidedPgStore(t)
	hub := newGuidedPgHub()
	hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		if strings.HasPrefix(cwd, "/wt/") {
			return histRepo(cwd, cwd, "/real/"+strings.TrimPrefix(cwd, "/wt/")+"/.git"), nil
		}
		return histRepo(cwd, cwd, cwd+"/.git"), nil
	}
	s := newGuidedPgService(t, st, hub)
	var entries []string
	for i := range 40 {
		for _, target := range []string{"a", "b"} {
			p := fmt.Sprintf("/real/%s%02d", target, i)
			entries = append(entries, fmt.Sprintf(`{"machine_id":"box","directory":"/code/%02d","resolved_cwd":%q,"common_dir_hash":%q,"is_repo":true,"has_identity":true}`, i, p, histCommonDirHash(t, p+"/.git")))
		}
	}
	other := assistant.StandingAuthorization{ID: "sa_other", MachineID: "box2", Directory: "/code/other", Actions: []string{"merge"}, Conditions: []string{}, Quote: "q", Source: "Main", Reversible: true}
	if err := st.PutSetting(t.Context(), "assistant.standing_authorizations", map[string]any{"revision": 1, "authorizations": []assistant.StandingAuthorization{other}, "revoked_scopes": json.RawMessage("[" + strings.Join(entries, ",") + "]")}); err != nil {
		t.Fatal(err)
	}
	if w := deleteStandingHTTP(t, s, "sa_other"); w.Code != http.StatusOK {
		t.Fatalf("DELETE sa_other = %d %s", w.Code, w.Body)
	}
	after, raw := histStanding(t, st)
	if strings.Contains(raw, "machine_fallback") || len(after.RevokedScopes) != 41 || len(raw) > cardpolicy.MaxRevokedScopesBytes {
		t.Fatalf("upgrade collapsed box or kept both slots: count=%d bytes=%d fallback=%v", len(after.RevokedScopes), len(raw), strings.Contains(raw, "machine_fallback"))
	}
	for _, dir := range []string{"/code/05", "/wt/a06", "/wt/b07"} {
		if _, held, text := histPlan(t, s, "Held "+dir, dir); !held {
			t.Fatalf("%s after upgrade should hold: %.200s", dir, text)
		}
	}
	if cardless, _, text := histPlan(t, s, "Unrelated", "/code/unrelated"); !cardless {
		t.Fatalf("OWNER-STUCK: unrelated directory on box needs a card after an unrelated update: %.200s", text)
	}
}

// Online non-repository grants retargeted to long paths and then revoked compact without a machine
// fallback: an unrelated directory stays cardless while each moved target stays held.
func TestGuidedRetargetedNonRepoGrantsCompactWithoutFallbackPostgres(t *testing.T) {
	st, _ := openGuidedPgStore(t)
	hub := newGuidedPgHub()
	var moved atomic.Bool
	longDir := "/moved/" + strings.Repeat("m", 300)
	hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		if strings.HasPrefix(cwd, "/code/") && len(cwd) == len("/code/00") {
			if moved.Load() {
				return histNonRepo(longDir + "/" + strings.TrimPrefix(cwd, "/code/")), nil
			}
			return histNonRepo(cwd), nil
		}
		if strings.HasPrefix(cwd, longDir) {
			return histNonRepo(cwd), nil
		}
		return histRepo(cwd, cwd, cwd+"/.git"), nil
	}
	s := newGuidedPgService(t, st, hub)
	grants := make([]map[string]any, 0, 40)
	for i := range 40 {
		grants = append(grants, map[string]any{"machine_id": "box", "directory": fmt.Sprintf("/code/%02d", i), "actions": []string{"merge"}, "conditions": []string{}, "quote": "Merge", "source": "Main", "reversible": true})
	}
	args, _ := json.Marshal(map[string]any{"action": "set", "key": "assistant.standing_authorizations", "value": map[string]any{"revision": 0, "authorizations": grants}})
	if res, _, saw := runToolWithCardAllow(t, s, hub.fleetTestHub, assistant.ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "main-1", Arguments: args}); res.IsError || !saw {
		t.Fatalf("approve 40 online non-repo grants: saw=%v text=%s", saw, toolText(res))
	}
	moved.Store(true)
	cur, _ := histStanding(t, st)
	for _, g := range cur.Authorizations {
		if w := deleteStandingHTTP(t, s, g.ID); w.Code != http.StatusOK {
			t.Fatalf("DELETE %s = %d %s", g.ID, w.Code, w.Body)
		}
	}
	after, raw := histStanding(t, st)
	if strings.Contains(raw, "machine_fallback") || len(after.RevokedScopes) != 40 || len(raw) > cardpolicy.MaxRevokedScopesBytes {
		t.Fatalf("retargeted non-repo revocations: count=%d bytes=%d fallback=%v", len(after.RevokedScopes), len(raw), strings.Contains(raw, "machine_fallback"))
	}
	if cardless, _, text := histPlan(t, s, "Unrelated", "/code/unrelated"); !cardless {
		t.Fatalf("OWNER-STUCK: unrelated directory needs a card after retargeted revocations: %.200s", text)
	}
	if _, held, text := histPlan(t, s, "Moved", longDir+"/07/sub"); !held {
		t.Fatalf("path inside a moved revoked target should hold: %.200s", text)
	}
}

// Selectively removing one target of a retargeted revocation removes only that target: the card names it
// and the other target stays held.
func TestGuidedSelectiveRemovalOfOneRetargetedTargetPostgres(t *testing.T) {
	st, _ := openGuidedPgStore(t)
	hub := newGuidedPgHub()
	hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		switch {
		case cwd == "/code/app":
			return histRepo("/real/B", "/real/B", "/real/B/.git"), nil
		case strings.HasPrefix(cwd, "/wt/"):
			return histRepo(cwd, cwd, "/real/"+strings.TrimPrefix(cwd, "/wt/")+"/.git"), nil
		}
		return histRepo(cwd, cwd, cwd+"/.git"), nil
	}
	s := newGuidedPgService(t, st, hub)
	grant := histGrant("sa_app", "/code/app")
	grant.Identity = new(histRepo("/real/A", "/real/A", "/real/A/.git"))
	seedStandingRow(t, st, 1, grant)
	if w := deleteStandingHTTP(t, s, "sa_app"); w.Code != http.StatusOK {
		t.Fatalf("DELETE sa_app = %d %s", w.Code, w.Body)
	}
	cur, raw := histStanding(t, st)
	if len(cur.RevokedScopes) != 1 {
		t.Fatalf("retargeted revocation should be one entry: %s", raw)
	}
	args, _ := json.Marshal(map[string]any{"action": "set", "key": "assistant.standing_authorizations", "value": map[string]any{
		"revision": cur.Revision, "authorizations": []any{},
		"remove_revoked_scopes": []map[string]any{{"machine_id": "box", "directory": "/code/app", "resolved_cwd": "/real/B"}},
	}})
	res, card, saw := runToolWithCardAllow(t, s, hub.fleetTestHub, assistant.ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "main-1", Arguments: args})
	cardRaw, _ := json.Marshal(card)
	if res.IsError || !saw || !strings.Contains(string(cardRaw), "/real/B") {
		t.Fatalf("selective removal card should name /real/B: saw=%v text=%s card=%.400s", saw, toolText(res), cardRaw)
	}
	if after, raw := histStanding(t, st); len(after.RevokedScopes) != 1 || strings.Contains(raw, "/real/B") {
		t.Fatalf("selective removal of /real/B should keep the /real/A target: %s", raw)
	}
	if _, held, text := histPlan(t, s, "A", "/wt/A"); !held {
		t.Fatalf("worktree of the kept target A should still hold: %.200s", text)
	}
	if cardless, _, text := histPlan(t, s, "B", "/wt/B"); !cardless {
		t.Fatalf("worktree of the removed target B should be cardless: %.200s", text)
	}
}

// A confirmed utw_ key does not cover a fresh engine checkout that lands inside a revoked directory: the
// attempt holds with a new card that names that revocation's key, so the owner's next Start confirms it.
func TestGuidedWorktreeCheckoutInsideRevokedDirHoldsPostgres(t *testing.T) {
	st, database := openGuidedPgStore(t)
	hub := newGuidedPgHub()
	var created atomic.Int32
	hub.worktreeStatusFn = func(machine, cwd string) (proto.WorktreeStatus, error) {
		return proto.WorktreeStatus{Path: cwd, Branch: "main"}, nil
	}
	hub.workspaceResFn = func(machine, p string) (proto.Workspace, error) {
		return proto.Workspace{ID: p, Cwd: p, Available: true}, nil
	}
	hub.worktreeCreateFn = func(machine string, params json.RawMessage) (proto.WorktreeCreateResult, error) {
		if created.Add(1) == 1 {
			return proto.WorktreeCreateResult{Path: "/worktrees/tools-1", Branch: "feat/x"}, nil
		}
		return proto.WorktreeCreateResult{Path: "/code/app/.worktrees/tools-2", Branch: "feat/x"}, nil
	}
	hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		if strings.Contains(cwd, "worktrees/tools-") {
			return proto.RepositoryIdentity{}, fmt.Errorf("fatal: detected dubious ownership in repository at '%s'", cwd)
		}
		return histRepo(cwd, cwd, cwd+"/.git"), nil
	}
	s := newGuidedPgService(t, st, hub)
	seedStandingRow(t, st, 1, histGrant("sa_app", "/code/app"))
	if w := deleteStandingHTTP(t, s, "sa_app"); w.Code != http.StatusOK {
		t.Fatalf("DELETE sa_app = %d %s", w.Code, w.Body)
	}
	history, _ := histStanding(t, st)
	if len(history.RevokedScopes) != 1 {
		t.Fatalf("expected one revoked entry, got %d", len(history.RevokedScopes))
	}
	appKey := history.RevokedScopes[0].Key()
	if res, text := callTaskPlan(t, s, "chat-1", map[string]any{"title": "Tools worktree", "prompt": "Edit", "machine": "box", "cwd": "/code/tools", "workspace": map[string]any{"new": map[string]any{"branch": "feat/x"}}}); res.IsError {
		t.Fatalf("task_plan: %s", text)
	}
	if !pollGuidedUntil(5*time.Second, func() bool { return len(histOpenPlans(t, database, "chat-1")) == 1 }) {
		t.Fatal("expected a hold card for the unreadable first checkout")
	}
	first := histOpenPlans(t, database, "chat-1")[0]
	if rec := startPlanHTTP(t, s, first.ID); rec.Code != http.StatusOK {
		t.Fatalf("owner Start = %d %s", rec.Code, rec.Body)
	}
	if !pollGuidedUntil(5*time.Second, func() bool {
		o := histOpenPlans(t, database, "chat-1")
		return len(hub.starts()) > 0 || (len(o) == 1 && o[0].ID != first.ID)
	}) || len(hub.starts()) != 0 {
		t.Fatalf("SECURITY: a checkout inside revoked /code/app launched with only the worktree key confirmed: starts=%+v created=%d", hub.starts(), created.Load())
	}
	second := histOpenPlans(t, database, "chat-1")[0]
	var pts []assistant.PlanTask
	if err := json.Unmarshal(second.Tasks, &pts); err != nil || len(pts) != 1 || !slices.Contains(pts[0].StandingConfirmedScopes, appKey) {
		t.Fatalf("second hold card must carry the /code/app revocation key %s: err=%v keys=%v", appKey, err, pts)
	}
}

// A revocation caught only at automatic admission writes its confirmation keys onto the open card, and the
// broadcast that shows the card carries that written version, not the stale in-memory plan.
func TestGuidedLateAdmissionBroadcastsReloadedCardPostgres(t *testing.T) {
	st, database := openGuidedPgStore(t)
	hub := newGuidedPgHub()
	var flipped atomic.Bool
	hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		if cwd == "/code/flip" && (flipped.Load() || strings.Contains(string(debug.Stack()), "startPlanWithReleaseOptions")) {
			flipped.Store(true)
			return histRepo("/code/app", "/code/app", "/code/app/.git"), nil
		}
		return histRepo(cwd, cwd, cwd+"/.git"), nil
	}
	s := newGuidedPgService(t, st, hub)
	seedStandingRow(t, st, 1, histGrant("sa_app", "/code/app"))
	if w := deleteStandingHTTP(t, s, "sa_app"); w.Code != http.StatusOK {
		t.Fatalf("DELETE sa_app = %d %s", w.Code, w.Body)
	}
	if _, held, text := histPlan(t, s, "Late", "/code/flip"); !held || !flipped.Load() {
		t.Fatalf("expected a card from the admission-time hold (flipped=%v): %.200s", flipped.Load(), text)
	}
	open := histOpenPlans(t, database, "chat-1")
	if len(open) != 1 {
		t.Fatalf("expected one open card, got %d", len(open))
	}
	var stored []assistant.PlanTask
	if err := json.Unmarshal(open[0].Tasks, &stored); err != nil || len(stored) != 1 || len(stored[0].StandingConfirmedScopes) == 0 {
		t.Fatalf("open card lacks written keys: err=%v tasks=%s", err, open[0].Tasks)
	}
	hub.mu.Lock()
	events := slices.Clone(hub.broadcasts)
	hub.mu.Unlock()
	type broadcastPlan struct {
		ID        string               `json:"id"`
		UpdatedAt time.Time            `json:"updated_at"`
		Tasks     []assistant.PlanTask `json:"tasks"`
	}
	var last *broadcastPlan
	for _, raw := range events {
		var ev struct {
			Type string        `json:"type"`
			Plan broadcastPlan `json:"plan"`
		}
		if json.Unmarshal(raw, &ev) == nil && ev.Type == "task_plan" && ev.Plan.ID == open[0].ID {
			last = &ev.Plan
		}
	}
	if last == nil {
		t.Fatal("no task_plan broadcast for the open card")
	}
	if !last.UpdatedAt.Equal(open[0].UpdatedAt) || len(last.Tasks) != 1 || !slices.Equal(last.Tasks[0].StandingConfirmedScopes, stored[0].StandingConfirmedScopes) {
		t.Fatalf("broadcast card is stale: broadcast updated_at=%s keys=%v, stored updated_at=%s keys=%v", last.UpdatedAt, last.Tasks, open[0].UpdatedAt, stored[0].StandingConfirmedScopes)
	}
}

// An unreadable path whose Start card was made before a directory containing it was revoked does not
// launch on that card: the revocation holds it again (under the literal directory or its physical one).
// A card made after the revocation names both keys and starts once without another card.
func TestR2PlainUtKeyPreRevocationBypassOnRevokedSubdirPostgres(t *testing.T) {
	for _, tc := range []struct{ name, targetCwd string }{
		{"control_exact_revoked_dir", "/code/app"},
		{"subdir_inside_revoked_dir", "/code/app/sub"},
		{"physical_subdir_inside_revoked_dir", "/real/app/sub"},
	} {
		for _, cardAfter := range []bool{false, true} {
			name := tc.name
			if cardAfter {
				name += "_card_after_revocation"
			}
			t.Run(name, func(t *testing.T) { plainUtKeyAcrossRevocation(t, tc.targetCwd, cardAfter) })
		}
	}
}

func plainUtKeyAcrossRevocation(t *testing.T, targetCwd string, cardAfter bool) {
	st, database := openGuidedPgStore(t)
	hub := newGuidedPgHub()
	hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		switch cwd {
		case targetCwd:
			return proto.RepositoryIdentity{}, fmt.Errorf("fatal: detected dubious ownership in repository at '%s'", cwd)
		case "/code/app", "/real/app":
			return histRepo("/real/app", "/real/app", "/real/app/.git"), nil
		}
		return histRepo(cwd, cwd, cwd+"/.git"), nil
	}
	hub.workspaceResFn = func(machine, p string) (proto.Workspace, error) {
		return proto.Workspace{ID: p, Cwd: p, Available: true}, nil
	}
	s := newGuidedPgService(t, st, hub)
	oldID, appID := histRepo("/code/old", "/code/old", "/code/old/.git"), histRepo("/real/app", "/real/app", "/real/app/.git")
	oldScope, _ := cardpolicy.NewRevokedScope("box", "/code/old", &oldID)
	grant := histGrant("sa_app", "/code/app")
	grant.Identity = &appID
	if err := st.PutSetting(t.Context(), "assistant.standing_authorizations", assistant.StandingAuthorizations{
		Revision: 1, Authorizations: []assistant.StandingAuthorization{grant}, RevokedScopes: []cardpolicy.RevokedScope{oldScope},
	}); err != nil {
		t.Fatal(err)
	}
	revoke := func() string {
		t.Helper()
		if w := deleteStandingHTTP(t, s, "sa_app"); w.Code != http.StatusOK {
			t.Fatalf("DELETE sa_app = %d %s", w.Code, w.Body)
		}
		history, _ := histStanding(t, st)
		for _, sc := range history.RevokedScopes {
			if sc.Label() == "box:/code/app (/real/app)" {
				return sc.Key()
			}
		}
		t.Fatalf("no /code/app revocation in %d entries", len(history.RevokedScopes))
		return ""
	}
	cardKeys := func(p db.TaskPlanRow) []string {
		t.Helper()
		var pts []assistant.PlanTask
		if err := json.Unmarshal(p.Tasks, &pts); err != nil || len(pts) != 1 {
			t.Fatalf("card tasks: err=%v tasks=%s", err, p.Tasks)
		}
		return pts[0].StandingConfirmedScopes
	}
	var appKey string
	if cardAfter {
		appKey = revoke()
	}
	if _, held, text := histPlan(t, s, "Unreadable target", targetCwd); !held {
		t.Fatalf("expected a Start card for the unreadable target: %.200s", text)
	}
	open := histOpenPlans(t, database, "chat-1")
	if len(open) != 1 || !slices.Contains(cardKeys(open[0]), cardpolicy.UnverifiedTargetKey("box", targetCwd)) {
		t.Fatalf("expected one card with the unreadable path's key, got %d", len(open))
	}
	if !cardAfter {
		appKey = revoke()
	} else if !slices.Contains(cardKeys(open[0]), appKey) {
		t.Fatalf("a card made after the revocation must name it: keys=%v", cardKeys(open[0]))
	}
	if rec := startPlanHTTP(t, s, open[0].ID); rec.Code != http.StatusOK {
		t.Fatalf("owner Start = %d %s", rec.Code, rec.Body)
	}
	pollGuidedUntil(5*time.Second, func() bool {
		o := histOpenPlans(t, database, "chat-1")
		return len(hub.starts()) > 0 || (len(o) == 1 && o[0].ID != open[0].ID)
	})
	after := histOpenPlans(t, database, "chat-1")
	if cardAfter {
		if len(hub.starts()) != 1 || len(after) != 0 {
			t.Fatalf("card made after the revocation: starts=%d open cards=%d, want one start and no new card", len(hub.starts()), len(after))
		}
		return
	}
	if len(hub.starts()) != 0 {
		t.Fatalf("SECURITY: a key confirmed before /code/app was revoked launched into %s (starts=%+v)", targetCwd, hub.starts())
	}
	if len(after) != 1 || after[0].ID == open[0].ID || !slices.Contains(cardKeys(after[0]), appKey) {
		t.Fatalf("expected a new card naming the /code/app revocation %s, got %d open cards", appKey, len(after))
	}
}

// Short retargeted paths that JSON escaping makes long are compacted like any other, so revoking 64
// admitted grants leaves unrelated directories on the machine cardless instead of collapsing it.
func TestR2RetargetedJsonEscapedShortPathsCollapseToFallbackPostgres(t *testing.T) {
	st, _ := openGuidedPgStore(t)
	hub := newGuidedPgHub()
	var moved atomic.Bool
	dirOf := func(i int) string { return fmt.Sprintf("/code/dir-%02d-xxxxxxxxxxxx", i) }
	hub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		if strings.HasPrefix(cwd, "/code/dir-") {
			if moved.Load() {
				p := "/a/" + cwd[len("/code/dir-"):len("/code/dir-")+2] + strings.Repeat("<", 15)
				return histRepo(p, p, p+"/.git"), nil
			}
			return histNonRepo(cwd), nil
		}
		return histRepo(cwd, cwd, cwd+"/.git"), nil
	}
	s := newGuidedPgService(t, st, hub)
	grants := make([]map[string]any, 0, 64)
	for i := range 64 {
		grants = append(grants, map[string]any{"machine_id": "box", "directory": dirOf(i), "actions": []string{"merge"}, "conditions": []string{}, "quote": "Merge", "source": "Main", "reversible": true})
	}
	args, _ := json.Marshal(map[string]any{"action": "set", "key": "assistant.standing_authorizations", "value": map[string]any{"revision": 0, "authorizations": grants}})
	if res, _, saw := runToolWithCardAllow(t, s, hub.fleetTestHub, assistant.ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "main-1", Arguments: args}); res.IsError || !saw {
		t.Fatalf("approve 64 short grants: saw=%v text=%s", saw, toolText(res))
	}
	moved.Store(true)
	cur, _ := histStanding(t, st)
	for _, g := range cur.Authorizations {
		if w := deleteStandingHTTP(t, s, g.ID); w.Code != http.StatusOK {
			t.Fatalf("DELETE %s = %d %s", g.ID, w.Code, w.Body)
		}
	}
	after, raw := histStanding(t, st)
	if strings.Contains(raw, "machine_fallback") || len(after.RevokedScopes) != 64 || len(raw) > cardpolicy.MaxRevokedScopesBytes {
		t.Fatalf("64 revocations retargeted to escaped short paths: count=%d bytes=%d fallback=%v", len(after.RevokedScopes), len(raw), strings.Contains(raw, "machine_fallback"))
	}
	if cardless, _, text := histPlan(t, s, "Unrelated", "/code/unrelated"); !cardless {
		t.Fatalf("OWNER-STUCK: unrelated repository needs a card: %.200s", text)
	}
	if _, held, text := histPlan(t, s, "Moved", "/a/07"+strings.Repeat("<", 15)+"/sub"); !held {
		t.Fatalf("path inside an escaped retargeted target should hold: %.200s", text)
	}
}
