package attentiondecay_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/attentiondecay"
	w "github.com/nwverse/persona/server/internal/assistantwire"
)

type testStore struct {
	facts                 []w.AttentionDecayEvent
	writes, reads, prunes int
	err                   error
}

func (s *testStore) Append(_ context.Context, event w.AttentionDecayEvent) error {
	s.writes++
	if s.err != nil {
		return s.err
	}
	s.facts = append(s.facts, event)
	return nil
}

func (s *testStore) Events(_ context.Context, since, until time.Time) ([]w.AttentionDecayEvent, error) {
	s.reads++
	var out []w.AttentionDecayEvent
	for _, event := range s.facts {
		if !event.At.Before(since) && !event.At.After(until) {
			out = append(out, event)
		}
	}
	return out, s.err
}

func (s *testStore) DeleteBefore(_ context.Context, cutoff time.Time) (int64, error) {
	s.prunes++
	if s.err != nil {
		return 0, s.err
	}
	before := len(s.facts)
	s.facts = slices.DeleteFunc(s.facts, func(event w.AttentionDecayEvent) bool { return event.At.Before(cutoff) })
	return int64(before - len(s.facts)), nil
}

func configFile(t *testing.T, config []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manager.json")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOutcomeFixtures(t *testing.T) {
	data, err := os.ReadFile("../../../../spec/fixtures/attention-decay/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name       string                  `json:"name"`
		Config     json.RawMessage         `json:"config"`
		Now        time.Time               `json:"now"`
		Events     []w.AttentionDecayEvent `json:"events"`
		WantStats  []w.AttentionDecayStats `json:"want_stats"`
		WantWrites int                     `json:"want_writes"`
		WantPruned int64                   `json:"want_pruned"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no fixture cases")
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			ctx := t.Context()
			var now time.Time
			store := &testStore{}
			recorder, err := attentiondecay.Open(configFile(t, tc.Config), store, func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range tc.Events {
				now = event.At.In(time.FixedZone("test", 3600))
				if err := recorder.Record(ctx, event.SourceKey, event.Kind, event.Outcome); err != nil {
					t.Fatal(err)
				}
			}
			wantFacts := tc.Events
			if tc.WantWrites == 0 {
				wantFacts = nil
			}
			if store.writes != tc.WantWrites || !slices.Equal(store.facts, wantFacts) {
				t.Fatalf("writes = %d, stored facts = %+v", store.writes, store.facts)
			}
			now = tc.Now
			checkStats := func() {
				t.Helper()
				got, err := recorder.Stats(ctx)
				if err != nil || !reflect.DeepEqual(got, tc.WantStats) {
					gotJSON, _ := json.Marshal(got)
					wantJSON, _ := json.Marshal(tc.WantStats)
					t.Fatalf("Stats = %s, %v; want %s", gotJSON, err, wantJSON)
				}
			}
			checkStats()
			if store.writes != tc.WantWrites || store.prunes != 0 {
				t.Fatal("Stats mutated the store")
			}
			if got, err := recorder.Prune(ctx); err != nil || got != tc.WantPruned {
				t.Fatalf("Prune = %d, %v; want %d", got, err, tc.WantPruned)
			}
			if got, err := recorder.Prune(ctx); err != nil || got != 0 {
				t.Fatalf("second Prune = %d, %v; want 0", got, err)
			}
			checkStats()
			if tc.WantWrites == 0 && (store.reads != 0 || store.prunes != 0 || len(store.facts) != 0) {
				t.Fatal("disabled recorder touched the store")
			}
		})
	}
}

func TestOpen(t *testing.T) {
	const enabled = `{"assistant":{"attention_decay":true}}`
	var zero attentiondecay.Recorder
	missing, err := attentiondecay.Open(filepath.Join(t.TempDir(), "manager.json"), nil, nil)
	if err != nil || !reflect.DeepEqual(missing, zero) {
		t.Fatalf("missing config must produce an inert recorder: %v", err)
	}
	if err := zero.Record(t.Context(), "", "", ""); err != nil {
		t.Fatalf("disabled recording must be inert: %v", err)
	}
	if _, err := attentiondecay.Open(configFile(t, []byte(enabled)), nil, nil); err == nil {
		t.Fatal("enabled config without a store was accepted")
	}
	bad := configFile(t, []byte(`{"assistant":{"attention_decay":"true"}}`))
	if _, err := attentiondecay.Open(bad, &testStore{}, nil); err == nil {
		t.Fatal("non-boolean flag was accepted")
	}
}

func TestOnlyFixedCategoriesReachStore(t *testing.T) {
	store := &testStore{}
	r, err := attentiondecay.Open(configFile(t, []byte(`{"assistant":{"attention_decay":true}}`)), store, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []w.AttentionDecayEvent{
		{SourceKey: "arbitrary text", Kind: w.NotificationKindNotifyUser, Outcome: w.AttentionDecayPresented},
		{SourceKey: w.AttentionDecaySourceAssistant, Kind: "arbitrary text", Outcome: w.AttentionDecayPresented},
		{SourceKey: w.AttentionDecaySourceAssistant, Kind: w.NotificationKindNotifyUser, Outcome: "arbitrary text"},
	} {
		if err := r.Record(t.Context(), event.SourceKey, event.Kind, event.Outcome); err == nil {
			t.Fatal("Record accepted a non-category string")
		}
	}
	if store.writes != 0 {
		t.Fatal("invalid facts reached the store")
	}
	if err := r.Record(t.Context(), w.AttentionDecaySourceAssistant, w.NotificationKindNotifyUser, w.AttentionDecayPresented); err != nil {
		t.Fatal(err)
	}
	event := store.facts[0]
	event.At = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	data, err := json.Marshal(event)
	const want = `{"source_key":"assistant","kind":"notify_user","outcome":"presented","at":"2026-02-01T00:00:00Z"}`
	if err != nil || string(data) != want {
		t.Fatalf("stored fact fields = %s, %v; want %s", data, err, want)
	}
}

func TestStoreFailuresReachCaller(t *testing.T) {
	failure := errors.New("store unavailable")
	r, err := attentiondecay.Open(configFile(t, []byte(`{"assistant":{"attention_decay":true}}`)), &testStore{err: failure}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Record(t.Context(), w.AttentionDecaySourceAssistant, w.NotificationKindNotifyUser, w.AttentionDecayActed); !errors.Is(err, failure) {
		t.Fatalf("Record error = %v", err)
	}
	if _, err := r.Stats(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("Stats error = %v", err)
	}
	if _, err := r.Prune(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("Prune error = %v", err)
	}
}
