package memorylab

import (
	"cmp"
	"slices"
	"strconv"
	"sync"
	"time"
)

// TaskDelivery is the complete stored shape of an injection observation.
// It deliberately has no memory text field.
type TaskDelivery struct {
	entryID     string
	taskID      string
	scene       string
	bytes       int64
	deliveredAt time.Time
}

// NewTaskDelivery constructs one privacy-preserving injection observation.
func NewTaskDelivery(entryID, taskID, scene string, bytes int64, at time.Time) TaskDelivery {
	return TaskDelivery{entryID: entryID, taskID: taskID, scene: scene, bytes: bytes, deliveredAt: at}
}

// EntryID returns the injected entry's stable ID.
func (d TaskDelivery) EntryID() string { return d.entryID }

// TaskID returns the task to which the entry was delivered.
func (d TaskDelivery) TaskID() string { return d.taskID }

// Scene returns the assembly scene.
func (d TaskDelivery) Scene() string { return d.scene }

// Bytes returns the entry's prompt size at injection time.
func (d TaskDelivery) Bytes() int64 { return d.bytes }

// DeliveredAt returns the injection timestamp.
func (d TaskDelivery) DeliveredAt() time.Time { return d.deliveredAt }

// TaskResult correlates one accepted work stretch with its task's injections.
type TaskResult struct {
	taskID  string
	outcome string
	at      time.Time
}

// NewTaskResult constructs one independently assessed task result.
func NewTaskResult(taskID, outcome string, at time.Time) TaskResult {
	return TaskResult{taskID: taskID, outcome: outcome, at: at}
}

// TaskID returns the accepted task's stable ID.
func (r TaskResult) TaskID() string { return r.taskID }

// Outcome returns smooth, rework, needs-user, or another explicit review label.
func (r TaskResult) Outcome() string { return r.outcome }

// At returns the acceptance timestamp.
func (r TaskResult) At() time.Time { return r.at }

type taskDeliveryKey struct {
	entryID string
	taskID  string
	scene   string
}

type taskResultKey struct {
	taskID string
	at     string
}

// TaskLoopStore is a concurrency-safe, process-local experiment buffer. Its
// zero value is ready to use. Distinct deliveries and completions are never
// overwritten; repeated keys leave the first observation unchanged.
type TaskLoopStore struct {
	mu         sync.RWMutex
	deliveries map[taskDeliveryKey]TaskDelivery
	results    map[taskResultKey]TaskResult
}

var liveTaskLoop = NewTaskLoopStore()

// NewTaskLoopStore constructs an empty observation buffer.
func NewTaskLoopStore() *TaskLoopStore { return &TaskLoopStore{} }

// RecordDelivery records a new task/entry/scene tuple and reports whether it
// was new. Invalid or duplicate observations change nothing.
func (s *TaskLoopStore) RecordDelivery(delivery TaskDelivery) bool {
	if delivery.entryID == "" || delivery.taskID == "" || delivery.scene == "" || delivery.bytes < 0 || delivery.deliveredAt.IsZero() {
		return false
	}
	key := taskDeliveryKey{entryID: delivery.entryID, taskID: delivery.taskID, scene: delivery.scene}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.deliveries[key]; exists {
		return false
	}
	if s.deliveries == nil {
		s.deliveries = map[taskDeliveryKey]TaskDelivery{}
	}
	s.deliveries[key] = delivery
	return true
}

// RecordResult records one task completion and reports whether it was new.
// Reopening a task produces a new completion timestamp; replaying the same
// completion is idempotent even if its derived outcome is recomputed.
func (s *TaskLoopStore) RecordResult(result TaskResult) bool {
	if result.taskID == "" || result.outcome == "" || result.at.IsZero() {
		return false
	}
	result.at = result.at.UTC()
	key := taskResultKey{taskID: result.taskID, at: strconv.FormatInt(result.at.UnixNano(), 10)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.results[key]; exists {
		return false
	}
	if s.results == nil {
		s.results = map[taskResultKey]TaskResult{}
	}
	s.results[key] = result
	return true
}

// Deliveries returns a stable, independent snapshot ordered by task, entry,
// scene, and timestamp. No snapshot contains memory text.
func (s *TaskLoopStore) Deliveries() []TaskDelivery {
	s.mu.RLock()
	out := make([]TaskDelivery, 0, len(s.deliveries))
	for _, delivery := range s.deliveries {
		out = append(out, delivery)
	}
	s.mu.RUnlock()
	sortTaskDeliveries(out)
	return out
}

// Results returns a stable, independent snapshot ordered by task and close
// time. Every distinct accepted stretch observed by RecordResult is retained.
func (s *TaskLoopStore) Results() []TaskResult {
	s.mu.RLock()
	out := make([]TaskResult, 0, len(s.results))
	for _, result := range s.results {
		out = append(out, result)
	}
	s.mu.RUnlock()
	sortTaskResults(out)
	return out
}

func sortTaskDeliveries(out []TaskDelivery) {
	slices.SortFunc(out, func(a, b TaskDelivery) int {
		return cmp.Or(cmp.Compare(a.taskID, b.taskID), cmp.Compare(a.entryID, b.entryID),
			cmp.Compare(a.scene, b.scene), a.deliveredAt.Compare(b.deliveredAt))
	})
}

func sortTaskResults(out []TaskResult) {
	slices.SortFunc(out, func(a, b TaskResult) int {
		return cmp.Or(cmp.Compare(a.taskID, b.taskID), a.at.Compare(b.at), cmp.Compare(a.outcome, b.outcome))
	})
}

// ReplayBundle converts one atomic observation snapshot to the S0 evaluation
// input. Entry labels stay unknown because a task outcome alone cannot
// establish memory quality.
func (s *TaskLoopStore) ReplayBundle() ReplayBundle {
	s.mu.RLock()
	deliveries := make([]TaskDelivery, 0, len(s.deliveries))
	for _, delivery := range s.deliveries {
		deliveries = append(deliveries, delivery)
	}
	results := make([]TaskResult, 0, len(s.results))
	for _, result := range s.results {
		results = append(results, result)
	}
	s.mu.RUnlock()
	sortTaskDeliveries(deliveries)
	sortTaskResults(results)
	injections := make([]Injection, len(deliveries))
	for i, delivery := range deliveries {
		injections[i] = NewInjection(delivery.bytes, "")
	}
	tasks := make([]TaskOutcome, len(results))
	for i, result := range results {
		tasks[i] = NewTaskOutcome(result.outcome == OutcomeSmooth)
	}
	return NewReplayBundle(injections, tasks)
}
