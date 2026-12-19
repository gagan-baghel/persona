package models

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

// What the root's tests of model profiles, model runs, purpose circuits, permission modes and profile trials reach of
// the root's fake hub, store and test kit, for the component on serviceHost (#7891). Each answers as the root's does
// for the Service those tests build. The names end in L3 where another batch may copy the same root helper.

// syncTrialsL3 runs dispatch trials in place for the rest of t, as every root package test does (the root's
// profile_trial_test.go makes StartTrial synchronous in its init), so their rows are there to read; t's end puts back
// what ran them before.
func syncTrialsL3(t *testing.T) {
	t.Helper()
	old := StartTrial
	StartTrial = func(f func()) { f() }
	t.Cleanup(func() { StartTrial = old })
}

// memStoreL3 is the root's memStore as the models reach it: platformtest.MemStore with the in-memory
// ModelRoutingTrialSummaries the root's profile_trial_test.go gives memStore, which mirrors db.DB's. Of the methods
// the root's memStore has and platformtest.MemStore lacks, that is the only one the models ask a store for (the
// model profiles' view counts each profile's trials with it), so every moved test's store is one of these.
type memStoreL3 struct{ *platformtest.MemStore }

func newMemStoreL3() *memStoreL3 { return &memStoreL3{&platformtest.MemStore{}} }

// ModelRoutingTrialSummaries mirrors db.DB.ModelRoutingTrialSummaries in memory (the root's memStore method).
func (m *memStoreL3) ModelRoutingTrialSummaries(_ context.Context, since time.Time) ([]db.ModelRoutingTrialSummary, error) {
	routing := m.ModelRoutings()
	decisionKey := func(r db.ModelRoutingRow) string {
		if r.SessionID != "" {
			return "s:" + r.SessionID
		}
		return fmt.Sprintf("r:%s:%s:%d:%d", r.TodoID, r.PlanID, r.TaskIndex, r.At.UnixNano())
	}
	activeByKey := map[string]db.ModelRoutingRow{}
	for _, r := range routing {
		if r.Active && !r.At.Before(since.Add(-time.Minute)) {
			activeByKey[decisionKey(r)] = r
		}
	}
	type profKey struct{ profile, decision string }
	trials := map[profKey]db.ModelRoutingRow{}
	for _, r := range routing {
		if !r.Active && !r.At.Before(since) {
			trials[profKey{r.ProfileID, decisionKey(r)}] = r
		}
	}
	counts := map[string]*db.ModelRoutingTrialSummary{}
	for _, r := range trials {
		sum := counts[r.ProfileID]
		if sum == nil {
			sum = &db.ModelRoutingTrialSummary{ProfileID: r.ProfileID}
			counts[r.ProfileID] = sum
		}
		sum.Dispatches++
		if a, ok := activeByKey[decisionKey(r)]; ok && (r.Launcher != a.Launcher || r.Model != a.Model) {
			sum.WouldSwitch++
		}
	}
	out := make([]db.ModelRoutingTrialSummary, 0, len(counts))
	for _, sum := range counts {
		out = append(out, *sum)
	}
	slices.SortFunc(out, func(a, b db.ModelRoutingTrialSummary) int { return cmp.Compare(a.ProfileID, b.ProfileID) })
	return out, nil
}

// modelServiceL3 is the root's modelService: modelService's component and host, on a memStoreL3 as the root's is on
// a downStore over its memStore (which none of these tests makes fail); st is the MemStore under it, for the helpers
// that take one.
func modelServiceL3(t *testing.T) (*Component, *serviceHost, *platformtest.MemStore) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.ownModels = true
	st := newMemStoreL3()
	return newServiceOn(t, f, st), f, st.MemStore
}

// GatewayPool is the root's gatewayPool (gateway_quota_wait.go) for these tests' Service: off when the admission
// setting as saved turns the gate off, else an admission group's own valid pool for launcher, else its channel's.
func (h *serviceHost) GatewayPool(ctx context.Context, launcher string) (GatewayQuotaPool, bool) {
	groups, on := h.AdmissionLauncherGroups(ctx)
	if !on {
		return GatewayQuotaPool{}, false
	}
	if group, ok := LauncherGroupOf(groups, launcher); ok && group.QuotaPool != nil && group.QuotaPool.Valid() {
		return *group.QuotaPool, true // an admission group's own pool wins over its channel's
	}
	return h.c.ChannelQuotaOf(ctx, launcher)
}

// LogicalLiveTarget is the root's logicalLiveTarget for these tests' Service: its device layer, when a test gives it
// one, is a fake and not the logical devices, so no machine is redirected to another.
func (h *serviceHost) LogicalLiveTarget(string) (string, string, bool) { return "", "", false }

// runDevsL3 is the root's viaDevs with run set (testkit_models): a device layer whose machine "server" answers
// model.run with "answer to <prompt>" (or text), the model "m-run" and usage, or with err, and keeps each run's params.
type runDevsL3 struct {
	viaDevs
	saw   []proto.ModelRunParams
	usage ai.Usage
	text  string // the run's answer, "": "answer to <prompt>"
}

func (d *runDevsL3) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	if method != proto.MethodModelRun || id != "server" {
		return nil, fmt.Errorf("unexpected %s on %s", method, id)
	}
	var p proto.ModelRunParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	d.saw = append(d.saw, p)
	if d.err != nil {
		return nil, d.err
	}
	return json.Marshal(proto.ModelRunAnswer{Text: cmp.Or(d.text, "answer to "+p.Prompt), Model: "m-run", Usage: d.usage})
}

// fleetDevsL3 is the root's fleetDevs (testkit_fleet) as the models reach it, with no machine of its own: it knows no
// machine and calls none, and answers the usage accounts it is given (what fleetDevs{accounts: …} answers).
type fleetDevsL3 struct {
	mu       sync.Mutex
	accounts []proto.UsageAccount
}

func (d *fleetDevsL3) Has(string) bool { return false }

func (d *fleetDevsL3) CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, devices.ErrNoMachine
}

func (d *fleetDevsL3) Summary(string) (devices.Summary, bool) { return devices.Summary{}, false }

func (d *fleetDevsL3) Canonical(id string) string { return id }

func (d *fleetDevsL3) ConnectedAt(string) time.Time { return time.Time{} }

func (d *fleetDevsL3) CapacitySnapshot(context.Context) proto.CapacitySnapshot {
	return proto.CapacitySnapshot{}
}

func (d *fleetDevsL3) UsageAccounts(context.Context) []proto.UsageAccount {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]proto.UsageAccount(nil), d.accounts...)
}

func (d *fleetDevsL3) UsageGatewayAccounts() proto.GatewayAccounts { return proto.GatewayAccounts{} }

// UsageGatewaySourceForURL: no gateway source is known (fleetDevs with no gatewayURLs).
func (d *fleetDevsL3) UsageGatewaySourceForURL(string) (string, bool) { return "", false }

// usageStoreL3 is the root's usageStore (testkit_models): the counted calls kept in memory, added up by purpose as
// db.DB does, over the root's memStore.
type usageStoreL3 struct {
	*memStoreL3
	mu    sync.Mutex
	calls []db.ModelCall
}

func (u *usageStoreL3) AddModelCall(_ context.Context, _ time.Time, c db.ModelCall) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls = append(u.calls, c)
	return nil
}

func (u *usageStoreL3) ModelUsageByPurpose(context.Context, time.Time, int) (map[string]db.ModelUsage, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := map[string]db.ModelUsage{}
	for _, c := range u.calls {
		v := out[c.Purpose]
		v.Calls++
		if c.Failed {
			v.Failures++
		}
		v.InputTokens += c.InputTokens
		v.OutputTokens += c.OutputTokens
		v.CacheReadInputTokens += c.CacheReadInputTokens
		v.CacheCreationInputTokens += c.CacheCreationInputTokens
		out[c.Purpose] = v
	}
	return out, nil
}

// needTriageHostL3 is the host whose plugins app names plugins that need triage (the root's fakeHub.needTriage);
// everything else is the host's own answer.
type needTriageHostL3 struct {
	*serviceHost
	names []string
	err   error
}

func (h *needTriageHostL3) AppCall(ctx context.Context, app, method string, params any, out any) error {
	if app != assistantwire.AppPlugins || method != assistantwire.PluginsNeedTriage {
		return h.serviceHost.AppCall(ctx, app, method, params, out)
	}
	if h.err != nil {
		return h.err
	}
	raw, err := json.Marshal(map[string]any{"names": h.names})
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// needTriageL3 has s's plugins app name these plugins as needing triage (setting the root's fakeHub.needTriage).
func needTriageL3(s *Component, names []string) {
	s.host = &needTriageHostL3{serviceHost: s.host.(*serviceHost), names: names}
}

// apiProviderL3 is the root's apiProvider (models_meeting_test): a keyed direct API connection speaking api.
func apiProviderL3(t *testing.T, s *Component, name, api string) StoredLauncher {
	t.Helper()
	key, err := s.SealKey("private-test-key")
	if err != nil {
		t.Fatal(err)
	}
	return StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: name, Kind: "api", API: api,
		BaseURL: "https://" + name + ".example.invalid", Model: name + "-model"}, KeySealed: key}
}

// putTierProfilesL3 is the root's putTierProfiles (testkit_models): two profiles stored (economy in use, unless active
// says otherwise) as a hub that has used them has.
func putTierProfilesL3(t *testing.T, s *Component, active string, economy, performance map[string]ModelTier) {
	t.Helper()
	ctx := context.Background()
	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{
		{ID: "economy", Name: "Economy", Tiers: economy},
		{ID: "performance", Name: "Performance", Tiers: performance},
	}}
	if err := s.host.Store().PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: active}); err != nil {
		t.Fatal(err)
	}
}

// storedTiersL3 is the root's storedTiers (testkit_models): the stored profiles and their state.
func storedTiersL3(t *testing.T, s *Component) (ModelProfiles, ModelProfileState) {
	t.Helper()
	ps, _, err := s.ReadModelProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.ReadModelProfileState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ps, st
}

// tierOfL3 is the root's tierOf (testkit_models): profile's tier in ps.
func tierOfL3(ps ModelProfiles, profile, tier string) (ModelTier, bool) {
	for _, p := range ps.Profiles {
		if p.ID == profile {
			t, ok := p.Tiers[tier]
			return t, ok
		}
	}
	return ModelTier{}, false
}
