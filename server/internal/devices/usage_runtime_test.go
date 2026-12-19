package devices

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type runtimeUsageStore struct {
	*usageMemStore
	saved []db.UsageWrite
}

func (s *runtimeUsageStore) AddUsage(_ context.Context, m string, b []proto.UsageBucket) error {
	s.saved = append(s.saved, db.UsageWrite{Machine: m, Buckets: b, Add: true})
	return nil
}

type runtimeUsageBatchStore struct{ *runtimeUsageStore }

func (s *runtimeUsageBatchStore) PutUsages(_ context.Context, w []db.UsageWrite) ([]error, error) {
	s.saved = append(s.saved, w...)
	return nil, nil
}

func TestRuntimeUsageCrossesProcessingMinute(t *testing.T) {
	store := &runtimeUsageStore{usageMemStore: &usageMemStore{memStore: newMemStore(), done: make(chan struct{}, 2)}}
	d := New(Options{Hub: &fakeHost{}, Store: store})
	now := time.Now().Truncate(time.Minute)
	bucket := proto.UsageBucket{Minute: now.Add(-usageNodeWindow).Unix(), Model: "m", Agent: "grok", Output: 5, Requests: 1}
	data, err := json.Marshal(map[string]any{"add": true, "buckets": []proto.UsageBucket{bucket}})
	if err != nil {
		t.Fatal(err)
	}
	d.onUsage("box", data, now.Add(55*time.Second))
	d.onUsage("box", data, now.Add(time.Minute))
	d.saveUsage(context.Background(), store, []usageWrite{<-d.usageWrites, <-d.usageWrites})
	live := d.usage.buckets("box")
	if len(live) != 1 || live[0].Output != 10 || live[0].Requests != 2 {
		t.Fatalf("live boundary totals: %+v", live)
	}
	if len(store.saved) != 2 || store.saved[0].Buckets[0] != bucket || store.saved[1].Buckets[0] != bucket {
		t.Fatalf("stored boundary writes: %+v", store.saved)
	}
}

func TestRuntimeUsageAddSurvivesFull(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	for _, batch := range []bool{false, true} {
		s := &runtimeUsageStore{usageMemStore: &usageMemStore{memStore: newMemStore(), done: make(chan struct{}, 8)}}
		var st Store = s
		if batch {
			st = &runtimeUsageBatchStore{s}
		}
		d := New(Options{Hub: &fakeHost{}, Store: st})
		b := func(agent string, out int64) proto.UsageBucket {
			return proto.UsageBucket{Minute: now.Unix(), Model: "m", Agent: agent, Output: out, Requests: 1}
		}
		send := func(add, full bool, bs ...proto.UsageBucket) {
			p, _ := json.Marshal(map[string]any{"add": add, "full": full, "buckets": bs, "load": 4, "cpus": 2, "launchers": true})
			d.onUsage("box", p, now)
		}
		send(false, true, b("claude", 50), b("", 100))
		send(true, false, b("grok", 10))
		send(true, false, b("grok", 20))
		send(false, true, b("claude", 5))
		got := d.usage.buckets("box")
		var total int64
		for _, x := range got {
			total += x.Output
		}
		if total != 35 || len(got) != 2 {
			t.Fatalf("full erased runtime deltas: %+v", got)
		}
		send(true, true, b("grok", 1000))
		if len(d.usageWrites) != 4 {
			t.Fatal("accepted mixed full/add")
		}
		var writes []usageWrite
		for len(d.usageWrites) > 0 {
			writes = append(writes, <-d.usageWrites)
		}
		d.saveUsage(context.Background(), d.usageStore(), writes)
		if batch {
			if len(s.saved) != 4 || !s.saved[1].Add || s.saved[0].Add || s.saved[3].ReplaceFrom.IsZero() {
				t.Fatalf("batch flags lost: %+v", s.saved)
			}
		} else {
			if len(s.saved) != 2 || !s.saved[0].Add || !s.saved[1].Add {
				t.Fatalf("fallback lost deltas: %+v", s.saved)
			}
		}
	}
}

func TestUsageWindowsAnswerAttachesPerMachineAgyLaunchers(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)
	accounts := []proto.UsageAccount{
		{
			ID:        "agy-a",
			Provider:  "antigravity",
			Name:      "Account A",
			Local:     true,
			Machines:  []string{"DevBox"},
			SampledAt: now,
			Windows:   []proto.UsageWindow{{Label: "7d", WindowMinutes: 10080, UsedPercent: 35, ResetsAt: &reset, Model: "Gemini Models"}},
			LocalReadings: []proto.UsageAccount{
				{Origin: "box1/source/runtime:agy:acct-a", CodexAccountKey: "acct-a"},
				{Origin: "box1/source/" + proto.AgyLauncherUsageSource("agy-acct-a"), MachineLaunchers: map[string][]string{"box1": {"agy-acct-a"}}},
			},
		},
		{
			ID:        "agy-b",
			Provider:  "antigravity",
			Name:      "Account B",
			Local:     true,
			Machines:  []string{"DevBox"},
			SampledAt: now,
			Windows:   []proto.UsageWindow{{Label: "7d", WindowMinutes: 10080, UsedPercent: 99, ResetsAt: &reset, Model: "Gemini Models"}},
			LocalReadings: []proto.UsageAccount{
				{Origin: "box1/source/" + proto.AgyLauncherUsageSource("agy-acct-b"), MachineLaunchers: map[string][]string{"box1": {"agy-acct-b"}}},
			},
		},
		{
			ID:        "agy-legacy-hashed",
			Provider:  "antigravity",
			Name:      "Legacy Hashed",
			Local:     true,
			Machines:  []string{"DevBox"},
			SampledAt: now,
			Windows:   []proto.UsageWindow{{Label: "7d", WindowMinutes: 10080, UsedPercent: 50, ResetsAt: &reset, Model: "Gemini Models"}},
			LocalReadings: []proto.UsageAccount{
				// Older node without UsageNodeAccount.Launchers must not expose raw SHA-256 digests as launcher names.
				{Origin: "box1/source/" + proto.AgyLauncherUsageSource("agy-old")},
			},
		},
		{
			ID:        "codex-1",
			Provider:  "codex",
			Name:      "Codex Pro",
			Local:     true,
			Machines:  []string{"DevBox"},
			SampledAt: now,
			Windows:   []proto.UsageWindow{{Label: "7d", WindowMinutes: 10080, UsedPercent: 40, ResetsAt: &reset}},
			LocalReadings: []proto.UsageAccount{
				{Origin: "box1/source/codex-home-hash"},
			},
		},
	}

	ans := usageWindowsAnswer(accounts, nil, now)
	got := ans["accounts"].([]proto.UsageAccount)
	if len(got) != 4 {
		t.Fatalf("accounts len = %d, want 4", len(got))
	}
	wantA := map[string][]string{"box1": {"agy", "agy-acct-a"}}
	if !reflect.DeepEqual(got[0].MachineLaunchers, wantA) {
		t.Fatalf("account A machine_launchers = %#v, want %#v", got[0].MachineLaunchers, wantA)
	}
	wantB := map[string][]string{"box1": {"agy-acct-b"}}
	if !reflect.DeepEqual(got[1].MachineLaunchers, wantB) {
		t.Fatalf("account B machine_launchers = %#v, want %#v", got[1].MachineLaunchers, wantB)
	}
	if got[2].MachineLaunchers != nil {
		t.Fatalf("legacy hashed account machine_launchers = %#v, want nil", got[2].MachineLaunchers)
	}
	if got[3].MachineLaunchers != nil {
		t.Fatalf("codex account machine_launchers = %#v, want nil", got[3].MachineLaunchers)
	}
	// Cached input slice must not be mutated in place.
	if accounts[0].MachineLaunchers != nil {
		t.Fatalf("input account mutated: %#v", accounts[0].MachineLaunchers)
	}
}
