package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launcherlist"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDiscoveredDefaultShieldingAcrossAllFourHooks(t *testing.T) {
	s, f := discoveredTestService(t)
	ctx := context.Background()

	// 1. launcherViewsFrom
	zshrc := []ZshrcLaunchers{
		{MachineID: "box-a", Launchers: f.zshrc["box-a"]},
		{MachineID: "box-b", Launchers: f.zshrc["box-b"]},
	}
	views := s.LauncherViewsFrom(ctx, zshrc, s.StoredLaunchers(ctx))
	viewNames := make([]string, 0, len(views))
	for _, v := range views {
		viewNames = append(viewNames, v.Name)
	}
	for _, core := range []string{"gw-primary", "codex", "cursor", "agy"} {
		if !slices.Contains(viewNames, core) {
			t.Errorf("launcherViewsFrom missing Core entry %q: %v", core, viewNames)
		}
	}
	for _, ext := range []string{"dsh", "provider-a", "provider-b", "embedded-rt", "pi-web", "pi", "claude-desktop", "codex-app", "work-shell"} {
		if slices.Contains(viewNames, ext) {
			t.Errorf("launcherViewsFrom leaked un-opted-in external entry %q: %v", ext, viewNames)
		}
	}

	// 2. machineLaunchersFrom
	envelopes := make([]proto.LauncherEnvelope, 0, len(f.zshrc["box-a"]))
	for _, l := range f.zshrc["box-a"] {
		envelopes = append(envelopes, proto.LauncherEnvelope(l))
	}
	ml, _ := s.MachineLaunchersFrom(ctx, "box-a", MachineLauncherListing{Launchers: envelopes}, false)
	mlNames := make([]string, 0, len(ml))
	for _, l := range ml {
		mlNames = append(mlNames, l.Name)
	}
	for _, core := range []string{"claude", "codex", "cursor", "agy", "gw-primary"} {
		if !slices.Contains(mlNames, core) {
			t.Errorf("machineLaunchersFrom missing Core entry %q: %v", core, mlNames)
		}
	}
	for _, ext := range []string{"dsh", "provider-a", "embedded-rt", "pi-web", "pi", "claude-desktop", "codex-app", "work-shell"} {
		if slices.Contains(mlNames, ext) {
			t.Errorf("machineLaunchersFrom leaked un-opted-in external entry %q: %v", ext, mlNames)
		}
	}

	// 3. execDeclOf (must not pollute mr.Runtimes or mr.Channels)
	decl := s.ExecDeclOf(ctx, true, "", nil)
	mr := decl.Machines["box-a"]
	for _, coreRT := range []string{"claude", "codex", "cursor", "agy"} {
		if !slices.Contains(mr.Runtimes, coreRT) {
			t.Errorf("execDeclOf mr.Runtimes missing Core %q: %v", coreRT, mr.Runtimes)
		}
	}
	for _, badRT := range []string{"dsh", "pi", "embedded-rt"} {
		if slices.Contains(mr.Runtimes, badRT) {
			t.Errorf("execDeclOf mr.Runtimes polluted by %q: %v", badRT, mr.Runtimes)
		}
	}
	for _, coreCh := range []string{"gw-primary", "native:claude", "native:codex", "native:cursor", "native:agy"} {
		if !slices.Contains(mr.Channels, coreCh) {
			t.Errorf("execDeclOf mr.Channels missing Core %q: %v", coreCh, mr.Channels)
		}
	}
	for _, badCh := range []string{"native:dsh", "native:pi", "shell:provider-a", "shell:embedded-rt", "shell:pi-web", "shell:claude-desktop", "shell:codex-app", "shell:work-shell"} {
		if slices.Contains(mr.Channels, badCh) {
			t.Errorf("execDeclOf mr.Channels polluted by %q: %v", badCh, mr.Channels)
		}
	}

	// 4. healthLaunchersOf
	hNames, _, hRuntimes := s.HealthLaunchersOf(ctx, "box-a", f.zshrc["box-a"], true)
	for _, core := range []string{"claude", "codex", "cursor", "agy"} {
		if !slices.Contains(hNames, core) {
			t.Errorf("healthLaunchersOf missing Core %q: names=%v runtimes=%v", core, hNames, hRuntimes)
		}
	}
	for _, ext := range []string{"pi", "work-shell", "dsh", "provider-a", "embedded-rt", "pi-web", "claude-desktop", "codex-app"} {
		if slices.Contains(hNames, ext) || slices.Contains(hRuntimes, ext) {
			t.Errorf("healthLaunchersOf leaked external %q: names=%v runtimes=%v", ext, hNames, hRuntimes)
		}
	}
}

func TestDiscoveredAutoGrandfatherAndNoResurrection(t *testing.T) {
	s, _ := discoveredTestService(t)
	ctx := context.Background()

	// Seed active bindings before first read:
	// - task override referencing launcher.dsh
	// - model_config.assistant referencing launcher.work-shell
	// - model_profiles referencing pi-web
	// - dormant retired model_config.task.rt_dormant referencing launcher.embedded-rt (MUST NOT be grandfathered)
	if err := s.host.Store().PutSetting(ctx, "model_config.overrides.v1.task.rt_demo_001", ModelRecord{
		Revision: 1,
		Binding:  assistantwire.ModelBinding{Provider: "launcher.dsh"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, "model_config.assistant", ModelRecord{
		Revision: 1,
		Binding:  assistantwire.ModelBinding{Provider: "launcher.work-shell"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, "model_config.task.rt_dormant", ModelRecord{
		Revision: 1,
		Binding:  assistantwire.ModelBinding{Provider: "launcher.embedded-rt"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, ModelProfilesKey, ModelProfiles{
		Profiles: []ModelProfile{{
			ID:   "mixed",
			Name: "Mixed",
			Tiers: map[string]ModelTier{
				"dev": {Launcher: "pi-web"},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// First read triggers seedGrandfatheredDiscovered(ctx).
	resp := s.DiscoveredToolsView(ctx, "")
	byKey := map[string]proto.DiscoveredToolView{}
	for _, tool := range resp.Tools {
		byKey[tool.Machine+"/"+tool.Launcher] = tool
	}

	// Referenced external tools are auto-grandfathered and enabled.
	for _, tc := range []struct {
		key     string
		wantRef string
	}{
		{"box-a/dsh", "task:rt_demo_001"},
		{"box-a/work-shell", "model_config:assistant"},
		{"box-a/pi-web", "profile:mixed.tier.dev"},
	} {
		tv, ok := byKey[tc.key]
		if !ok {
			t.Fatalf("missing discovered tool %s", tc.key)
		}
		if !tv.Enabled || !tv.AutoGrandfathered {
			t.Errorf("%s: want enabled=true auto_grandfathered=true, got %+v", tc.key, tv)
		}
		if !strings.Contains(tv.Reason, tc.wantRef) || !slices.Contains(tv.References, tc.wantRef) {
			t.Errorf("%s: want reference %q in reason=%q refs=%v", tc.key, tc.wantRef, tv.Reason, tv.References)
		}
	}

	// Zero-ref tools & dormant task reference stay disabled.
	for _, key := range []string{"box-a/provider-a", "box-a/embedded-rt", "box-a/pi", "box-a/claude-desktop", "box-a/codex-app", "box-b/pi", "box-b/provider-b"} {
		tv, ok := byKey[key]
		if !ok {
			t.Fatalf("missing discovered tool %s", key)
		}
		if tv.Enabled || tv.AutoGrandfathered {
			t.Errorf("%s: want disabled, got %+v", key, tv)
		}
	}

	// Explicitly disable dsh via PUT /api/v1/execution/discovered -> must NOT resurrect on subsequent reads!
	rec := request(s, http.MethodPut, "/api/v1/execution/discovered", `{"machine":"box-a","source":"dsh","launcher":"dsh","enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT disable dsh: %d %s", rec.Code, rec.Body.String())
	}
	if s.IsDiscoveredAllowed(ctx, "box-a", proto.Launcher{Name: "dsh", Source: "dsh", Agent: "dsh"}) {
		t.Fatalf("dsh should stay disabled after explicit disable")
	}

	// Explicitly clear all entries via PUT {"enabled":[]} -> must NOT re-seed on subsequent reads!
	rec = request(s, http.MethodPut, "/api/v1/execution/discovered", `{"enabled":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT clear all: %d %s", rec.Code, rec.Body.String())
	}
	for _, l := range []proto.Launcher{
		{Name: "dsh", Source: "dsh", Agent: "dsh"},
		{Name: "pi-web", Source: "pi-files", Agent: "pi"},
		{Name: "work-shell", Source: "zshrc"},
	} {
		if s.IsDiscoveredAllowed(ctx, "box-a", l) {
			t.Errorf("%s resurrected after explicit clear", l.Name)
		}
	}
}

func TestDiscoveredHiddenTakesPrecedenceAndWildcardOverride(t *testing.T) {
	s, _ := discoveredTestService(t)
	ctx := context.Background()

	// Enable source "dsh" on all machines via wildcard "*".
	rec := request(s, http.MethodPut, "/api/v1/execution/discovered", `{"machine":"*","source":"dsh","enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT wildcard dsh: %d %s", rec.Code, rec.Body.String())
	}
	dshL := proto.Launcher{Name: "dsh", Source: "dsh", Agent: "dsh"}
	provA := proto.Launcher{Name: "provider-a", Source: "dsh", Agent: "dsh"}
	provB := proto.Launcher{Name: "provider-b", Source: "dsh", Agent: "dsh"}
	if !s.IsDiscoveredAllowed(ctx, "box-a", dshL) || !s.IsDiscoveredAllowed(ctx, "box-a", provA) || !s.IsDiscoveredAllowed(ctx, "box-b", provB) {
		t.Fatalf("wildcard source=dsh should enable dsh and sub-providers on all machines")
	}

	// Disable provider-a specifically on box-a: exact deny overrides wildcard allow.
	rec = request(s, http.MethodPut, "/api/v1/execution/discovered", `{"machine":"box-a","source":"dsh","launcher":"provider-a","enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT disable box-a provider-a: %d %s", rec.Code, rec.Body.String())
	}
	if s.IsDiscoveredAllowed(ctx, "box-a", provA) {
		t.Errorf("box-a provider-a should be denied by specific override")
	}
	if !s.IsDiscoveredAllowed(ctx, "box-a", dshL) || !s.IsDiscoveredAllowed(ctx, "box-b", provB) {
		t.Errorf("other dsh launchers should remain enabled")
	}

	// launchers.hidden has higher priority than opt-in.
	if err := s.host.Store().PutSetting(ctx, LaunchersHiddenKey, []string{"dsh"}); err != nil {
		t.Fatal(err)
	}
	if s.IsDiscoveredAllowed(ctx, "box-a", dshL) {
		t.Errorf("launchers.hidden should take precedence over opt-in")
	}
	view := s.DiscoveredToolsView(ctx, "box-a")
	found := false
	for _, tv := range view.Tools {
		if tv.Launcher == "dsh" {
			found = true
			if !tv.Hidden || tv.Enabled {
				t.Errorf("hidden dsh in discovered view: want hidden=true enabled=false, got %+v", tv)
			}
		}
	}
	if !found {
		t.Fatalf("expected dsh in GET /execution/discovered?machine=box-a")
	}
}

func TestDiscoveredPrunesLegacyHealthRecordsAndRoutes(t *testing.T) {
	s, _ := discoveredTestService(t)
	ctx := context.Background()

	// Seed legacy health records including un-opted-in pi/dsh and Core claude.
	legacy := HealthStore{
		Records: []LauncherHealth{
			{Machine: "box-b", Launcher: "pi", Agent: "pi", State: HealthFailing, Kind: ErrKindAuth, Error: "missing key", CheckedAt: time.Now()},
			{Machine: "box-a", Launcher: "dsh", Agent: "dsh", State: HealthFailing, Kind: ErrKindOther, Error: "broken", CheckedAt: time.Now()},
			{Machine: "box-b", Launcher: "claude", Agent: "claude", State: HealthOK, CheckedAt: time.Now()},
		},
	}
	if err := s.host.Store().PutSetting(ctx, LaunchersHealthKey, legacy); err != nil {
		t.Fatal(err)
	}

	// Reading health records prunes un-opted-in legacy entries while keeping Core claude.
	recs := s.HealthRecords(ctx, "", "")
	if len(recs) != 1 || recs[0].Machine != "box-b" || recs[0].Launcher != "claude" {
		t.Fatalf("expected only Core box-b/claude to remain, got %+v", recs)
	}

	// Opt in box-b/pi, record a failure, then disable via PUT -> pruned immediately!
	rec := request(s, http.MethodPut, "/api/v1/execution/discovered", `{"machine":"box-b","source":"zshrc","launcher":"pi","enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT enable box-b/pi: %d %s", rec.Code, rec.Body.String())
	}
	s.RecordHealth(ctx, "box-b", "pi", HealthResult{Err: "auth failed", Source: HealthSourceCheck})
	if _, ok := s.LauncherHealth(ctx, "box-b", "pi"); !ok {
		t.Fatalf("expected opted-in box-b/pi health record to exist")
	}
	// Populate launcher list cache to verify PUT invalidates it.
	s.ModelsConfigState().LauncherLists.Invalidate("")
	s.ModelsConfigState().LauncherLists.Seed(launcherlist.KeyOf("box-b", ""), json.RawMessage(`{"launchers":[]}`), time.Now(), time.Time{})

	rec = request(s, http.MethodPut, "/api/v1/execution/discovered", `{"machine":"box-b","source":"zshrc","launcher":"pi","enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT disable box-b/pi: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := s.LauncherHealth(ctx, "box-b", "pi"); ok {
		t.Fatalf("disabling box-b/pi must prune its health record immediately")
	}
	cacheLen := s.ModelsConfigState().LauncherLists.Len()
	if cacheLen != 0 {
		t.Errorf("PUT /api/v1/execution/discovered did not invalidate launcher cache (entries=%d)", cacheLen)
	}

	// GET ?machine= filters to the requested machine.
	getRec := request(s, http.MethodGet, "/api/v1/execution/discovered?machine=box-b", "")
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET ?machine=box-b: %d %s", getRec.Code, getRec.Body.String())
	}
	var got proto.DiscoveredToolsResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, tv := range got.Tools {
		if tv.Machine != "box-b" {
			t.Errorf("GET ?machine=box-b returned tool from %q", tv.Machine)
		}
	}

	// Bad payload returns 400.
	badRec := request(s, http.MethodPut, "/api/v1/execution/discovered", `{}`)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty PUT, got %d", badRec.Code)
	}

	// Read-only role gets 403 on PUT.
	roReq := httptest.NewRequest(http.MethodPut, "/api/v1/execution/discovered", strings.NewReader(`{"enabled":[]}`))
	roReq.Header.Set(assistantwire.RoleHeader, "readonly")
	roW := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(roW, roReq)
	if roW.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for readonly PUT, got %d %s", roW.Code, roW.Body.String())
	}
}
