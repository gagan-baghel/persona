package tooltelemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/foldadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

func capabilityHTTP(c *Component, changed func(context.Context)) *http.ServeMux {
	catalog, sensitivity := testCapabilityCatalog()
	mux := http.NewServeMux()
	register := func(pattern string, handle http.HandlerFunc) { mux.HandleFunc(pattern, handle) }
	c.Routes(register, func(context.Context) Catalog { return catalog }, sensitivity, changed, Inventory{})
	return mux
}

func testCapabilityCatalog() (Catalog, func() func(string) toolfold.Sensitivity) {
	tools := []proto.Tool{
		{Name: "ask_user", Description: "Ask a question.\nWait for the answer.", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "inbox_move", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "secret_run", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "example_high", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "example_large", Description: strings.Repeat("a", 48<<10), InputSchema: json.RawMessage(`{"type":"object"}`)},
	}
	visibility := &assistantwire.ToolVisibilityPolicies{Roles: map[assistantwire.ToolVisibilityRole]assistantwire.ToolVisibilityRule{
		assistantwire.ToolRoleOrdinary: {Denylist: []string{"ask_user"}},
		assistantwire.ToolRoleLeader:   {Allowlist: []string{"inbox_move"}},
	}}
	return NewCatalog(tools, tools[:3], visibility, true, false, "exclude", tools[3:]), func() func(string) toolfold.Sensitivity {
		return foldadapt.SensitivityFromDeclarations(map[string]string{"example_high": "high"})
	}
}

func apiRequest(mux http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func TestCapabilityInspectManagerRejectsRestrictedCredentials(t *testing.T) {
	mux := capabilityHTTP(nil, nil)
	for header, value := range map[string]string{assistantwire.RoleHeader: "answer", assistantwire.ExtensionHeader: "example-extension"} {
		r := httptest.NewRequest(http.MethodGet, assistantwire.CapabilityInspectPath+"?kind=tool&name=ask_user", nil)
		r.Header.Set(header, value)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: inspection returned %d %s", header, w.Code, w.Body)
		}
	}
}

func TestCapabilityPinningUpdatesAreAtomicAndSceneScoped(t *testing.T) {
	store := testDatabase(t)
	c := New("owner", func() Database { return store }, t.Logf)
	var changes atomic.Int64
	mux := capabilityHTTP(c, func(context.Context) { changes.Add(1) })
	const path = assistantwire.CapabilityPinningPath
	put := func(body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := apiRequest(mux, http.MethodPut, path, body)
		if w.Code != status {
			t.Fatalf("PUT %s returned %d %s, want %d", body, w.Code, w.Body, status)
		}
		return w
	}
	for _, unsafe := range []string{"mcp__persona__secret_run", "example_high"} {
		w := put(`{"updates":[{"kind":"tool","name":"ask_user","mode":"folded"},{"kind":"tool","name":"`+unsafe+`","mode":"pinned"}]}`, http.StatusUnprocessableEntity)
		if !strings.Contains(w.Body.String(), `"code":"sensitive_tool_locked"`) {
			t.Fatalf("S2 rejection for %s: %s", unsafe, w.Body)
		}
	}
	for _, invalid := range []string{
		`{"kind":"other","name":"ask_user","mode":"folded"}`,
		`{"kind":"cli_tool","name":"Bash","mode":"pinned"}`,
		`{"kind":"tool","name":"ask_user","mode":"folded","scene":"agent"}`,
		`{"kind":"tool","name":"ask_user","mode":"always"}`,
		`{"reset_all":true,"updates":[]}`,
		`{"updates":[{"kind":"tool","name":"ask_user","mode":"folded"},{"kind":"tool","name":"ask_user","scene":"*","mode":"pinned"}]}`,
	} {
		put(invalid, http.StatusBadRequest)
	}
	if w := apiRequest(mux, http.MethodGet, path, ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"overrides":[]}` || changes.Load() != 0 {
		t.Fatalf("a rejected request changed pinning: %d %s, refreshes = %d", w.Code, w.Body, changes.Load())
	}
	put(`{"updates":[{"kind":"tool","name":"inbox_move","mode":"pinned"},{"kind":"tool","name":"inbox_move","scene":"space","mode":"folded"},{"kind":"mcp_server","name":"example","mode":"folded"},{"kind":"skill","name":"example","mode":"pinned"}]}`, http.StatusOK)
	plan := func(scene toolfold.Scene) toolfold.Plan {
		return toolfold.Decide(toolfold.NewInput(scene, []string{"inbox_move"}, toolfold.WithFolding(true), c.PinOption(t.Context(), scene)))
	}
	if plan(toolfold.SceneMain).DeferAt(0) || !plan(toolfold.SceneSpace).DeferAt(0) || plan(toolfold.SceneLeader).DeferAt(0) {
		t.Fatal("the wildcard or Space override was applied to the wrong scene")
	}
	put(`{"kind":"tool","name":"inbox_move","scene":"space","mode":"default"}`, http.StatusOK)
	if plan(toolfold.SceneSpace).DeferAt(0) {
		t.Fatal("removing the Space override did not restore its wildcard choice")
	}
	if w := put(`{"reset_all":true}`, http.StatusOK); strings.TrimSpace(w.Body.String()) != `{"overrides":[]}` || changes.Load() != 3 {
		t.Fatalf("reset did not clear all overrides: %s, refreshes = %d", w.Body, changes.Load())
	}
}

func TestCapabilityPinningConcurrentChangesKeepBothChoices(t *testing.T) {
	store := testDatabase(t)
	mux := capabilityHTTP(New("owner", func() Database { return store }, t.Logf), func(context.Context) {})
	var group sync.WaitGroup
	for _, name := range []string{"ask_user", "inbox_move"} {
		group.Go(func() {
			w := apiRequest(mux, http.MethodPut, assistantwire.CapabilityPinningPath, `{"kind":"tool","name":"`+name+`","mode":"pinned"}`)
			if w.Code != http.StatusOK {
				t.Errorf("pin %s returned %d %s", name, w.Code, w.Body)
			}
		})
	}
	group.Wait()
	w := apiRequest(mux, http.MethodGet, assistantwire.CapabilityPinningPath, "")
	var reply assistantwire.CapabilityPinning
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || len(reply.Overrides) != 2 {
		t.Fatalf("concurrent updates lost a choice: %s", w.Body)
	}
}

func TestCapabilityUsageWindowsScenesAndRecommendations(t *testing.T) {
	store := testDatabase(t)
	c := New("owner", func() Database { return store }, t.Errorf)
	now := time.Now()
	record := func(name string, scene toolfold.Scene, folded, failed bool, duration time.Duration, at time.Time) {
		c.Record(assistantwire.CapabilityTool, name, scene, folded, failed, duration, at)
	}
	for i := range 5 {
		record("inbox_move", toolfold.SceneMain, true, i == 0, 20*time.Millisecond, now)
	}
	record("inbox_move", toolfold.SceneMain, false, false, 20*time.Millisecond, now.Add(-time.Hour))
	record("inbox_move", toolfold.SceneMain, false, false, 0, now.AddDate(0, 0, -7))
	record("inbox_move", toolfold.SceneMain, false, false, 0, now.AddDate(0, 0, -30))
	record("example_high", toolfold.SceneMain, true, false, time.Millisecond, now)
	c.Record(assistantwire.CapabilityMCPServer, "example", toolfold.SceneSpace, false, false, 0, now)
	c.Record(assistantwire.CapabilitySkill, "example", toolfold.SceneSpace, false, false, 0, now)
	c.Record(assistantwire.CapabilityCLITool, "Bash", toolfold.SceneSpace, false, false, 4*time.Millisecond, now)
	c.flush(true)
	other := New("other", func() Database { return store }, t.Errorf)
	other.Record(assistantwire.CapabilityTool, "ask_user", toolfold.SceneMain, false, false, 0, now)
	other.flush(true)

	mux := capabilityHTTP(c, func(context.Context) {})
	get := func(query string) assistantwire.CapabilityUsage {
		t.Helper()
		w := apiRequest(mux, http.MethodGet, assistantwire.CapabilityUsagePath+query, "")
		var usage assistantwire.CapabilityUsage
		if err := json.Unmarshal(w.Body.Bytes(), &usage); w.Code != http.StatusOK || err != nil {
			t.Fatalf("GET usage returned %d %s", w.Code, w.Body)
		}
		return usage
	}
	item := func(usage assistantwire.CapabilityUsage, kind assistantwire.CapabilityUsageKind, name string) assistantwire.CapabilityUsageEntry {
		t.Helper()
		i := slices.IndexFunc(usage.Items, func(item assistantwire.CapabilityUsageEntry) bool { return item.Kind == kind && item.Name == name })
		if i < 0 {
			t.Fatalf("%s %s is missing from usage", kind, name)
		}
		return usage.Items[i]
	}
	seven := get("?window=7d&scene=main")
	if seven.Totals.CallsTotal != 7 || seven.LoadingScene != "main" || seven.RecommendedBudgetBytes != toolfold.SceneBudget(toolfold.SceneMain) || seven.EagerContextBytes == 0 {
		t.Fatalf("7-day Main summary = %+v", seven)
	}
	move := item(seven, assistantwire.CapabilityTool, "inbox_move")
	if move.CallsTotal != 6 || move.CallsDirect != 1 || move.CallsFolded != 5 || move.CallsError != 1 ||
		move.FoldRate != 5.0/6 || move.ErrorRate != 1.0/6 || move.AvgDurationMS != 20 || move.LastUsedAt.IsZero() ||
		move.SchemaBytes <= 0 || move.EffectiveState != assistantwire.CapabilityStateFolded || move.Recommendation != assistantwire.CapabilityRecommendPin {
		t.Fatalf("frequently folded tool = %+v", move)
	}
	unused := item(seven, assistantwire.CapabilityTool, "ask_user")
	if unused.CallsTotal != 0 || unused.EffectiveState != assistantwire.CapabilityStateEager || unused.Recommendation != assistantwire.CapabilityRecommendFold ||
		unused.Description != "Ask a question. Wait for the answer." || unused.Visibility != assistantwire.CapabilityVisibilityAllowed {
		t.Fatalf("unused eager tool = %+v", unused)
	}
	if large := item(seven, assistantwire.CapabilityTool, "example_large"); !strings.HasSuffix(large.Description, "...") || len(large.Description) > 160 {
		t.Fatalf("long description was not compacted: %d bytes", len(large.Description))
	}
	locked := item(seven, assistantwire.CapabilityTool, "example_high")
	if !locked.SensitiveLocked || locked.EffectiveState != assistantwire.CapabilityStateFolded || locked.Recommendation != assistantwire.CapabilityRecommendNone || locked.Source != "extension" {
		t.Fatalf("manifest-sensitive tool = %+v", locked)
	}
	ordinary := get("?scene=ordinary")
	locked = item(ordinary, assistantwire.CapabilityTool, "example_high")
	if ordinary.Totals.CallsTotal != 0 || locked.EffectiveState != assistantwire.CapabilityStateExcluded ||
		locked.DefaultState != assistantwire.CapabilityStateExcluded || locked.Visibility != assistantwire.CapabilityVisibilityAllowed {
		t.Fatalf("ordinary scene conflated S2 exclusion with a visibility restriction: %+v", locked)
	}
	for _, scene := range []string{"ordinary", "space", "leader"} {
		row := item(get("?scene="+scene), assistantwire.CapabilityTool, "ask_user")
		if row.EffectiveState != assistantwire.CapabilityStateExcluded || row.Visibility != assistantwire.CapabilityVisibilityDisabled || row.Description != unused.Description {
			t.Fatalf("%s visibility restriction = %+v", scene, row)
		}
	}
	all := get("?window=30d")
	if all.Totals.CallsTotal != 11 || all.Scene != "all" || all.LoadingScene != "all" ||
		all.EagerContextBytes != 0 || all.RecommendedBudgetBytes != 0 || all.BudgetProjection != nil {
		t.Fatalf("30-day all-scenes aggregate = %+v", all)
	}
	if move := item(all, assistantwire.CapabilityTool, "inbox_move"); move.CallsTotal != 7 || move.EffectiveState != assistantwire.CapabilityStateAggregate ||
		move.DefaultState != assistantwire.CapabilityStateAggregate || move.Recommendation != assistantwire.CapabilityRecommendNone ||
		move.PinOverride != assistantwire.CapabilityPinDefault {
		t.Fatalf("aggregate tool summary = %+v", move)
	}
	if cli := item(all, assistantwire.CapabilityCLITool, "Bash"); cli.Source != "cli" || cli.CallsTotal != 1 || cli.CallsDirect != 1 || cli.AvgDurationMS != 4 ||
		cli.Visibility != "" || cli.EffectiveState != assistantwire.CapabilityStateAggregate {
		t.Fatalf("native CLI tool usage = %+v", cli)
	}
	for _, kind := range []assistantwire.CapabilityUsageKind{assistantwire.CapabilityMCPServer, assistantwire.CapabilitySkill} {
		if got := item(all, kind, "example"); got.CallsTotal != 1 || got.EffectiveState != assistantwire.CapabilityStateAggregate {
			t.Fatalf("passively recorded %s = %+v", kind, got)
		}
	}
	if w := apiRequest(mux, http.MethodPut, assistantwire.CapabilityPinningPath, `{"updates":[{"kind":"tool","name":"ask_user","scene":"main","mode":"folded"},{"kind":"tool","name":"inbox_move","mode":"pinned"}]}`); w.Code != http.StatusOK {
		t.Fatalf("PUT pinning returned %d %s", w.Code, w.Body)
	}
	overridden := get("?scene=all")
	if row := item(overridden, assistantwire.CapabilityTool, "ask_user"); row.DefaultState != assistantwire.CapabilityStateAggregate ||
		row.EffectiveState != assistantwire.CapabilityStateAggregate || row.PinOverride != assistantwire.CapabilityPinDefault ||
		row.Recommendation != assistantwire.CapabilityRecommendNone {
		t.Fatalf("aggregate view fabricated a single-scene pin state = %+v", row)
	}
	if row := item(overridden, assistantwire.CapabilityTool, "inbox_move"); row.DefaultState != assistantwire.CapabilityStateAggregate ||
		row.EffectiveState != assistantwire.CapabilityStateAggregate || row.PinOverride != assistantwire.CapabilityPinDefault {
		t.Fatalf("aggregate view fabricated a single-scene pin state = %+v", row)
	}
	// A row for a tool that is no longer registered must not become a zero-call ghost entry.
	ghost := New("owner", func() Database { return store }, t.Errorf)
	ghost.Record(assistantwire.CapabilityTool, "retired_tool", toolfold.SceneMain, true, false, 0, now)
	ghost.flush(true)
	if rows := get("?scene=main").Items; slices.ContainsFunc(rows, func(row assistantwire.CapabilityUsageEntry) bool {
		return row.Kind == assistantwire.CapabilityTool && row.Name == "retired_tool"
	}) {
		t.Fatal("a retired tool row polluted the catalog")
	}
	for _, query := range []string{"?window=14d", "?scene=guest"} {
		if w := apiRequest(mux, http.MethodGet, assistantwire.CapabilityUsagePath+query, ""); w.Code != http.StatusBadRequest {
			t.Fatalf("GET usage %s returned %d", query, w.Code)
		}
	}
}
