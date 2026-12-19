//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type profileQuotaFleet struct {
	fleetDevs                            *fleetDevs
	usageReads, capacityReads, nodeCalls atomic.Int32
}

func (d *profileQuotaFleet) devs() *devsOver {
	o := overDevs(d.fleetDevs)
	o.usageAccounts, o.capacitySnapshot, o.callNode = d.UsageAccounts, d.CapacitySnapshot, d.CallNode
	return o
}

func (d *profileQuotaFleet) UsageAccounts(ctx context.Context) []proto.UsageAccount {
	d.usageReads.Add(1)
	return d.fleetDevs.UsageAccounts(ctx)
}

func (d *profileQuotaFleet) CapacitySnapshot(ctx context.Context) proto.CapacitySnapshot {
	d.capacityReads.Add(1)
	return d.fleetDevs.CapacitySnapshot(ctx)
}

func (d *profileQuotaFleet) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	d.nodeCalls.Add(1)
	return d.fleetDevs.CallNode(ctx, id, method, params)
}

func profileQuotaToolText(t *testing.T, s *Service, name string, args any) string {
	t.Helper()
	res := profileMCPCall(t, s, "main", name, args, true, false)
	if res.IsError || len(res.Content) != 1 {
		t.Fatalf("%s: %+v", name, res)
	}
	return res.Content[0].Text
}

func requireProfileQuotaWarnings(t *testing.T, got, want string) {
	t.Helper()
	var profile struct {
		Warnings json.RawMessage `json:"quota_warnings"`
	}
	if err := json.Unmarshal([]byte(got), &profile); err != nil {
		t.Fatalf("decode profile: %v", err)
	}
	if string(profile.Warnings) != want {
		t.Errorf("quota_warnings = %s, want %s", profile.Warnings, want)
	}
}

func TestModelProfileQuotaWarningsStaySilent(t *testing.T) {
	now := time.Now()
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	for _, tc := range []struct {
		name      string
		used      float64
		reset     *time.Time
		stale     bool
		staleAt   *time.Time
		cacheMiss bool
	}{
		{name: "healthy", used: 5, reset: &future},
		{name: "unknown", used: 100},
		{name: "expired window", used: 100, reset: &past},
		{name: "stale sample", used: 100, reset: &future, stale: true},
		{name: "expired sample", used: 100, reset: &future, staleAt: &past},
		{name: "cold or expired cache", cacheMiss: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, st := modelService(t)
			d := &profileQuotaFleet{fleetDevs: profileToolsDevices(s)}
			s.devs = d.devs()
			putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "coding", Agent: "codex"}})
			storeProfiles(t, st, models.ModelProfile{ID: "daily", Name: "Daily", Tiers: map[string]models.ModelTier{
				"coding": {Launcher: "coding", Model: "test-model"},
			}})
			d.fleetDevs.capacity = proto.CapacitySnapshot{Providers: []proto.ProviderCapacity{{Provider: "codex", Accounts: 1}}}
			// The devices cache returns no rows for either a cold or an expired cache.
			if !tc.cacheMiss {
				d.fleetDevs.accounts = []proto.UsageAccount{{
					Provider: "codex", Stale: tc.stale, StaleAt: tc.staleAt, MachineIDs: []wireids.MachineID{"server"},
					Windows: []proto.UsageWindow{{Label: "5h", UsedPercent: tc.used, ResetsAt: tc.reset}},
				}}
			}
			view := profilesOf(t, s)
			for _, tool := range []struct {
				name string
				args map[string]string
				want any
			}{
				{"model_profiles_list", map[string]string{}, view},
				{"model_profile_get", map[string]string{"id": "daily"}, view.Profiles[0]},
			} {
				want, err := json.Marshal(tool.want)
				if err != nil {
					t.Fatal(err)
				}
				before := d.usageReads.Load()
				if got := profileQuotaToolText(t, s, tool.name, tool.args); got != string(want) {
					t.Fatalf("%s changed the original JSON:\ngot  %s\nwant %s", tool.name, got, want)
				}
				if got := d.usageReads.Load() - before; got != 1 {
					t.Fatalf("%s read usage %d times, want 1", tool.name, got)
				}
			}
			if capacity, calls := d.capacityReads.Load(), d.nodeCalls.Load(); capacity != 0 || calls != 0 {
				t.Errorf("local subscription read capacity %d times and called nodes %d times, want neither", capacity, calls)
			}
		})
	}
}

func TestModelProfileQuotaWarnings(t *testing.T) {
	ctx := context.Background()
	s, _, st := modelService(t)
	d := &profileQuotaFleet{fleetDevs: profileToolsDevices(s)}
	d.fleetDevs.add("other", "Other")
	s.devs = d.devs()
	putLaunchers(t, s,
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "agy", Agent: "agy"}},
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "claude", Agent: "claude"}},
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "codex", Agent: "codex"}},
	)
	ordered := models.CandidatePolicyOrdered
	storeProfiles(t, st,
		models.ModelProfile{ID: "primary", Name: "Primary", Tiers: map[string]models.ModelTier{
			"interactive": {Launcher: "agy", Model: "alpha", CandidatePolicy: ordered},
			"backup":      {Launcher: "agy", Model: "beta", CandidatePolicy: ordered},
			"batch": {Candidates: []models.TierCandidate{
				{Launcher: "agy", Model: "beta"}, {Launcher: "claude"}, {Launcher: "agy", Model: "gamma"},
			}},
		}},
		models.ModelProfile{ID: "saved", Name: "Saved", Tiers: map[string]models.ModelTier{
			"weekly": {Launcher: "codex", Model: "test-model", CandidatePolicy: ordered},
		}},
		models.ModelProfile{ID: "healthy", Name: "Healthy", Tiers: map[string]models.ModelTier{
			"coding": {Launcher: "agy", Model: "gamma"},
		}},
	)
	if err := st.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "primary"}); err != nil {
		t.Fatal(err)
	}
	// Exercise UTC conversion and preserve the precision of the source timestamp.
	now := time.Now().In(time.FixedZone("test", 3*60*60))
	short := now.Truncate(time.Second).Add(4*time.Hour + 123456789*time.Nanosecond)
	long := short.Add(24 * time.Hour)
	d.fleetDevs.accounts = []proto.UsageAccount{
		{Provider: "antigravity", MachineIDs: []wireids.MachineID{"server"}, Windows: []proto.UsageWindow{
			{Label: "5h", Model: "alpha", UsedPercent: 86, ResetsAt: &short},
			{Label: "5h", Model: "beta", UsedPercent: 68, ResetsAt: &short},
			{Label: "5h", Model: "gamma", UsedPercent: 5, ResetsAt: &short},
		}},
		{Provider: "claude", MachineIDs: []wireids.MachineID{"server"}, Windows: []proto.UsageWindow{
			{Label: "7d", UsedPercent: 100, ResetsAt: &long},
		}},
		{Provider: "codex", MachineIDs: []wireids.MachineID{"server"}, Windows: []proto.UsageWindow{
			{Label: "7d", UsedPercent: 91, ResetsAt: &long},
		}},
		{Provider: "antigravity", MachineIDs: []wireids.MachineID{"other"}, Windows: []proto.UsageWindow{
			{Label: "5h", UsedPercent: 5, ResetsAt: &short},
		}},
	}
	before, puts := profileStoreSnapshot(st.memStore)
	list := profileQuotaToolText(t, s, "model_profiles_list", struct{}{})
	var result struct {
		Profiles []json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(list), &result); err != nil || len(result.Profiles) != 3 {
		t.Fatalf("list: %s, err=%v", list, err)
	}
	if got := d.usageReads.Load(); got != 1 {
		t.Errorf("list read usage %d times, want 1", got)
	}
	wants := map[string]string{
		"primary": `{"batch":[{"launcher":"agy","model":"beta","percent":0,"recovers_at":"` + short.Add(-time.Hour).UTC().Format(time.RFC3339Nano) +
			`","basis":"pace_headroom","used_percent":68,"remaining_percent":32,"pace_deficit_pp":51},{"launcher":"claude","percent":0,"recovers_at":"` + long.UTC().Format(time.RFC3339Nano) +
			`","basis":"pace_headroom","used_percent":100,"remaining_percent":0,"pace_deficit_pp":25}],"interactive":[{"launcher":"agy","model":"alpha","percent":0,"recovers_at":"` + short.UTC().Format(time.RFC3339Nano) + `","basis":"reserve_headroom","used_percent":86,"remaining_percent":14}]}`,
		"saved": `{"weekly":[{"launcher":"codex","model":"test-model","percent":0,"recovers_at":"` + long.UTC().Format(time.RFC3339Nano) + `","basis":"reserve_headroom","used_percent":91,"remaining_percent":9}]}`,
	}
	for _, raw := range result.Profiles {
		var profile struct {
			ID       string          `json:"id"`
			Warnings json.RawMessage `json:"quota_warnings"`
		}
		if err := json.Unmarshal(raw, &profile); err != nil {
			t.Fatal(err)
		}
		if got, want := string(profile.Warnings), wants[profile.ID]; got != want {
			t.Errorf("%s warnings: got %s, want %s", profile.ID, got, want)
		}
		if got := profileQuotaToolText(t, s, "model_profile_get", map[string]string{"id": profile.ID}); got != string(raw) {
			t.Errorf("get changed the list's %s profile shape:\ngot  %s\nwant %s", profile.ID, got, raw)
		}
	}
	if got := d.usageReads.Load(); got != 4 {
		t.Errorf("list and 3 drill-downs read usage %d times, want 4", got)
	}

	got, err := s.toolModelProfile(ctx, "", "main", "model_profiles_list", json.RawMessage(`{}`))
	if err != nil || got != list {
		t.Errorf("fallback to the configured machine: %s, err=%v", got, err)
	}
	got, err = s.toolModelProfile(ctx, "other", "main", "model_profiles_list", json.RawMessage(`{}`))
	if err != nil || strings.Contains(got, `"quota_warnings"`) {
		t.Errorf("healthy caller saw the default machine's warnings: %s, err=%v", got, err)
	}
	if got := d.usageReads.Load(); got != 6 {
		t.Errorf("tool calls read usage %d times, want 6", got)
	}
	w := request(s, http.MethodGet, "/api/v1/model-profiles", "")
	if w.Code != http.StatusOK || w.Body.String() != got+"\n" || d.usageReads.Load() != 6 {
		t.Errorf("HTTP profile contract changed: %d %s, %d usage reads", w.Code, w.Body, d.usageReads.Load())
	}
	requireProfileStoreUnchanged(t, st.memStore, before, puts)
}

func TestModelProfileQuotaWarningsWithoutCurrentRecovery(t *testing.T) {
	s, _, st := modelService(t)
	d := &profileQuotaFleet{fleetDevs: profileToolsDevices(s)}
	s.devs = d.devs()
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "gateway", Agent: "claude", BaseURL: "https://example.com",
	}})
	storeProfiles(t, st, models.ModelProfile{ID: "daily", Name: "Daily", Tiers: map[string]models.ModelTier{
		"coding": {Launcher: "gateway"},
	}})
	d.fleetDevs.capacity = proto.CapacitySnapshot{Providers: []proto.ProviderCapacity{{Provider: "claude", Accounts: 1}}}
	args := map[string]string{"id": "daily"}
	past := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		name string
		at   *time.Time
	}{{"missing", nil}, {"past", &past}} {
		t.Run(tc.name, func(t *testing.T) {
			d.fleetDevs.capacity.Providers[0].EarliestRecovery = tc.at
			got := profileQuotaToolText(t, s, "model_profile_get", args)
			requireProfileQuotaWarnings(t, got, `{"coding":[{"launcher":"gateway","percent":0,"basis":"capacity"}]}`)
		})
	}
	if usage, capacity, calls := d.usageReads.Load(), d.capacityReads.Load(), d.nodeCalls.Load(); usage != 2 || capacity != 2 || calls != 0 {
		t.Errorf("custom gateway: usage reads=%d, capacity reads=%d, node calls=%d, want 2, 2, 0", usage, capacity, calls)
	}
}

func TestModelProfileQuotaWarningsFromPoolInventory(t *testing.T) {
	s, _, st := modelService(t)
	d := &profileQuotaFleet{fleetDevs: profileToolsDevices(s)}
	s.devs = d.devs()
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gateway", Agent: "claude"}})
	withLauncherGroups(s, models.LauncherGroup{Name: "shared", Launchers: []string{"gateway"}, Cap: 2,
		QuotaPool: &models.GatewayQuotaPool{Source: "pool-a", Provider: "claude"}})
	storeProfiles(t, st, models.ModelProfile{ID: "daily", Name: "Daily", Tiers: map[string]models.ModelTier{
		"coding": {Launcher: "gateway"},
	}})
	// The inventory alone knows the accounts' availability; neither has usage windows.
	cool := time.Now().In(time.FixedZone("test", 3*60*60)).Truncate(time.Second).Add(time.Hour + 123456789*time.Nanosecond)
	d.fleetDevs.gateways = proto.GatewayAccounts{Accounts: []proto.GatewayAccount{
		{Source: "pool-a", Provider: "claude", Status: "cooldown", CooldownUntil: &cool},
		{Source: "pool-a", Provider: "claude", Status: "exhausted"},
		{Source: "pool-b", Provider: "claude", Status: "active", Schedulable: true},
	}}
	got := profileQuotaToolText(t, s, "model_profile_get", map[string]string{"id": "daily"})
	requireProfileQuotaWarnings(t, got, `{"coding":[{"launcher":"gateway","percent":0,"recovers_at":"`+
		cool.UTC().Format(time.RFC3339Nano)+`","basis":"capacity"}]}`)
	if usage, capacity, calls := d.usageReads.Load(), d.capacityReads.Load(), d.nodeCalls.Load(); usage != 1 || capacity != 0 || calls != 0 {
		t.Errorf("quota pool: usage reads=%d, capacity reads=%d, node calls=%d, want 1, 0, 0", usage, capacity, calls)
	}
}

func TestModelProfileQuotaWarningsAntigravityFamilies(t *testing.T) {
	s, _, st := modelService(t)
	d := &profileQuotaFleet{fleetDevs: profileToolsDevices(s)}
	s.devs = d.devs()
	putRcLaunchers(t, s, map[string][]proto.Launcher{
		"server": {{Name: "agy", Agent: "agy", QuotaScope: proto.RuntimeQuotaScope("agy", "agy")}},
	})
	storeProfiles(t, st, models.ModelProfile{ID: "daily", Name: "Daily", Tiers: map[string]models.ModelTier{
		"coding": {CandidatePolicy: models.CandidatePolicyOrdered, Candidates: []models.TierCandidate{
			{Launcher: "agy", Model: "gemini-4-neon"}, {Launcher: "agy", Model: "claude-opus-5-5"}, {Launcher: "agy", Model: "gpt-6"},
		}},
	}})
	reset := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	warning := func(model string) string {
		return `{"launcher":"agy","model":"` + model + `","percent":0,"recovers_at":"` + reset.Format(time.RFC3339Nano) + `","basis":"reserve_headroom","used_percent":100,"remaining_percent":0}`
	}
	for _, tc := range []struct {
		name                  string
		geminiUsed, thirdUsed float64
		want                  string
	}{
		{"only third-party exhausted", 10, 100, warning("claude-opus-5-5") + "," + warning("gpt-6")},
		{"only Gemini exhausted", 100, 10, warning("gemini-4-neon")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d.fleetDevs.accounts = []proto.UsageAccount{{
				Provider: "antigravity", Local: true, Origin: "server/source/runtime:agy", MachineIDs: []wireids.MachineID{"server"},
				Windows: []proto.UsageWindow{
					{Label: "5h", Model: "Gemini models", UsedPercent: tc.geminiUsed, ResetsAt: &reset},
					{Label: "5h", Model: "Third-party", UsedPercent: tc.thirdUsed, ResetsAt: &reset},
				},
			}}
			got := profileQuotaToolText(t, s, "model_profile_get", map[string]string{"id": "daily"})
			requireProfileQuotaWarnings(t, got, `{"coding":[`+tc.want+`]}`)
			// An empty caller machine must still resolve the configured machine's scoped reading.
			fallback, err := s.toolModelProfile(t.Context(), "", "main", "model_profile_get", json.RawMessage(`{"id":"daily"}`))
			if err != nil || fallback != got {
				t.Errorf("fallback to the configured machine: %s, err=%v", fallback, err)
			}
		})
	}
	if calls := d.nodeCalls.Load(); calls != 0 {
		t.Errorf("family lookup called nodes %d times, want none", calls)
	}
}
