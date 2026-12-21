//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type fakeExternalWatchInboxStore struct {
	mu      sync.Mutex
	watches map[w.ExternalWatchID]w.ExternalWatch
	hits    map[string]bool
}

func newFakeExternalWatchInboxStore(watches ...w.ExternalWatch) *fakeExternalWatchInboxStore {
	st := &fakeExternalWatchInboxStore{
		watches: map[w.ExternalWatchID]w.ExternalWatch{},
		hits:    map[string]bool{},
	}
	for _, watch := range watches {
		st.watches[watch.ID] = watch
	}
	return st
}

func (f *fakeExternalWatchInboxStore) hitKey(id w.ExternalWatchID, key string) string {
	return string(id) + "\x00" + key
}

func (f *fakeExternalWatchInboxStore) ClaimExternalWatchHit(_ context.Context, id w.ExternalWatchID, eventKey string, now time.Time) (w.ExternalWatch, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.watches[id]
	if !ok || cur.Status != w.ExternalWatchActive {
		return w.ExternalWatch{}, false, nil
	}
	k := f.hitKey(id, eventKey)
	if f.hits[k] {
		return cur, false, nil
	}
	f.hits[k] = true
	cur.TriggerCount++
	cur.LastTriggeredAt = now.UTC()
	if cur.OneShot {
		cur.Status = w.ExternalWatchCompleted
	}
	f.watches[id] = cur
	return cur, true, nil
}

func (f *fakeExternalWatchInboxStore) ReleaseExternalWatchHit(_ context.Context, id w.ExternalWatchID, eventKey string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, ok := f.watches[id]
	if !ok {
		return nil
	}
	k := f.hitKey(id, eventKey)
	if !f.hits[k] {
		return nil
	}
	delete(f.hits, k)
	if cur.TriggerCount > 0 {
		cur.TriggerCount--
	}
	if cur.OneShot && cur.Status == w.ExternalWatchCompleted {
		cur.Status = w.ExternalWatchActive
	}
	cur.UpdatedAt = now.UTC()
	f.watches[id] = cur
	return nil
}

func (f *fakeExternalWatchInboxStore) ConfiguredExternalRefs(context.Context, []w.ExternalRef) ([]w.ExternalRef, error) {
	return nil, nil
}
func (f *fakeExternalWatchInboxStore) ExternalInboxCaptureRefs(context.Context, []w.ExternalRef) ([]w.ExternalRef, []w.ExternalRef, error) {
	return nil, nil, nil
}
func (f *fakeExternalWatchInboxStore) SaveExternalInboxItems(context.Context, []db.InboxRow, []w.ExternalInboxEvent, time.Time) error {
	return nil
}
func (f *fakeExternalWatchInboxStore) ClaimLegacyExternalInbox(context.Context, []w.ExternalInboxEvent, string, time.Time) (bool, error) {
	return false, nil
}
func (f *fakeExternalWatchInboxStore) ExternalRoutingConfiguration(context.Context, []w.ExternalRef) (w.ExternalRoutingConfiguration, error) {
	return w.ExternalRoutingConfiguration{}, nil
}
func (f *fakeExternalWatchInboxStore) AcquireExternalInboxSweepLease(context.Context, string, time.Duration) (*db.ManagerBackgroundLease, error) {
	return nil, nil
}
func (f *fakeExternalWatchInboxStore) RenewExternalInboxSweepLease(context.Context, *db.ManagerBackgroundLease, time.Duration) error {
	return nil
}
func (f *fakeExternalWatchInboxStore) ReleaseExternalInboxSweepLease(context.Context, *db.ManagerBackgroundLease) error {
	return nil
}
func (f *fakeExternalWatchInboxStore) ReadyExternalInboxEvents(context.Context, time.Time, int) ([]w.ExternalInboxWork, error) {
	return nil, nil
}
func (f *fakeExternalWatchInboxStore) LoadExternalInboxItem(context.Context, w.ExternalInboxItemID) (json.RawMessage, error) {
	return nil, nil
}
func (f *fakeExternalWatchInboxStore) RecentExternalInboxOwners(context.Context, w.ExternalRef, string) ([]w.ExternalInboxDelivery, error) {
	return nil, nil
}
func (f *fakeExternalWatchInboxStore) SaveExternalInboxProgress(context.Context, string, time.Time, *w.ExternalInboxPlan, bool) error {
	return nil
}

type failingNotifyHub struct {
	Hub         Hub
	mu          sync.Mutex
	failNotify  bool
	notifyCount int
}

func (h *failingNotifyHub) notifyRequest(ctx context.Context, req NotifyRequest) (NotifyResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failNotify {
		return NotifyResult{}, errors.New("transient push failure")
	}
	h.notifyCount++
	return NotifyResult{}, nil
}

func TestDeliverExternalWatchesReleasesOneShotOnFailureAndRedelivers(t *testing.T) {
	hub := &failingNotifyHub{Hub: newFakeHub(), failNotify: true}
	s := New(Options{Hub: &hubOver{Hub: hub.Hub, notifyRequest: hub.notifyRequest}, Store: func() Store { return &memStore{} }, Logf: testLogf(t)})
	watch := w.ExternalWatch{
		ID:          "watch_once_retry",
		Title:       "Alert me once",
		ExternalRef: w.ExternalRef{Provider: "mail", Channel: "work"},
		OnMatch:     w.ExternalWatchActionNotify,
		OneShot:     true,
		Status:      w.ExternalWatchActive,
		MachineID:   "server",
		SessionID:   "main",
	}
	st := newFakeExternalWatchInboxStore(watch)
	work := w.ExternalInboxWork{
		Key:     "mail:ev-1",
		Ref:     watch.ExternalRef,
		Title:   "Build failed",
		Senders: []string{"ci@example.com"},
	}
	now := time.Now().UTC()

	// First attempt fails delivery: hit must be released and one-shot watch returned to active.
	if err := s.deliverExternalWatches(t.Context(), st, now, work, []w.ExternalWatch{watch}); err == nil {
		t.Fatal("expected delivery error on transient push failure")
	}
	st.mu.Lock()
	afterFail := st.watches[watch.ID]
	st.mu.Unlock()
	if afterFail.Status != w.ExternalWatchActive || afterFail.TriggerCount != 0 {
		t.Fatalf("watch not restored after failed delivery: %+v", afterFail)
	}

	// Retry succeeds once push recovers, and completes the one-shot watch.
	hub.mu.Lock()
	hub.failNotify = false
	hub.mu.Unlock()
	if err := s.deliverExternalWatches(t.Context(), st, now.Add(time.Minute), work, []w.ExternalWatch{watch}); err != nil {
		t.Fatalf("retry delivery failed: %v", err)
	}
	st.mu.Lock()
	afterOK := st.watches[watch.ID]
	st.mu.Unlock()
	if afterOK.Status != w.ExternalWatchCompleted || afterOK.TriggerCount != 1 {
		t.Fatalf("watch not completed after retry success: %+v", afterOK)
	}
	hub.mu.Lock()
	sent := hub.notifyCount
	hub.mu.Unlock()
	if sent != 1 {
		t.Fatalf("notifyCount = %d, want 1", sent)
	}

	// A further replay after completion is deduplicated cleanly.
	if err := s.deliverExternalWatches(t.Context(), st, now.Add(2*time.Minute), work, []w.ExternalWatch{watch}); err != nil {
		t.Fatalf("duplicate pass failed: %v", err)
	}
	hub.mu.Lock()
	sent = hub.notifyCount
	hub.mu.Unlock()
	if sent != 1 {
		t.Fatalf("duplicate notification sent: notifyCount = %d, want 1", sent)
	}
}

type failingWakeHub struct {
	Hub      Hub
	mu       sync.Mutex
	startErr error
	starts   int
}

func (h *failingWakeHub) deviceCall(ctx context.Context, call DeviceCall) (json.RawMessage, error) {
	if call.Method == DeviceAssistantSend {
		h.mu.Lock()
		err := h.startErr
		if err == nil {
			h.starts++
		}
		h.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"session": proto.Session{SessionID: "started-1", Agent: "claude"}})
	}
	return h.Hub.DeviceCall(ctx, call)
}

func TestDeliverExternalWatchesWakeReleasesOnStartFailure(t *testing.T) {
	hub := &failingWakeHub{Hub: newFakeHub().withMachine(), startErr: apierr.ErrOffline}
	s := New(Options{Hub: &hubOver{Hub: hub.Hub, deviceCall: hub.deviceCall}, Store: func() Store { return &memStore{} }, Logf: testLogf(t)})
	watch := w.ExternalWatch{
		ID:              "watch_wake_retry",
		Title:           "Wake once",
		ExternalRef:     w.ExternalRef{Provider: "github", Channel: "repo"},
		OnMatch:         w.ExternalWatchActionWake,
		OneShot:         true,
		NewConversation: true,
		Status:          w.ExternalWatchActive,
		MachineID:       "server",
	}
	st := newFakeExternalWatchInboxStore(watch)
	work := w.ExternalInboxWork{
		Key:   "github:ev-2",
		Ref:   watch.ExternalRef,
		Title: "PR approved",
	}
	now := time.Now().UTC()

	if err := s.deliverExternalWatches(t.Context(), st, now, work, []w.ExternalWatch{watch}); err == nil {
		t.Fatal("expected wake start error")
	}
	st.mu.Lock()
	afterFail := st.watches[watch.ID]
	st.mu.Unlock()
	if afterFail.Status != w.ExternalWatchActive || afterFail.TriggerCount != 0 {
		t.Fatalf("one-shot wake watch not restored after start error: %+v", afterFail)
	}

	// Once start succeeds, retry wakes once and completes the watch.
	hub.mu.Lock()
	hub.startErr = nil
	hub.mu.Unlock()
	if err := s.deliverExternalWatches(t.Context(), st, now.Add(time.Minute), work, []w.ExternalWatch{watch}); err != nil {
		t.Fatalf("retry wake failed: %v", err)
	}
	st.mu.Lock()
	afterOK := st.watches[watch.ID]
	st.mu.Unlock()
	if afterOK.Status != w.ExternalWatchCompleted || afterOK.TriggerCount != 1 {
		t.Fatalf("wake watch not completed after retry: %+v", afterOK)
	}
	hub.mu.Lock()
	starts := hub.starts
	hub.mu.Unlock()
	if starts != 1 {
		t.Fatalf("starts = %d, want 1", starts)
	}
}

func TestDeliverExternalWatchesWakeKeepsClaimOnAmbiguousStartError(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "deadline_exceeded", err: context.DeadlineExceeded},
		{name: "rpc_closed", err: rpc.ErrClosed},
		{name: "rpc_deadline_code", err: &rpc.Error{Code: devicewire.CodeDeadline, Message: "timed out"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := &failingWakeHub{Hub: newFakeHub().withMachine(), startErr: tc.err}
			s := New(Options{Hub: &hubOver{Hub: hub.Hub, deviceCall: hub.deviceCall}, Store: func() Store { return &memStore{} }, Logf: testLogf(t)})
			watch := w.ExternalWatch{
				ID:              w.ExternalWatchID("watch_ambiguous_" + tc.name),
				Title:           "Wake once safely",
				ExternalRef:     w.ExternalRef{Provider: "github", Channel: "repo"},
				OnMatch:         w.ExternalWatchActionWake,
				OneShot:         true,
				NewConversation: true,
				Status:          w.ExternalWatchActive,
				MachineID:       "server",
			}
			st := newFakeExternalWatchInboxStore(watch)
			work := w.ExternalInboxWork{
				Key:   "github:ev-ambiguous-" + tc.name,
				Ref:   watch.ExternalRef,
				Title: "PR merged",
			}
			now := time.Now().UTC()

			// Ambiguous start error must return nil and keep the hit claimed + one-shot completed.
			if err := s.deliverExternalWatches(t.Context(), st, now, work, []w.ExternalWatch{watch}); err != nil {
				t.Fatalf("ambiguous start returned error %v, want nil", err)
			}
			st.mu.Lock()
			after := st.watches[watch.ID]
			st.mu.Unlock()
			if after.Status != w.ExternalWatchCompleted || after.TriggerCount != 1 {
				t.Fatalf("ambiguous start rolled back one-shot watch: %+v", after)
			}

			// A subsequent pass must not open a duplicate conversation even after the node recovers.
			hub.mu.Lock()
			hub.startErr = nil
			hub.mu.Unlock()
			if err := s.deliverExternalWatches(t.Context(), st, now.Add(time.Minute), work, []w.ExternalWatch{watch}); err != nil {
				t.Fatalf("subsequent pass failed: %v", err)
			}
			hub.mu.Lock()
			starts := hub.starts
			hub.mu.Unlock()
			if starts != 0 {
				t.Fatalf("ambiguous start was replayed: starts = %d, want 0", starts)
			}
		})
	}
}
