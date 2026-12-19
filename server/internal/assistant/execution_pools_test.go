//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/execpoolhost"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func testResolvePoolBus(t *testing.T, s *Service, req proto.ExecutionPoolResolveRequest) (proto.ExecutionPoolResolveResult, error) {
	t.Helper()
	raw, err := json.Marshal(assistantwire.ExecutionPoolResolveParams{Request: req, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.handleExecPoolBus(t.Context(), assistantwire.MethodExecutionPoolResolve, func(v any) error {
		return json.Unmarshal(raw, v)
	})
	if err != nil {
		return proto.ExecutionPoolResolveResult{}, err
	}
	return out.(proto.ExecutionPoolResolveResult), nil
}

func testReservePoolBus(t *testing.T, s *Service, req proto.ExecutionPoolResolveRequest) (proto.ExecutionPoolResolveResult, assistantwire.ExecutionPoolReservationID, error) {
	t.Helper()
	raw, err := json.Marshal(assistantwire.ExecutionPoolResolveParams{Request: req, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.handleExecPoolBus(t.Context(), assistantwire.MethodExecutionPoolReserve, func(v any) error {
		return json.Unmarshal(raw, v)
	})
	if err != nil {
		return proto.ExecutionPoolResolveResult{}, "", err
	}
	res := out.(assistantwire.ExecutionPoolReserveResult)
	return res.Result, res.ReservationID, nil
}

func testReleasePoolBus(t *testing.T, s *Service, id assistantwire.ExecutionPoolReservationID) bool {
	t.Helper()
	raw, err := json.Marshal(assistantwire.ExecutionPoolReleaseParams{ReservationID: id})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.handleExecPoolBus(t.Context(), assistantwire.MethodExecutionPoolRelease, func(v any) error {
		return json.Unmarshal(raw, v)
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.(assistantwire.ExecutionPoolReleaseResult).Released
}

func TestExecutionPoolsAreOnlySavedPools(t *testing.T) {
	needsPoolsModule(t)
	s, mux := launcherTestService(t)
	ctx := context.Background()

	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", testChannel); code != 200 {
		t.Fatalf("seed channel: %d %s", code, raw)
	}
	// Model profile tiers and a direct-API purpose no longer turn into pools (#18707).
	profiles := models.ModelProfiles{
		Revision: 1,
		Profiles: []models.ModelProfile{{
			ID:   "performance",
			Name: "Performance",
			Tiers: map[string]models.ModelTier{
				"core": {Launcher: "gw-claude", Model: "m1", Effort: "high", Aliases: []string{"strong"}},
			},
			UpdatedAt: time.Now().UTC(),
		}},
	}
	if err := s.store().PutSetting(ctx, models.ModelProfilesKey, profiles); err != nil {
		t.Fatal(err)
	}
	if err := s.store().PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "performance"}); err != nil {
		t.Fatal(err)
	}
	if err := s.store().PutSetting(ctx, "model_config.kb", models.ModelRecord{
		Revision: 1,
		Binding:  ModelBinding{Provider: "gw", Model: "m1", Effort: "low"},
	}); err != nil {
		t.Fatal(err)
	}

	code, body := launcherCall(t, mux, "GET", "/api/v1/execution/pools", "")
	if code != 200 {
		t.Fatalf("GET pools = %d %s", code, body)
	}
	var catalog proto.ExecutionPoolCatalogView
	if err := json.Unmarshal([]byte(body), &catalog); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if catalog.Revision != 0 || len(catalog.Pools) != 0 {
		t.Fatalf("fresh catalog = rev %d pools %+v, want none", catalog.Revision, catalog.Pools)
	}
	for _, ref := range []string{"core", "strong", "api-kb"} {
		if code, raw := launcherCall(t, mux, "GET", "/api/v1/execution/pools/"+ref, ""); code != 404 {
			t.Fatalf("GET %s = %d %s, want 404", ref, code, raw)
		}
	}

	saveBody := `{"revision":0,"name":"Core Pool","kind":"node","member_mode":"explicit","machines":["m1","m2"],"spec":{"runtime":"claude","channel":"gw","model":"m1","effort":"high"},"aliases":["strong"],"max_concurrent_tasks":4}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/core", saveBody); code != 200 {
		t.Fatalf("save core = %d %s", code, raw)
	}
	code, body = launcherCall(t, mux, "GET", "/api/v1/execution/pools/strong", "")
	if code != 200 {
		t.Fatalf("GET saved core by alias = %d %s", code, body)
	}
	var coreView proto.ExecutionPoolView
	if err := json.Unmarshal([]byte(body), &coreView); err != nil {
		t.Fatal(err)
	}
	if coreView.ID != "core" || coreView.Source != proto.PoolSourceExplicit || coreView.LegacyRef != "" ||
		coreView.MaxConcurrentTasks != 4 || coreView.AvailableSlots != 4 || !slices.Equal(coreView.Machines, []string{"m1", "m2"}) {
		t.Fatalf("saved core = %+v", coreView)
	}

	// Pools never write model settings.
	afterProfiles, ok, err := s.models().ReadModelProfiles(ctx)
	if err != nil || !ok || afterProfiles.Profiles[0].Tiers["core"].Launcher != "gw-claude" {
		t.Fatalf("model_profiles changed: ok=%v err=%v %+v", ok, err, afterProfiles)
	}

	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/core", saveBody); code != 409 {
		t.Fatalf("stale revision = %d %s, want 409", code, raw)
	}

	// Deleting the saved pool leaves nothing behind; rollback restores it and a second rollback undoes that.
	if code, raw := launcherCall(t, mux, "DELETE", "/api/v1/execution/pools/core?revision=1", ""); code != 200 {
		t.Fatalf("delete core = %d %s", code, raw)
	}
	if code, raw := launcherCall(t, mux, "GET", "/api/v1/execution/pools/core", ""); code != 404 {
		t.Fatalf("GET deleted core = %d %s, want 404", code, raw)
	}
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/pools/rollback", `{}`); code != 200 {
		t.Fatalf("rollback 1 = %d %s", code, raw)
	}
	code, body = launcherCall(t, mux, "GET", "/api/v1/execution/pools/core", "")
	if code != 200 {
		t.Fatalf("GET restored core = %d %s", code, body)
	}
	if err := json.Unmarshal([]byte(body), &coreView); err != nil {
		t.Fatal(err)
	}
	if coreView.MaxConcurrentTasks != 4 {
		t.Fatalf("after rollback 1 = %+v", coreView)
	}
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/pools/rollback", `{}`); code != 200 {
		t.Fatalf("rollback undo = %d %s", code, raw)
	}
	if code, raw := launcherCall(t, mux, "GET", "/api/v1/execution/pools/core", ""); code != 404 {
		t.Fatalf("after undo rollback = %d %s, want 404", code, raw)
	}
}

func TestExecutionPoolResolveStickyFailoverAndTaskPlanHook(t *testing.T) {
	needsPoolsModule(t)
	s, f, _ := modelService(t)
	mux := http.Handler(s)
	ctx := context.Background()

	// Configure a fleet with two online machines (m1, m2) and one offline machine (m3).
	f.devices = []Device{
		{ID: "m1", Name: "box-1", Online: true, Home: "/home/u1"},
		{ID: "m2", Name: "box-2", Online: true, Home: "/home/u2"},
		{ID: "m3", Name: "box-3", Online: false, Home: "/home/u3"},
	}
	// Seed last-seen launchers on each machine so execDecl marks runtimes ready.
	if err := s.store().PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"m1": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
		"m2": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
		"m3": {{Name: "claude", Agent: "claude"}},
	}); err != nil {
		t.Fatal(err)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", testChannel); code != 200 {
		t.Fatalf("seed channel: %d %s", code, raw)
	}

	poolBody := `{
		"name":"Main Coding Pool",
		"kind":"node",
		"member_mode":"explicit",
		"machines":["m3","m1","m2"],
		"candidates":[
			{"spec":{"runtime":"codex","channel":"gw","model":"m1","effort":"high"},"speed":"fast"},
			{"spec":{"runtime":"claude","channel":"gw","model":"m1","effort":"high"}}
		],
		"max_concurrent_tasks":2
	}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/coding", poolBody); code != 200 {
		t.Fatalf("save coding pool: %d %s", code, raw)
	}

	// 1. Default resolve skips offline m3 and picks online m1 with candidate 0 (gw-codex).
	code, body := launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"coding"}`)
	if code != 200 {
		t.Fatalf("resolve default = %d %s", code, body)
	}
	var res proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatal(err)
	}
	if res.Machine != "m1" || res.Launcher != "gw-codex" || res.Speed != "fast" || res.Verdict.Level != proto.CombinationAllowed || res.Reason != "first" {
		t.Fatalf("default resolve = %+v", res)
	}

	// 2. Sticky affinity prefers online m2 when requested.
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"coding","sticky_machine":"m2"}`)
	if code != 200 {
		t.Fatalf("resolve sticky = %d %s", code, body)
	}
	res = proto.ExecutionPoolResolveResult{}
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatal(err)
	}
	if res.Machine != "m2" || !res.StickyHit || res.Reason != "sticky" {
		t.Fatalf("sticky resolve = %+v", res)
	}

	// 3. Offline sticky machine fails over cleanly to online m1.
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"coding","sticky_machine":"m3"}`)
	if code != 200 {
		t.Fatalf("resolve failover = %d %s", code, body)
	}
	res = proto.ExecutionPoolResolveResult{}
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatal(err)
	}
	if res.Machine != "m1" || res.StickyHit || res.Reason != "failover" {
		t.Fatalf("failover resolve = %+v", res)
	}

	// 4. AllowedMachines narrows the eligible set to m2.
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"coding","allowed_machines":["m2"]}`)
	if code != 200 {
		t.Fatalf("resolve allowed = %d %s", code, body)
	}
	res = proto.ExecutionPoolResolveResult{}
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatal(err)
	}
	if res.Machine != "m2" {
		t.Fatalf("allowed_machines resolve = %+v", res)
	}

	// 5. Saturation accounting counts working sessions matching the pool.
	f.sessions = map[string][]proto.Session{
		"m1": {{SessionID: "s1", MachineID: "m1", Launcher: "gw-codex", Agent: "codex", State: proto.StateWorking}},
		"m2": {{SessionID: "s2", MachineID: "m2", Launcher: "gw-claude", Agent: "claude", State: proto.StateWorking}},
	}
	res, err := testResolvePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "coding"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ActiveTasks != 2 || !res.Saturated {
		t.Fatalf("saturation = active %d saturated %v", res.ActiveTasks, res.Saturated)
	}

	// 6. applyTaskPool fills machine and defaults while preserving explicit overrides and readonly safety.
	task := PlanTask{Pool: "coding", Readonly: true}
	if err := s.applyTaskPool(ctx, &task); err != nil {
		t.Fatalf("applyTaskPool: %v", err)
	}
	if task.Machine != "m1" || task.Launcher != "gw-codex" || task.Model != "m1" || task.Effort != "high" || task.Speed != "fast" || task.Permission != "" {
		t.Fatalf("applied task = %+v", task)
	}

	// Explicit machine/effort override stays intact when pool resolves; unsupported model is rejected cleanly.
	taskOverride := PlanTask{Pool: "coding", Machine: "m2", Effort: "low"}
	if err := s.applyTaskPool(ctx, &taskOverride); err != nil {
		t.Fatalf("applyTaskPool override: %v", err)
	}
	if taskOverride.Machine != "m2" || taskOverride.Effort != "low" || taskOverride.Launcher != "gw-codex" {
		t.Fatalf("override task = %+v", taskOverride)
	}
	if err := s.applyTaskPool(ctx, &PlanTask{Pool: "coding", Machine: "m2", Model: "m-exp"}); err == nil {
		t.Fatal("unsupported model override should be rejected by combination check")
	}

	// Unknown pool fails cleanly; empty pool is a no-op.
	if err := s.applyTaskPool(ctx, &PlanTask{}); err != nil {
		t.Fatalf("empty pool should be no-op: %v", err)
	}
	if err := s.applyTaskPool(ctx, &PlanTask{Pool: "does-not-exist"}); err == nil {
		t.Fatal("unknown pool should fail")
	}

	// Read-only caller role cannot mutate pools (403 Forbidden).
	req := httptest.NewRequest("PUT", "/api/v1/execution/pools/other", strings.NewReader(poolBody))
	req.Header.Set("X-Persona-Role", "read")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read role PUT = %d %s, want 403", w.Code, w.Body.String())
	}
}

func TestExecutionPoolStickyContinuesAndAdmissionCap(t *testing.T) {
	needsPoolsModule(t)
	s, f, _ := modelService(t)
	mux := http.Handler(s)
	ctx := context.Background()

	f.devices = []Device{
		{ID: "m1", Name: "box-1", Online: true, Home: "/home/u1"},
		{ID: "m2", Name: "box-2", Online: true, Home: "/home/u2"},
	}
	if err := s.store().PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"m1": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
		"m2": {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
	}); err != nil {
		t.Fatal(err)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", testChannel); code != 200 {
		t.Fatalf("seed channel: %d %s", code, raw)
	}
	// Create one node pool (cap=1) and one API pool.
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/coding", `{
		"name":"Coding Pool","kind":"node","member_mode":"explicit","machines":["m1","m2"],
		"spec":{"runtime":"codex","channel":"gw","model":"m1","effort":"high"},
		"max_concurrent_tasks":1
	}`); code != 200 {
		t.Fatalf("seed coding pool: %d %s", code, raw)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/bg-api", `{
		"name":"Background API","kind":"api",
		"spec":{"channel":"gw","model":"m1","effort":"low"}
	}`); code != 200 {
		t.Fatalf("seed bg-api pool: %d %s", code, raw)
	}

	// 2. Sticky continuation: applyTaskPool prefers the previous todo's linked agent machine (m2).
	s.todos.mu.Lock()
	if s.todos.todos == nil {
		s.todos.todos = map[string]*Todo{}
	}
	s.todos.todos["todo_prev"] = &Todo{
		ID:     "todo_prev",
		Agents: []TodoAgent{{MachineID: "m2", SessionID: "s_prev"}},
	}
	s.todos.mu.Unlock()
	contTask := PlanTask{Pool: "coding", Continues: "todo_prev"}
	if err := s.applyTaskPool(ctx, &contTask); err != nil {
		t.Fatalf("applyTaskPool continues: %v", err)
	}
	if contTask.Machine != "m2" {
		t.Fatalf("sticky continuation picked %q, want m2", contTask.Machine)
	}

	// 3. Pool concurrency cap integrates with admission limits + claimIfAllowed.
	lim := s.withPoolLimit(ctx, admissionLimits{DirectionCap: 8}, "coding", "gw-codex")
	if len(lim.Groups) != 1 || lim.Groups[0].Name() != "pool:coding" || lim.Groups[0].Cap() != 1 {
		t.Fatalf("withPoolLimit = %+v", lim)
	}
	release1, why1 := s.claimIfAllowed(ctx, "m1", "", lim)
	if why1 != nil {
		t.Fatalf("first pool claim refused: %v", why1)
	}
	defer release1()
	_, why2 := s.claimIfAllowed(ctx, "m2", "", lim)
	if why2 == nil || why2.Key != admissionGroupFullKey {
		t.Fatalf("second pool claim = %v, want %s", why2, admissionGroupFullKey)
	}
	release1()
	release3, why3 := s.claimIfAllowed(ctx, "m2", "", lim)
	if why3 != nil {
		t.Fatalf("post-release pool claim refused: %v", why3)
	}
	release3()

	// 4. Native local-login pool ("native:claude") saves cleanly even without a managed gateway channel
	// and resolves onto online machines carrying native claude login.
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/claude-local", `{
		"name":"Claude Local Login",
		"kind":"node",
		"member_mode":"auto_matching",
		"spec":{"runtime":"claude","channel":"native:claude","model":"claude-sonnet-4-6","effort":"high"},
		"max_concurrent_tasks":3
	}`); code != 200 {
		t.Fatalf("save native local-login pool: %d %s", code, raw)
	}
	code, body := launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"claude-local"}`)
	if code != 200 {
		t.Fatalf("resolve native local-login pool = %d %s", code, body)
	}
	var nativeRes proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(body), &nativeRes); err != nil {
		t.Fatal(err)
	}
	if nativeRes.Machine != "m1" || nativeRes.Launcher != "claude" || nativeRes.Spec.Channel != "native:claude" || nativeRes.Verdict.Level != proto.CombinationAllowed {
		t.Fatalf("native local-login resolve = %+v", nativeRes)
	}

	// 5. Runtime-optional pool (runtime omitted) preserves empty runtime on save and dynamically picks
	// whichever runtime is ready on each target machine at resolve time.
	if err := s.store().PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"m1": {{Name: "claude", Agent: "claude"}},
		"m2": {{Name: "codex", Agent: "codex"}},
	}); err != nil {
		t.Fatal(err)
	}
	s.models().ModelsConfigState().ZshrcMu.Lock()
	s.models().ModelsConfigState().Zshrc = nil
	s.models().ModelsConfigState().ZshrcMu.Unlock()
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/auto-rt", `{
		"name":"Auto Runtime Gateway",
		"kind":"node",
		"member_mode":"auto_matching",
		"spec":{"channel":"gw","model":"m1","effort":"medium"}
	}`); code != 200 {
		t.Fatalf("save runtime-optional pool: %d %s", code, raw)
	}
	code, body = launcherCall(t, mux, "GET", "/api/v1/execution/pools/auto-rt", "")
	if code != 200 {
		t.Fatalf("GET auto-rt = %d %s", code, body)
	}
	var autoView proto.ExecutionPoolView
	if err := json.Unmarshal([]byte(body), &autoView); err != nil {
		t.Fatal(err)
	}
	if autoView.Spec.Runtime != "" || autoView.Launcher != "" {
		t.Fatalf("runtime-optional pool should stay late-bound, got runtime=%q launcher=%q", autoView.Spec.Runtime, autoView.Launcher)
	}
	// Resolve constrained to m1 (claude only) picks gw-claude; constrained to m2 (codex only) picks gw-codex.
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"auto-rt","allowed_machines":["m1"]}`)
	var r1 proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(body), &r1); err != nil || code != 200 || r1.Spec.Runtime != "claude" || r1.Launcher != "gw-claude" {
		t.Fatalf("auto-rt on m1 = %d %+v err=%v", code, r1, err)
	}
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"auto-rt","allowed_machines":["m2"]}`)
	var r2 proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(body), &r2); err != nil || code != 200 || r2.Spec.Runtime != "codex" || r2.Launcher != "gw-codex" {
		t.Fatalf("auto-rt on m2 = %d %+v err=%v", code, r2, err)
	}

	// 6. Hybrid pool mixing local login (native:claude) + gateway fallback (runtime-optional gw).
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/hybrid-main", `{
		"name":"Hybrid Main Pool",
		"kind":"node",
		"member_mode":"auto_matching",
		"candidates":[
			{"spec":{"runtime":"claude","channel":"native:claude","model":"m1"}},
			{"spec":{"channel":"gw","model":"m1"}}
		]
	}`); code != 200 {
		t.Fatalf("save hybrid pool: %d %s", code, raw)
	}
	// On m1 (has native claude), candidate 0 wins; on m2 (codex only), candidate 1 falls back cleanly to gw-codex.
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"hybrid-main","allowed_machines":["m1"]}`)
	var h1 proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(body), &h1); err != nil || code != 200 || h1.Candidate != 0 || h1.Spec.Channel != "native:claude" {
		t.Fatalf("hybrid on m1 = %d %+v err=%v", code, h1, err)
	}
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"hybrid-main","allowed_machines":["m2"]}`)
	var h2 proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(body), &h2); err != nil || code != 200 || h2.Candidate != 1 || h2.Spec.Channel != "gw" || h2.Spec.Runtime != "codex" {
		t.Fatalf("hybrid on m2 = %d %+v err=%v", code, h2, err)
	}
}

func TestExecutionTopologyProjectPlacementAndModelRuntimeEdges(t *testing.T) {
	needsPoolsModule(t)
	s, f, _ := modelService(t)
	mux := http.Handler(s)
	ctx := context.Background()

	f.devices = []Device{
		{ID: "devbox-1", Name: "DevBox 1", Online: true, Home: "/home/dev"},
		{ID: "devbox-2", Name: "DevBox 2", Online: true, Home: "/home/dev"},
		{ID: "mac-studio", Name: "Mac Studio", Online: true, Home: "/Users/dev"},
	}
	if err := s.store().PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"devbox-1":   {{Name: "codex", Agent: "codex"}},
		"devbox-2":   {{Name: "claude", Agent: "claude"}, {Name: "codex", Agent: "codex"}},
		"mac-studio": {{Name: "claude", Agent: "claude"}, {Name: "agy", Agent: "agy"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Gateway with per-model runtime restriction via ChannelModel.edges:
	// claude-sonnet -> anthropic_messages only (Claude Code), gpt-5.4 -> openai_responses only (Codex).
	gwBody := `{
		"display_name": "Shared Gateway",
		"base_url": "https://gateway.example.com",
		"api_key": "demo-key",
		"endpoints": ["anthropic_messages", "openai_responses"],
		"models": [
			{"canonical": "claude-sonnet-4-6", "efforts": ["low","high"], "edges": [{"protocol": "anthropic_messages", "tier": "native"}]},
			{"canonical": "gpt-5.4", "efforts": ["low","high"], "edges": [{"protocol": "openai_responses", "tier": "native"}]}
		],
		"bindings": [
			{"runtime": "claude", "alias": "gw-claude", "model": "claude-sonnet-4-6"},
			{"runtime": "codex", "alias": "gw-codex", "model": "gpt-5.4"}
		]
	}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", gwBody); code != 200 {
		t.Fatalf("seed gateway: %d %s", code, raw)
	}

	// Save topology zones and project placement rules.
	topoBody := `{
		"revision": 0,
		"zones": [
			{"id": "corp-lan", "name": "Corp LAN", "machines": ["devbox-1", "devbox-2"]},
			{"id": "personal-mac", "name": "Personal Mac", "machines": ["mac-studio"]}
		],
		"project_routes": [
			{"id": "persona", "name": "Persona", "match": "/persona", "zone": "corp-lan", "default_pool": "main-hybrid"},
			{"id": "ios-app", "name": "iOS App", "match": "ios-app", "zone": "personal-mac"}
		]
	}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/topology", topoBody); code != 200 {
		t.Fatalf("PUT topology = %d %s", code, raw)
	}
	// Stale revision rejected with 409.
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/topology", topoBody); code != 409 {
		t.Fatalf("stale topology PUT = %d %s, want 409", code, raw)
	}

	// Single global hybrid pool (no machine list!) serving all projects.
	poolBody := `{
		"name": "Main Hybrid",
		"kind": "node",
		"member_mode": "auto_matching",
		"candidates": [
			{"spec": {"runtime": "claude", "channel": "native:claude", "model": "claude-sonnet-4-6"}},
			{"spec": {"runtime": "codex", "channel": "native:codex", "model": "gpt-5.4"}},
			{"spec": {"channel": "gw", "model": "gpt-5.4"}}
		]
	}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/main-hybrid", poolBody); code != 200 {
		t.Fatalf("seed main-hybrid: %d %s", code, raw)
	}

	// 1. Same pool + project "ios-app" lands strictly on mac-studio (personal-mac zone) using native claude.
	code, body := launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"main-hybrid","project":"ios-app"}`)
	var res proto.ExecutionPoolResolveResult
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 200 {
		t.Fatalf("resolve ios-app = %d %s err=%v", code, body, err)
	}
	if res.MatchedProject != "ios-app" || res.Machine != "mac-studio" || res.Spec.Channel != "native:claude" {
		t.Fatalf("ios-app placement = %+v", res)
	}

	// 2. Same pool + cwd matching "/persona" lands strictly in corp-lan (devbox-1/2), never mac-studio.
	task := PlanTask{Pool: "main-hybrid", Cwd: "/data/work/persona"}
	if err := s.applyTaskPool(ctx, &task); err != nil {
		t.Fatalf("applyTaskPool persona: %v", err)
	}
	if task.Machine != "devbox-2" && task.Machine != "devbox-1" {
		t.Fatalf("persona landed on %q, want corp-lan machine", task.Machine)
	}

	// 3. Per-model runtime edge enforcement with runtime omitted:
	// gpt-5.4 only declares openai_responses edge -> NEVER runs on mac-studio (which lacks codex) and ONLY picks codex on devbox-2.
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/gpt-auto", `{
		"name": "GPT Auto",
		"kind": "node",
		"member_mode": "auto_matching",
		"spec": {"channel": "gw", "model": "gpt-5.4"}
	}`); code != 200 {
		t.Fatalf("seed gpt-auto: %d %s", code, raw)
	}
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"gpt-auto","allowed_machines":["devbox-2"]}`)
	res = proto.ExecutionPoolResolveResult{}
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 200 {
		t.Fatalf("resolve gpt-auto on devbox-2 = %d %s", code, body)
	}
	if res.Spec.Runtime != "codex" || res.Launcher != "gw-codex" {
		t.Fatalf("gpt-5.4 must restrict to codex via model edge, got %+v", res)
	}
	code, body = launcherCall(t, mux, "POST", "/api/v1/execution/pools/resolve", `{"pool":"gpt-auto","allowed_machines":["mac-studio"]}`)
	res = proto.ExecutionPoolResolveResult{}
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 200 {
		t.Fatalf("resolve gpt-auto on mac-studio = %d %s", code, body)
	}
	if res.Verdict.Level != proto.CombinationBlocked {
		t.Fatalf("gpt-5.4 on claude-only mac-studio must be blocked, got %+v", res)
	}
}

func TestExecutionPoolLegacyRefIsServerOwned(t *testing.T) {
	needsPoolsModule(t)
	s, _, _ := modelService(t)
	ctx := t.Context()
	// A pool an older hub saved from a model tier keeps its provenance; a client cannot set one.
	if err := s.store().PutSetting(ctx, execpoolhost.PoolsSettingKey, []proto.ExecutionPoolConfig{{
		ID: "dev", Launcher: "codex", LegacyRef: "tier:dev", Source: proto.PoolSourceExplicit,
	}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, want string }{{"custom", ""}, {"dev", "tier:dev"}, {"dev", "tier:dev"}} {
		code, raw := launcherCall(t, s, "PUT", "/api/v1/execution/pools/"+tc.id, `{"launcher":"codex","legacy_ref":"tier:review","source":"legacy_tier"}`)
		if code != 200 {
			t.Fatalf("save %s = %d %s", tc.id, code, raw)
		}
		var resp struct {
			Pool proto.ExecutionPoolConfig `json:"pool"`
		}
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Pool.LegacyRef != tc.want || resp.Pool.Source != proto.PoolSourceExplicit {
			t.Errorf("saved %s: legacy_ref=%q, source=%q", tc.id, resp.Pool.LegacyRef, resp.Pool.Source)
		}
	}
}

func TestExecutionPoolResolveMixedHeadroom(t *testing.T) {
	needsPoolsModule(t)
	s, f, _ := modelService(t)
	d := newFleetDevs()
	s.devs = d
	now := time.Now()
	seen := map[string][]proto.Launcher{}
	for i, machine := range []string{"a", "b", "c"} {
		f.devices = append(f.devices, Device{ID: machine, Online: true})
		f.sessions[machine] = nil
		seen[machine] = []proto.Launcher{{Name: "codex", Agent: "codex"}}
		channel := proto.ChannelConfig{Name: machine, BaseURL: "https://gateway.example.com", Share: "selected", ScopeMachines: []string{machine},
			Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}}, Models: []proto.ChannelModel{{Canonical: "m1"}},
			Quota: &proto.ChannelQuota{Source: machine, Provider: "codex"}}
		if err := s.models().SaveChannel(t.Context(), channel, nil); err != nil {
			t.Fatal(err)
		}
		if machine != "b" {
			d.accounts = append(d.accounts, proto.UsageAccount{ID: machine, Ref: machine + ":one", Provider: "codex", SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, float64(10-i*5), "")}})
		}
	}
	putRcLaunchers(t, s, seen)
	for _, machines := range [][]string{{"a", "b", "c"}, {"b", "c", "a"}, {"c", "a", "b"}, {"c", "b", "a"}, {"a", "c", "b"}, {"b", "a", "c"}} {
		rawCfg, _ := json.Marshal(proto.ExecutionPoolConfig{
			Machines: machines, MemberMode: proto.PoolMembersExplicit,
			Spec: proto.ExecutionSpec{Runtime: "codex", Model: "m1"},
		})
		if code, body := launcherCall(t, s, "PUT", "/api/v1/execution/pools/coding", string(rawCfg)); code != 200 {
			t.Fatalf("save coding: %d %s", code, body)
		}
		res := resolvePool(t, s, `{"pool":"coding"}`)
		if res.Machine != "c" {
			t.Errorf("order %v: winner %q, checks %+v", machines, res.Machine, res.Checks)
		}
	}
}

func TestExecutionPoolResolveLocalSubscriptionHeadroomPerMachine(t *testing.T) {
	needsPoolsModule(t)
	s, f, _ := modelService(t)
	d := newFleetDevs()
	s.devs = d
	now := time.Now().UTC()

	f.devices = append(f.devices,
		Device{ID: "machine-a", Name: "Machine A", Online: true},
		Device{ID: "machine-b", Name: "Machine B", Online: true},
	)
	f.sessions["machine-a"] = nil
	f.sessions["machine-b"] = nil
	d.add("machine-a", "Machine A")
	d.add("machine-b", "Machine B")
	putRcLaunchers(t, s, map[string][]proto.Launcher{
		"machine-a": {{Name: "agy", Source: "agy", Agent: "agy"}},
		"machine-b": {{Name: "agy", Source: "agy", Agent: "agy"}},
	})

	// Distinct local antigravity accounts: machine-a has 86% used (14% remaining), machine-b has 4% used (96% remaining).
	d.accounts = []proto.UsageAccount{
		{
			ID: "agy-a", Provider: "antigravity", Local: true, Origin: "machine-a/0",
			Machines: []string{"Machine A"}, MachineIDs: []wireids.MachineID{"machine-a"}, SampledAt: now,
			Windows: []proto.UsageWindow{paceAt(now, "5h", 300, 3*time.Hour, 86, "Gemini models")},
		},
		{
			ID: "agy-b", Provider: "antigravity", Local: true, Origin: "machine-b/0",
			Machines: []string{"Machine B"}, MachineIDs: []wireids.MachineID{"machine-b"}, SampledAt: now,
			Windows: []proto.UsageWindow{paceAt(now, "5h", 300, 3*time.Hour, 4, "Gemini models")},
		},
	}

	for _, machines := range [][]string{{"machine-a", "machine-b"}, {"machine-b", "machine-a"}} {
		rawCfg, _ := json.Marshal(proto.ExecutionPoolConfig{
			Machines: machines, MemberMode: proto.PoolMembersExplicit,
			Spec: proto.ExecutionSpec{Runtime: "agy", Channel: "native:agy", Model: "gemini"},
		})
		if code, body := launcherCall(t, s, "PUT", "/api/v1/execution/pools/agy-local", string(rawCfg)); code != 200 {
			t.Fatalf("save agy-local: %d %s", code, body)
		}
		res := resolvePool(t, s, `{"pool":"agy-local"}`)
		if res.Machine != "machine-b" {
			t.Fatalf("order %v: winner = %q, want machine-b (checks=%+v)", machines, res.Machine, res.Checks)
		}
		perMachine := map[string]proto.ExecutionPoolCandidateCheck{}
		for _, chk := range res.Checks {
			perMachine[chk.Machine] = chk
		}
		if !perMachine["machine-a"].HeadroomKnown || !perMachine["machine-b"].HeadroomKnown {
			t.Fatalf("order %v: expected known headroom for both machines: %+v", machines, res.Checks)
		}
		if perMachine["machine-b"].HeadroomPercent <= perMachine["machine-a"].HeadroomPercent {
			t.Fatalf("order %v: machine-b headroom (%v) <= machine-a (%v)", machines, perMachine["machine-b"].HeadroomPercent, perMachine["machine-a"].HeadroomPercent)
		}
	}
}

func TestExecutionPoolAgentStartRequiresMachineOrPool(t *testing.T) {
	s, _, _ := modelService(t)
	_, err := s.runTool(t.Context(), "server", "conv", "agent_start", json.RawMessage(`{"cwd":"/project","prompt":"test","machine":" ","pool":" "}`))
	if err == nil || !containsAll(i18n.Localize(err, i18n.En), "machine", "pool") {
		t.Fatalf("missing destination: %v", err)
	}
}

// agent_start from a pool tells the node to keep the pool's launcher too: one that is gone by the time the start
// arrives is refused there, not replaced by another of the same kind (#18442).
func TestExecutionPoolAgentStartKeepsTheLauncherOnTheNode(t *testing.T) {
	needsPoolsModule(t)
	s, f, _ := modelService(t)
	mux := http.Handler(s)
	f.sessions["m1"] = nil
	f.devices = []Device{{ID: "m1", Name: "box-1", Online: true, Home: "/home/u1"}}
	if err := s.store().PutSetting(t.Context(), models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"m1": {{Name: "claude", Agent: "claude"}},
	}); err != nil {
		t.Fatal(err)
	}
	pool := `{"name":"Local","kind":"node","member_mode":"explicit","machines":["m1"],
		"candidates":[{"spec":{"runtime":"claude","channel":"native:claude"}}]}`
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/local", pool); code != 200 {
		t.Fatalf("save pool: %d %s", code, raw)
	}
	if _, err := s.runTool(t.Context(), "server", "conv", "agent_start", json.RawMessage(`{"pool":"local","cwd":"/home/u1/app","prompt":"Reply with pong"}`)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool { return len(startsOf(f)) == 1 })
	if st := startsOf(f)[0]; st["require_launcher"] != true || st["launcher"] != "claude" {
		t.Fatalf("node start = %v", st)
	}
}

func seedCappedNodePool(t *testing.T, cap int) *Service {
	t.Helper()
	s, f, _ := modelService(t)
	mux := http.Handler(s)
	f.sessions["m1"] = nil
	f.devices = []Device{{ID: "m1", Name: "box-1", Online: true, Home: "/home/u1"}}
	if err := s.store().PutSetting(t.Context(), models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"m1": {{Name: "claude", Agent: "claude"}},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := proto.ExecutionPoolConfig{
		ID:                 "capped",
		Name:               "Capped Pool",
		Kind:               proto.ExecutionPoolNode,
		MemberMode:         proto.PoolMembersExplicit,
		Machines:           []string{"m1"},
		Spec:               proto.ExecutionSpec{Runtime: "claude", Channel: "native:claude"},
		MaxConcurrentTasks: cap,
	}
	raw, _ := json.Marshal(cfg)
	if code, body := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/capped", string(raw)); code != 200 {
		t.Fatalf("save pool: %d %s", code, body)
	}
	return s
}

func TestExecutionPoolReserveConcurrentAtomicCap(t *testing.T) {
	needsPoolsModule(t)
	s := seedCappedNodePool(t, 2)
	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	var granted []assistantwire.ExecutionPoolReservationID
	var saturated int

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res, id, err := testReservePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
			if err != nil {
				t.Errorf("reserveExecutionPool: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if res.Saturated {
				if id != "" {
					t.Errorf("saturated result must not mint reservation id: %q", id)
				}
				saturated++
				return
			}
			if id == "" {
				t.Errorf("non-saturated capped pool must mint reservation id: %+v", res)
				return
			}
			granted = append(granted, id)
		}()
	}
	close(start)
	wg.Wait()

	if len(granted) != 2 || saturated != workers-2 {
		t.Fatalf("granted=%d saturated=%d (want 2 and %d)", len(granted), saturated, workers-2)
	}
	if granted[0] == granted[1] {
		t.Fatalf("duplicate reservation ids: %v", granted)
	}
	// Read-only resolve and pool view reflect the 2 held slots.
	readOnly, err := testResolvePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
	if err != nil || !readOnly.Saturated || readOnly.ActiveTasks != 2 {
		t.Fatalf("resolveExecutionPool with 2 reserved = %+v, %v", readOnly, err)
	}

	// Releasing one slot frees exactly one slot; double release is idempotent.
	if !testReleasePoolBus(t, s, granted[0]) {
		t.Fatalf("first release of %q returned false", granted[0])
	}
	if testReleasePoolBus(t, s, granted[0]) {
		t.Fatalf("second release of %q returned true", granted[0])
	}
	res3, id3, err := testReservePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
	if err != nil || res3.Saturated || id3 == "" {
		t.Fatalf("reserve after release = %+v id=%q err=%v", res3, id3, err)
	}
	res4, id4, err := testReservePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
	if err != nil || !res4.Saturated || id4 != "" {
		t.Fatalf("reserve when full again = %+v id=%q err=%v", res4, id4, err)
	}
	testReleasePoolBus(t, s, granted[1])
	testReleasePoolBus(t, s, id3)
	if got := s.groupClaims("pool:capped"); got != 0 {
		t.Fatalf("groupClaims after releasing all = %d, want 0", got)
	}
}

func TestExecutionPoolReserveSharesCapWithAssistantAdmission(t *testing.T) {
	needsPoolsModule(t)
	s := seedCappedNodePool(t, 1)
	d := &resourceDevs{
		fleetDevs: newFleetDevs(),
		machines:  map[string]*proto.Machine{"m1": admissionMachine(8)},
		samples:   map[string]*proto.MetricSample{"m1": admissionSample(0.5, 16*1024*1024*1024, 6*1024*1024*1024, 1)},
		versions:  map[string]*bool{},
	}
	d.add("m1", "box-1")
	s.devs = d

	// 1. HTTP reservation blocks assistant admission until released.
	res, id, err := testReservePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
	if err != nil || res.Saturated || id == "" {
		t.Fatalf("http reserve = %+v id=%q err=%v", res, id, err)
	}
	if _, err := s.admitAgentStartInPool(t.Context(), "m1", "claude", "capped"); err == nil {
		t.Fatalf("expected assistant admission to refuse while HTTP reservation holds the only slot")
	}
	testReleasePoolBus(t, s, id)

	// 2. Assistant admission blocks HTTP reservation until released.
	releaseAsst, err := s.admitAgentStartInPool(t.Context(), "m1", "claude", "capped")
	if err != nil {
		t.Fatalf("assistant admit after HTTP release: %v", err)
	}
	res2, id2, err := testReservePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
	if err != nil || !res2.Saturated || id2 != "" {
		t.Fatalf("expected HTTP reserve saturated while assistant holds slot: %+v id=%q err=%v", res2, id2, err)
	}
	releaseAsst()

	res3, id3, err := testReservePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
	if err != nil || res3.Saturated || id3 == "" {
		t.Fatalf("HTTP reserve after assistant release = %+v id=%q err=%v", res3, id3, err)
	}
	testReleasePoolBus(t, s, id3)
}

func TestExecutionPoolReserveSkipsUnlimitedBlockedAndAPI(t *testing.T) {
	needsPoolsModule(t)
	s := seedCappedNodePool(t, 0)
	// Unlimited node pool: resolves cleanly without minting a reservation.
	res, id, err := testReservePoolBus(t, s, proto.ExecutionPoolResolveRequest{Pool: "capped"})
	if err != nil || res.Saturated || id != "" {
		t.Fatalf("unlimited pool should not reserve: %+v id=%q err=%v", res, id, err)
	}
	// Blocked pool (disallowed machine): does not mint a reservation even if capped.
	sCapped := seedCappedNodePool(t, 1)
	resBlocked, idBlocked, err := testReservePoolBus(t, sCapped, proto.ExecutionPoolResolveRequest{
		Pool:            "capped",
		AllowedMachines: []string{"nonexistent"},
	})
	if err != nil || resBlocked.Verdict.Level != proto.CombinationBlocked || idBlocked != "" {
		t.Fatalf("blocked pool should not reserve: %+v id=%q err=%v", resBlocked, idBlocked, err)
	}
	if got := sCapped.groupClaims("pool:capped"); got != 0 {
		t.Fatalf("blocked pool incremented groupClaims to %d", got)
	}
}
