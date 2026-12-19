package extmgr

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// memScheduleStore is the in-memory scheduleStore used by the scheduler tests. It mirrors the semantics of
// *db.DB in server/internal/db/extension_schedules.go: the Arm upsert's reinstall/lease rules, Pause's
// first-pause-wins update, Claim's paused/live-lease refusal and locked decide, the 20-record history cap and the
// token-fenced Start/Finish. The clock is injected so lease expiry is deterministic; production uses the database
// clock inside the claim transaction.
type memScheduleStore struct {
	mu   sync.Mutex
	now  func() time.Time
	rows map[db.ExtensionScheduleKey]*db.ExtensionScheduleRow
}

func newMemScheduleStore(now func() time.Time) *memScheduleStore {
	if now == nil {
		now = time.Now
	}
	return &memScheduleStore{now: now, rows: map[db.ExtensionScheduleKey]*db.ExtensionScheduleRow{}}
}

// memRowCopy returns a deep-ish copy of a row so callers cannot mutate the store's state through a returned value.
// Runs is a JSON byte slice and is copied too.
func memRowCopy(r *db.ExtensionScheduleRow) db.ExtensionScheduleRow {
	cp := *r
	if r.Runs != nil {
		cp.Runs = append(json.RawMessage(nil), r.Runs...)
	}
	return cp
}

func (m *memScheduleStore) ExtensionSchedules(_ context.Context, extension string) ([]db.ExtensionScheduleRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]db.ExtensionScheduleKey, 0, len(m.rows))
	for k := range m.rows {
		if extension == "" || k.Extension == extension {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Extension != keys[j].Extension {
			return keys[i].Extension < keys[j].Extension
		}
		return keys[i].Contribution < keys[j].Contribution
	})
	out := make([]db.ExtensionScheduleRow, 0, len(keys))
	for _, k := range keys {
		out = append(out, memRowCopy(m.rows[k]))
	}
	return out, nil
}

func (m *memScheduleStore) ArmExtensionSchedule(_ context.Context, row db.ExtensionScheduleRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := row.ExtensionScheduleKey
	// Mirror the database's timestamp precision: pgx's binary codec encodes time.Time as whole microseconds
	// (truncating the sub-microsecond nanos) and `timestamptz` stores microsecond precision, so a value read
	// back from PostgreSQL is truncated. The scheduler normalizes InstalledAt the same way; applying the loss in
	// the double lets the sub-microsecond reinstall regression prove the compare without a Postgres container
	// (#22929). Zero times stay zero (Truncate on the year-one zero time is not meaningful).
	if !row.InstalledAt.IsZero() {
		row.InstalledAt = row.InstalledAt.Truncate(time.Microsecond)
	}
	if !row.NextDue.IsZero() {
		row.NextDue = row.NextDue.Truncate(time.Microsecond)
	}
	now := m.now()
	existing, ok := m.rows[key]
	if !ok {
		r := row
		r.PausedAt = time.Time{}
		r.RunID, r.RunDue, r.LeaseToken, r.LeaseUntil, r.StartedAt = "", time.Time{}, "", time.Time{}, time.Time{}
		r.Attempt = 0
		r.Runs = json.RawMessage(`[]`)
		m.rows[key] = &r
		return nil
	}
	// Mirror the ON CONFLICT update: installed_at/trigger/next_due move and the pause clears; the history resets
	// only when installed_at changed; a live lease (against the injected clock) keeps the open occurrence.
	history := existing.Runs
	if !existing.InstalledAt.Equal(row.InstalledAt) {
		history = json.RawMessage(`[]`)
	}
	keepLease := existing.LeaseToken != "" && !existing.LeaseUntil.IsZero() && existing.LeaseUntil.After(now)
	updated := *existing
	updated.InstalledAt = row.InstalledAt
	updated.Trigger = row.Trigger
	updated.NextDue = row.NextDue
	updated.PausedAt = time.Time{}
	updated.Runs = history
	if !keepLease {
		updated.RunID = ""
		updated.RunDue = time.Time{}
		updated.Attempt = 0
		updated.LeaseToken = ""
		updated.LeaseUntil = time.Time{}
		updated.StartedAt = time.Time{}
	}
	m.rows[key] = &updated
	return nil
}

func (m *memScheduleStore) PauseExtensionSchedule(_ context.Context, key db.ExtensionScheduleKey, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	if !ok || !row.PausedAt.IsZero() {
		return nil
	}
	row.PausedAt = at
	row.NextDue = time.Time{}
	return nil
}

func (m *memScheduleStore) DeleteExtensionSchedules(_ context.Context, extension string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.rows {
		if k.Extension == extension {
			delete(m.rows, k)
		}
	}
	return nil
}

func (m *memScheduleStore) ClaimExtensionSchedule(_ context.Context, key db.ExtensionScheduleKey, token string,
	lease time.Duration, decide func(now time.Time, row db.ExtensionScheduleRow) (db.ExtensionScheduleClaim, bool)) (db.ExtensionScheduleRow, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	if !ok {
		return db.ExtensionScheduleRow{}, false, nil
	}
	now := m.now()
	if !row.PausedAt.IsZero() || (!row.LeaseUntil.IsZero() && row.LeaseUntil.After(now)) {
		return db.ExtensionScheduleRow{}, false, nil
	}
	claim, ok := decide(now, memRowCopy(row))
	if !ok {
		return db.ExtensionScheduleRow{}, false, nil
	}
	var stored []json.RawMessage
	if len(row.Runs) > 0 {
		if err := json.Unmarshal(row.Runs, &stored); err != nil {
			return db.ExtensionScheduleRow{}, false, err
		}
	}
	runs := make([]json.RawMessage, 0, len(claim.Closed)+len(stored))
	runs = append(runs, claim.Closed...)
	runs = append(runs, stored...)
	if len(runs) > 20 {
		runs = runs[:20]
	}
	runsJSON, err := json.Marshal(runs)
	if err != nil {
		return db.ExtensionScheduleRow{}, false, err
	}
	row.RunID = claim.RunID
	row.RunDue = claim.RunDue
	row.Attempt = claim.Attempt
	row.NextDue = claim.NextDue
	row.Runs = runsJSON
	if claim.Dispatch {
		row.LeaseToken = token
		row.LeaseUntil = now.Add(lease)
		row.StartedAt = time.Time{}
	} else {
		row.LeaseToken = ""
		row.LeaseUntil = time.Time{}
		// StartedAt is written back unchanged by the db claim.
	}
	return memRowCopy(row), claim.Dispatch, nil
}

func (m *memScheduleStore) StartExtensionScheduleRun(_ context.Context, key db.ExtensionScheduleKey, token string, at time.Time) (time.Duration, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	if !ok || token == "" || row.LeaseToken != token {
		return 0, false, nil
	}
	now := m.now()
	// Mirror the database Start predicate exactly: the row must be unpaused and the lease live on the injected
	// clock (the database uses now() inside the UPDATE). An expired-but-unreclaimed lease refuses the call.
	if !row.PausedAt.IsZero() || row.LeaseUntil.IsZero() || !row.LeaseUntil.After(now) {
		return 0, false, nil
	}
	row.StartedAt = at
	return row.LeaseUntil.Sub(now), true, nil
}

func (m *memScheduleStore) FinishExtensionScheduleRun(_ context.Context, key db.ExtensionScheduleKey, token string,
	record json.RawMessage, retryAt time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	if !ok || token == "" || row.LeaseToken != token {
		return false, nil
	}
	// Mirror the database Finish: a paused row never keeps a durable retry open.
	if !row.PausedAt.IsZero() {
		retryAt = time.Time{}
	}
	var stored []json.RawMessage
	if len(row.Runs) > 0 {
		if err := json.Unmarshal(row.Runs, &stored); err != nil {
			return false, err
		}
	}
	runs := make([]json.RawMessage, 0, len(stored)+1)
	runs = append(runs, record)
	runs = append(runs, stored...)
	if len(runs) > 20 {
		runs = runs[:20]
	}
	runsJSON, err := json.Marshal(runs)
	if err != nil {
		return false, err
	}
	row.Runs = runsJSON
	row.LeaseToken = ""
	row.LeaseUntil = time.Time{}
	row.StartedAt = time.Time{}
	if retryAt.IsZero() {
		row.RunID = ""
		row.RunDue = time.Time{}
		row.Attempt = 0
	} else {
		row.NextDue = retryAt
	}
	return true, nil
}

// memScheduleRow is a test helper reading one key's row (fails the test when absent).
func memScheduleRow(t *testing.T, m *memScheduleStore, key db.ExtensionScheduleKey) db.ExtensionScheduleRow {
	t.Helper()
	rows, err := m.ExtensionSchedules(context.Background(), key.Extension)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Contribution == key.Contribution {
			return r
		}
	}
	t.Fatalf("mem schedule row %+v not found", key)
	return db.ExtensionScheduleRow{}
}

// scheduleTestClock is a mutable clock for deterministic scheduler/store tests.
type scheduleTestClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *scheduleTestClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *scheduleTestClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *scheduleTestClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestMemScheduleStoreArmPauseDelete(t *testing.T) {
	clock := &scheduleTestClock{t: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
	m := newMemScheduleStore(clock.now)
	key := db.ExtensionScheduleKey{Extension: "ext", Contribution: "job"}
	installed := clock.now()

	if err := m.ArmExtensionSchedule(context.Background(), db.ExtensionScheduleRow{
		ExtensionScheduleKey: key, InstalledAt: installed, Trigger: "every:30", NextDue: installed.Add(30 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	got := memScheduleRow(t, m, key)
	if got.Trigger != "every:30" || !got.NextDue.Equal(installed.Add(30*time.Minute)) || !got.PausedAt.IsZero() {
		t.Fatalf("armed row = %+v", got)
	}
	if string(got.Runs) != "[]" {
		t.Fatalf("new row runs = %s, want []", got.Runs)
	}

	pauseAt := clock.now().Add(time.Hour)
	clock.set(pauseAt)
	if err := m.PauseExtensionSchedule(context.Background(), key, pauseAt); err != nil {
		t.Fatal(err)
	}
	// A repeated pause keeps the first pause time (db Pause only updates unpaused rows).
	if err := m.PauseExtensionSchedule(context.Background(), key, pauseAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got = memScheduleRow(t, m, key)
	if !got.PausedAt.Equal(pauseAt) || !got.NextDue.IsZero() {
		t.Fatalf("paused row = %+v", got)
	}

	if err := m.DeleteExtensionSchedules(context.Background(), "ext"); err != nil {
		t.Fatal(err)
	}
	if rows, _ := m.ExtensionSchedules(context.Background(), ""); len(rows) != 0 {
		t.Fatalf("after delete %d rows", len(rows))
	}
}

func TestMemScheduleStoreClaimLeaseClock(t *testing.T) {
	clock := &scheduleTestClock{t: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
	m := newMemScheduleStore(clock.now)
	key := db.ExtensionScheduleKey{Extension: "ext", Contribution: "job"}
	base := clock.now()
	if err := m.ArmExtensionSchedule(context.Background(), db.ExtensionScheduleRow{
		ExtensionScheduleKey: key, InstalledAt: base, Trigger: "every:5", NextDue: base,
	}); err != nil {
		t.Fatal(err)
	}

	dispatchClaim := func(now time.Time, row db.ExtensionScheduleRow) (db.ExtensionScheduleClaim, bool) {
		return db.ExtensionScheduleClaim{Dispatch: true, RunID: "run-1", RunDue: row.NextDue, Attempt: 1, NextDue: now.Add(5 * time.Minute)}, true
	}
	row, claimed, err := m.ClaimExtensionSchedule(context.Background(), key, "token-1", 3*time.Minute, dispatchClaim)
	if err != nil || !claimed {
		t.Fatalf("claim: row=%+v claimed=%v err=%v", row, claimed, err)
	}
	if row.LeaseToken != "token-1" || !row.LeaseUntil.Equal(base.Add(3*time.Minute)) || row.RunID != "run-1" {
		t.Fatalf("claimed row = %+v", row)
	}
	remaining, ok, startErr := m.StartExtensionScheduleRun(context.Background(), key, "token-1", base.Add(time.Second))
	if startErr != nil || !ok {
		t.Fatalf("start: remaining=%v ok=%v err=%v", remaining, ok, startErr)
	}
	if remaining <= 2*time.Minute || remaining > 3*time.Minute {
		t.Fatalf("mem start remaining = %v, want about 3m", remaining)
	}
	// The lease is live against the injected clock: a second claim is refused without calling decide.
	decideCalled := false
	_, claimed, err = m.ClaimExtensionSchedule(context.Background(), key, "token-2", 3*time.Minute,
		func(now time.Time, row db.ExtensionScheduleRow) (db.ExtensionScheduleClaim, bool) {
			decideCalled = true
			return dispatchClaim(now, row)
		})
	if err != nil || claimed || decideCalled {
		t.Fatalf("live lease claim claimed=%v decideCalled=%v err=%v", claimed, decideCalled, err)
	}
	// After the lease expires the claim is allowed again and takes a new fence on the new clock.
	clock.advance(4 * time.Minute)
	row, claimed, err = m.ClaimExtensionSchedule(context.Background(), key, "token-2", 3*time.Minute, dispatchClaim)
	if err != nil || !claimed {
		t.Fatalf("expired-lease claim claimed=%v err=%v", claimed, err)
	}
	if row.LeaseToken != "token-2" || !row.LeaseUntil.Equal(base.Add(7*time.Minute)) {
		t.Fatalf("reclaimed row lease = %q until %v", row.LeaseToken, row.LeaseUntil)
	}
}

func TestMemScheduleStoreFinishFenceAndRetry(t *testing.T) {
	clock := &scheduleTestClock{t: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
	m := newMemScheduleStore(clock.now)
	key := db.ExtensionScheduleKey{Extension: "ext", Contribution: "job"}
	base := clock.now()
	if err := m.ArmExtensionSchedule(context.Background(), db.ExtensionScheduleRow{
		ExtensionScheduleKey: key, InstalledAt: base, Trigger: "every:5", NextDue: base,
	}); err != nil {
		t.Fatal(err)
	}
	decide := func(now time.Time, row db.ExtensionScheduleRow) (db.ExtensionScheduleClaim, bool) {
		return db.ExtensionScheduleClaim{Dispatch: true, RunID: "run-1", RunDue: row.NextDue, Attempt: 1, NextDue: now.Add(5 * time.Minute)}, true
	}
	if _, _, err := m.ClaimExtensionSchedule(context.Background(), key, "token-1", 3*time.Minute, decide); err != nil {
		t.Fatal(err)
	}
	rec := json.RawMessage(`{"run":"run-1","status":"ok","attempt":1}`)
	// A stale or empty token changes nothing.
	if ok, err := m.FinishExtensionScheduleRun(context.Background(), key, "wrong", rec, time.Time{}); err != nil || ok {
		t.Fatalf("wrong-token finish ok=%v err=%v", ok, err)
	}
	if ok, err := m.FinishExtensionScheduleRun(context.Background(), key, "", rec, time.Time{}); err != nil || ok {
		t.Fatalf("empty-token finish ok=%v err=%v", ok, err)
	}
	// A retry finish keeps the occurrence open and moves next_due to the retry instant.
	retryAt := base.Add(30 * time.Second)
	if ok, err := m.FinishExtensionScheduleRun(context.Background(), key, "token-1", rec, retryAt); err != nil || !ok {
		t.Fatalf("retry finish ok=%v err=%v", ok, err)
	}
	got := memScheduleRow(t, m, key)
	if got.RunID != "run-1" || got.Attempt != 1 || !got.NextDue.Equal(retryAt) || got.LeaseToken != "" {
		t.Fatalf("retry row = %+v", got)
	}
	var records []json.RawMessage
	if err := json.Unmarshal(got.Runs, &records); err != nil || len(records) != 1 {
		t.Fatalf("history = %s err=%v", got.Runs, err)
	}
	// Closing finish clears the open occurrence and prepends the second record newest-first.
	rec2 := json.RawMessage(`{"run":"run-1","status":"interrupted","attempt":1}`)
	if ok, err := m.FinishExtensionScheduleRun(context.Background(), key, "token-1", rec2, time.Time{}); err == nil && ok {
		t.Fatal("finish with the cleared token must be fenced out")
	}
	// The retry path cleared the lease, so a fresh claim with a new token plans the next occurrence.
	if _, _, err := m.ClaimExtensionSchedule(context.Background(), key, "token-3", 3*time.Minute, decide); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.FinishExtensionScheduleRun(context.Background(), key, "token-3", rec2, time.Time{}); err != nil || !ok {
		t.Fatalf("close finish ok=%v err=%v", ok, err)
	}
	got = memScheduleRow(t, m, key)
	if got.LeaseToken != "" || got.RunID != "" || got.Attempt != 0 {
		t.Fatalf("closed row = %+v", got)
	}
	if err := json.Unmarshal(got.Runs, &records); err != nil || len(records) != 2 || string(records[0]) != string(rec2) {
		t.Fatalf("history order/cap = %s", got.Runs)
	}
}
