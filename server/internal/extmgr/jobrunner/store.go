package jobrunner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

// ClaimedJob holds one host-claimed pending storage queue job and its lease
// fencing metadata. All fields are unexported so callers treat it as an
// immutable dispatch token.
type ClaimedJob struct {
	extension contract.ModuleExtensionID
	queue     string
	run       string
	job       storage.JobView
}

// NewClaimedJob builds a ClaimedJob value for custom Store implementations.
func NewClaimedJob(ext contract.ModuleExtensionID, queue, run string, job storage.JobView) ClaimedJob {
	return ClaimedJob{extension: ext, queue: queue, run: run, job: job}
}

// Extension returns the owning extension identifier.
func (c ClaimedJob) Extension() contract.ModuleExtensionID { return c.extension }

// Queue returns the logical storage queue key.
func (c ClaimedJob) Queue() string { return c.queue }

// Run returns the owner run identity bound to the lease.
func (c ClaimedJob) Run() string { return c.run }

// Job returns the claimed storage job snapshot.
func (c ClaimedJob) Job() storage.JobView { return c.job }

// Outcome describes how a hub on_call dispatch ended. Its zero value is
// unknown (fail-closed): only an explicit ack completes a job and only an
// explicit bounded retry returns a live lease to pending.
type Outcome struct {
	ack       bool
	retry     bool
	notBefore int64
}

// AckOutcome marks a live leased job completed.
func AckOutcome() Outcome { return Outcome{ack: true} }

// RetryOutcome returns a live leased job to pending at notBefore (unix ms).
func RetryOutcome(notBefore int64) Outcome { return Outcome{retry: true, notBefore: notBefore} }

// UnknownOutcome freezes a leased job as unknown so it never auto-replays.
func UnknownOutcome() Outcome { return Outcome{} }

// IsAck reports whether o is an explicit completion.
func (o Outcome) IsAck() bool { return o.ack && !o.retry }

// IsRetry reports whether o is an explicit retry with a future deadline.
func (o Outcome) IsRetry() bool { return o.retry && !o.ack }

// IsUnknown reports whether o represents an uncertain outcome.
func (o Outcome) IsUnknown() bool { return !o.IsAck() && !o.IsRetry() }

// NotBefore returns the unix millisecond deadline for an explicit retry.
func (o Outcome) NotBefore() int64 { return o.notBefore }

// Store persists and serializes queue dispatch state across manager restarts
// and across concurrent managers. ClaimDue must atomically transition a due
// pending job to leased so two managers never claim the same job twice.
type Store interface {
	NextPendingDue(ctx context.Context, ext contract.ModuleExtensionID, key string) (time.Time, bool, error)
	ClaimDue(ctx context.Context, ext contract.ModuleExtensionID, key, ownerRun string, leaseSeconds int, now time.Time) (ClaimedJob, bool, error)
	Settle(ctx context.Context, claimed ClaimedJob, outcome Outcome, now time.Time) error
	ReleaseUnstarted(ctx context.Context, claimed ClaimedJob, now time.Time) error
	FenceRun(ctx context.Context, ext contract.ModuleExtensionID, activeRun string) error
}

// StateStore is a concurrency-safe Store backed by per-extension storage.State
// documents. Multiple Runners sharing one StateStore serialize claims under one
// lock, matching the single-row transaction semantics of Postgres storage.
type StateStore struct {
	mu     sync.Mutex
	states map[contract.ModuleExtensionID]*storage.State
}

// NewStateStore returns an empty StateStore.
func NewStateStore() *StateStore {
	return &StateStore{states: make(map[contract.ModuleExtensionID]*storage.State)}
}

func (s *StateStore) stateLocked(ext contract.ModuleExtensionID) (*storage.State, error) {
	if !ext.Valid() {
		return nil, storage.ErrInvalid
	}
	if s.states == nil {
		s.states = make(map[contract.ModuleExtensionID]*storage.State)
	}
	st, ok := s.states[ext]
	if !ok {
		fresh := storage.NewState()
		st = &fresh
		s.states[ext] = st
	}
	return st, nil
}

// Snapshot encodes ext's current storage.State as canonical JSON for durable
// persistence or restart handoff.
func (s *StateStore) Snapshot(ext contract.ModuleExtensionID) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.stateLocked(ext)
	if err != nil {
		return nil, err
	}
	if err := st.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(st)
}

// Restore loads and validates a previously snapshotted storage.State for ext.
func (s *StateStore) Restore(ext contract.ModuleExtensionID, raw []byte) error {
	if !ext.Valid() {
		return storage.ErrInvalid
	}
	var st storage.State
	if len(raw) > storage.DocumentMost || json.Unmarshal(raw, &st) != nil {
		return storage.ErrCorrupt
	}
	if err := st.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.states == nil {
		s.states = make(map[contract.ModuleExtensionID]*storage.State)
	}
	s.states[ext] = &st
	return nil
}

// Enqueue writes one pending job through storage.Execute ("storage.queue.enqueue"),
// preserving exact deduplication and validation semantics.
func (s *StateStore) Enqueue(ctx context.Context, ext contract.ModuleExtensionID, key, dedup string, data []byte, notBefore int64, now time.Time) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !extension.ValidStorageKey(key) {
		return "", storage.ErrInvalid
	}
	raw, err := json.Marshal(storage.Enqueue{
		RequestID: storage.NewRequestID(now),
		Key:       key,
		Dedup:     dedup,
		Data:      base64.StdEncoding.EncodeToString(data),
		NotBefore: notBefore,
	})
	if err != nil {
		return "", storage.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.stateLocked(ext)
	if err != nil {
		return "", err
	}
	res, _, err := storage.Execute(st, queueScope(ext, key, "enqueue"), "storage.queue.enqueue", raw, now)
	if err != nil {
		return "", err
	}
	out, ok := res.(map[string]string)
	if !ok || out["id"] == "" {
		return "", storage.ErrCorrupt
	}
	return out["id"], nil
}

// PullClaim performs a standard pull-only storage.queue.claim on key.
func (s *StateStore) PullClaim(ctx context.Context, ext contract.ModuleExtensionID, key, run string, leaseSeconds int, now time.Time) (storage.JobView, bool, error) {
	if err := ctx.Err(); err != nil {
		return storage.JobView{}, false, err
	}
	if !extension.ValidStorageKey(key) || run == "" {
		return storage.JobView{}, false, storage.ErrInvalid
	}
	raw, err := json.Marshal(storage.Claim{
		RequestID:    storage.NewRequestID(now),
		Key:          key,
		LeaseSeconds: leaseSeconds,
	})
	if err != nil {
		return storage.JobView{}, false, storage.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.stateLocked(ext)
	if err != nil {
		return storage.JobView{}, false, err
	}
	res, _, err := storage.Execute(st, queueScope(ext, key, run), "storage.queue.claim", raw, now)
	if err != nil {
		return storage.JobView{}, false, err
	}
	m, ok := res.(map[string]any)
	if !ok {
		return storage.JobView{}, false, storage.ErrCorrupt
	}
	rawJob, exists := m["job"]
	if !exists {
		return storage.JobView{}, false, nil
	}
	job, ok := rawJob.(storage.JobView)
	if !ok {
		return storage.JobView{}, false, storage.ErrCorrupt
	}
	return job, true, nil
}

// InspectJob returns the current JobView for one job in key at now.
func (s *StateStore) InspectJob(ext contract.ModuleExtensionID, key, jobKey string, now time.Time) (storage.JobView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[ext]
	if st == nil {
		return storage.JobView{}, false
	}
	job := st.Queues[key][jobKey]
	if job == nil {
		return storage.JobView{}, false
	}
	state := job.State
	if state == "leased" && job.LeaseUntil <= now.UnixMilli() {
		state = "unknown"
	}
	return storage.JobView{
		ID:         job.ID,
		Dedup:      job.Dedup,
		Data:       job.Data,
		State:      state,
		NotBefore:  job.NotBefore,
		Attempts:   job.Attempts,
		Lease:      job.Lease,
		LeaseUntil: job.LeaseUntil,
	}, true
}

// StoredJobState returns the raw persisted state string of one job without
// virtual expiry projection.
func (s *StateStore) StoredJobState(ext contract.ModuleExtensionID, key, jobKey string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[ext]
	if st == nil {
		return "", false
	}
	job := st.Queues[key][jobKey]
	if job == nil {
		return "", false
	}
	return job.State, true
}

// NextPendingDue implements Store.
func (s *StateStore) NextPendingDue(ctx context.Context, ext contract.ModuleExtensionID, key string) (time.Time, bool, error) {
	if err := ctx.Err(); err != nil {
		return time.Time{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[ext]
	if st == nil {
		if !ext.Valid() || !extension.ValidStorageKey(key) {
			return time.Time{}, false, storage.ErrInvalid
		}
		return time.Time{}, false, nil
	}
	return storage.NextPendingDue(st, key)
}

// ClaimDue implements Store.
func (s *StateStore) ClaimDue(ctx context.Context, ext contract.ModuleExtensionID, key, ownerRun string, leaseSeconds int, now time.Time) (ClaimedJob, bool, error) {
	if err := ctx.Err(); err != nil {
		return ClaimedJob{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[ext]
	if st == nil {
		if !ext.Valid() || !extension.ValidStorageKey(key) || ownerRun == "" {
			return ClaimedJob{}, false, storage.ErrInvalid
		}
		return ClaimedJob{}, false, nil
	}
	job, claimed, _, err := storage.ClaimDuePending(st, key, ownerRun, leaseSeconds, now)
	if err != nil || !claimed {
		return ClaimedJob{}, false, err
	}
	return NewClaimedJob(ext, key, ownerRun, job), true, nil
}

// Settle implements Store.
func (s *StateStore) Settle(ctx context.Context, claimed ClaimedJob, outcome Outcome, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[claimed.extension]
	if st == nil {
		return storage.ErrNotFound
	}
	switch {
	case outcome.IsAck():
		_, err := storage.AckDispatched(st, claimed.queue, claimed.job.ID, claimed.job.Lease, claimed.run, now)
		return err
	case outcome.IsRetry():
		_, err := storage.RetryDispatched(st, claimed.queue, claimed.job.ID, claimed.job.Lease, claimed.run, outcome.notBefore, now)
		if errors.Is(err, storage.ErrInvalid) {
			// A malformed retry deadline from a handler that already ran
			// cannot safely remain leased; freeze it as unknown.
			_, _ = storage.MarkLeaseUnknown(st, claimed.queue, claimed.job.ID, claimed.job.Lease, claimed.run)
		}
		return err
	default:
		_, err := storage.MarkLeaseUnknown(st, claimed.queue, claimed.job.ID, claimed.job.Lease, claimed.run)
		return err
	}
}

// ReleaseUnstarted implements Store.
func (s *StateStore) ReleaseUnstarted(ctx context.Context, claimed ClaimedJob, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[claimed.extension]
	if st == nil {
		return storage.ErrNotFound
	}
	_, err := storage.ReleaseUnstartedLease(st, claimed.queue, claimed.job.ID, claimed.job.Lease, claimed.run, now)
	return err
}

// FenceRun implements Store.
func (s *StateStore) FenceRun(ctx context.Context, ext contract.ModuleExtensionID, activeRun string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ext.Valid() {
		return storage.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[ext]
	if st == nil {
		return nil
	}
	st.ReplaceRun(activeRun)
	return st.Validate()
}

func queueScope(ext contract.ModuleExtensionID, key, run string) storage.Scope {
	return storage.Scope{
		Plugin:      string(ext),
		PublicID:    string(ext),
		InstalledAt: time.Unix(1, 0).UTC(),
		Run:         run,
		Granted: &extension.StoragePermission{
			Keys:   []string{key},
			Queues: true,
		},
	}
}
