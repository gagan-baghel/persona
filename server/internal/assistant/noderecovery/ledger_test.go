package noderecovery

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

type memSettingStore struct {
	mu   sync.Mutex
	data map[string][]byte
	errs error
}

func newMemSettingStore() *memSettingStore {
	return &memSettingStore{data: map[string][]byte{}}
}

func (m *memSettingStore) load(_ context.Context, key string, dst any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.errs != nil {
		return false, m.errs
	}
	raw, ok := m.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, dst)
}

func (m *memSettingStore) save(_ context.Context, key string, val any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	m.data[key] = raw
	return nil
}

func TestLedgerColdStartHydrationAndMarkSwept(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	base := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

	var l1 Ledger
	l1.Hydrate(ctx, func(s string) string { return s }, st.load, nil)
	_, rebooted, sweep, _ := l1.RecordConnect(ctx, "nas", base, base, base.Add(-time.Hour).Unix(), 10*time.Minute, st.save, nil)
	if rebooted || sweep {
		t.Fatalf("initial connect should not sweep: rebooted=%v sweep=%v", rebooted, sweep)
	}

	// Simulate hub cold restart reading from the durable store after a node reboot.
	var l2 Ledger
	l2.Hydrate(ctx, func(s string) string { return s }, st.load, nil)
	recon := base.Add(15 * time.Minute)
	newBoot := base.Add(5 * time.Minute).Unix()
	outage, rebooted, sweep, _ := l2.RecordConnect(ctx, "nas", recon, recon, newBoot, 10*time.Minute, st.save, nil)
	if !rebooted || !sweep || outage != 15*time.Minute {
		t.Fatalf("expected reboot sweep after cold start, got outage=%s rebooted=%v sweep=%v", outage, rebooted, sweep)
	}
	// Before MarkSwept, a retry on the same connection still qualifies for sweep; after MarkSwept, it skips.
	_, _, sweepRetry, _ := l2.RecordConnect(ctx, "nas", recon, recon, newBoot, 10*time.Minute, st.save, nil)
	if !sweepRetry {
		t.Fatal("unfinished sweep should stay eligible before MarkSwept")
	}
	l2.MarkSwept(ctx, "nas", recon, newBoot, recon, st.save, nil)
	_, _, sweepDone, _ := l2.RecordConnect(ctx, "nas", recon, recon, newBoot, 10*time.Minute, st.save, nil)
	if sweepDone {
		t.Fatal("completed sweep must not repeat on identical connection and boot")
	}
}

func TestLedgerLoadErrorRetriesAndPreservesInMemory(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	base := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)

	var l Ledger
	st.errs = errors.New("transient read error")
	l.Hydrate(ctx, func(s string) string { return s }, st.load, nil)
	st.errs = nil
	l.NoteOffline(ctx, "nas", base, st.save, nil)
	if since, ok := l.OfflineSince("nas"); !ok || !since.Equal(base) {
		t.Fatalf("OfflineSince = %v, %v", since, ok)
	}
	// Subsequent Hydrate retry succeeds without clobbering existing in-memory record.
	l.Hydrate(ctx, func(s string) string { return s }, st.load, nil)
	if since, ok := l.OfflineSince("nas"); !ok || !since.Equal(base) {
		t.Fatalf("OfflineSince after Hydrate = %v, %v", since, ok)
	}
}

func TestLedgerAsyncCheckpointDoesNotOverwriteNewerOfflineSave(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	base := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)

	var l1 Ledger
	l1.RecordConnect(ctx, "nas", base, base, base.Add(-time.Hour).Unix(), 10*time.Minute, st.save, nil)

	onlineAt := base.Add(2 * time.Minute)
	flush := l1.NoteOnline("nas", onlineAt)
	if flush == nil {
		t.Fatal("expected NoteOnline after saveEvery to return checkpoint saver")
	}

	// Synchronous offline persistence runs before the delayed async NoteOnline writer.
	offlineAt := onlineAt.Add(5 * time.Second)
	l1.NoteOffline(ctx, "nas", offlineAt, st.save, nil)
	flush(ctx, st.save, nil)

	var l2 Ledger
	l2.Hydrate(ctx, func(s string) string { return s }, st.load, nil)
	if since, ok := l2.OfflineSince("nas"); !ok || !since.Equal(offlineAt) {
		t.Fatalf("delayed async checkpoint clobbered OfflineSince: got %v, %v; want %v", since, ok, offlineAt)
	}
}

func TestLedgerInFlightAsyncCheckpointSerializesWithSyncOffline(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	base := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)

	var l1 Ledger
	l1.RecordConnect(ctx, "nas", base, base, base.Add(-time.Hour).Unix(), 10*time.Minute, st.save, nil)
	onlineAt := base.Add(2 * time.Minute)
	flush := l1.NoteOnline("nas", onlineAt)
	if flush == nil {
		t.Fatal("expected checkpoint saver")
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var calls sync.WaitGroup
	gatedSave := func(ctx context.Context, key string, val any) error {
		select {
		case <-started:
		default:
			close(started)
			<-release
		}
		return st.save(ctx, key, val)
	}

	calls.Add(1)
	go func() {
		defer calls.Done()
		flush(ctx, gatedSave, nil)
	}()
	<-started

	offlineAt := onlineAt.Add(5 * time.Second)
	calls.Add(1)
	go func() {
		defer calls.Done()
		l1.NoteOffline(ctx, "nas", offlineAt, gatedSave, nil)
	}()
	// Give NoteOffline a brief moment to block on saveMu before releasing the first save.
	time.Sleep(15 * time.Millisecond) // sleep-ok: waiting on saveMu cannot be observed by polling or a channel and synctest does not count a mutex wait as blocked; the sleep only makes the contended order likely, and the OfflineSince assertion holds in either order
	close(release)
	calls.Wait()

	var l2 Ledger
	l2.Hydrate(ctx, func(s string) string { return s }, st.load, nil)
	if since, ok := l2.OfflineSince("nas"); !ok || !since.Equal(offlineAt) {
		t.Fatalf("persisted OfflineSince after serialized race = %v, %v; want %v", since, ok, offlineAt)
	}
}
