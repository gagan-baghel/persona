package rolepipeline

import (
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// book caches per-to-do pipeline documents, active parallel-verify starts, and monotonic
// in-process new-work boundaries recorded when a replacement start is uncertain or fails to link.
type book struct {
	mu       sync.Mutex
	byTodo   map[string]*assistantwire.RolePipeline
	starting map[string]bool
	newWork  map[string]time.Time
}

// Book is the exported alias (keeping exported-struct fields at zero in this library package).
type Book = book

// Get returns a clone of the cached pipeline document for id, or nil when uncached.
func (b *Book) Get(id string) *assistantwire.RolePipeline {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Clone(b.byTodo[id])
}

// Set caches a clone of p under id.
func (b *Book) Set(id string, p *assistantwire.RolePipeline) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.byTodo == nil {
		b.byTodo = map[string]*assistantwire.RolePipeline{}
	}
	b.byTodo[id] = Clone(p)
}

// Drop evicts any cached pipeline document for id.
func (b *Book) Drop(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.byTodo, id)
}

// MarkNewWork advances the monotonic in-process new-work boundary for id.
func (b *Book) MarkNewWork(id string, at time.Time) {
	if id == "" || at.IsZero() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.newWork == nil {
		b.newWork = map[string]time.Time{}
	}
	if at.After(b.newWork[id]) {
		b.newWork[id] = at
	}
}

// NewWorkAt returns a copy of the recorded in-process new-work boundary for id, or nil when unset.
func (b *Book) NewWorkAt(id string) *time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	at := b.newWork[id]
	if at.IsZero() {
		return nil
	}
	cp := at
	return &cp
}

// SummariesOf deduplicates non-empty ids supplied by idAt, returns cached summaries, and lists uncached ids.
func (b *Book) SummariesOf(n int, idAt func(int) string) (map[string]*assistantwire.RolePipelineSummary, []string) {
	summaries := make(map[string]*assistantwire.RolePipelineSummary, n)
	seen := make(map[string]bool, n)
	var missing []string
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range n {
		id := idAt(i)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if p := b.byTodo[id]; p != nil {
			summaries[id] = SummaryOf(p)
		} else {
			missing = append(missing, id)
		}
	}
	return summaries, missing
}

// FillMissing copies loaded pipeline clones into the cache for ids not already present.
func (b *Book) FillMissing(loaded map[string]*assistantwire.RolePipeline) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.byTodo = FillMissing(b.byTodo, loaded)
}

// ApplyMemoryCAS stores p in the in-memory cache when expected revision matches.
func (b *Book) ApplyMemoryCAS(p *assistantwire.RolePipeline, expected int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next, err := ApplyMemoryCAS(b.byTodo, p, expected)
	b.byTodo = next
	return err
}

// ClaimStart reserves parallel verification startup for id; false when already running.
func (b *Book) ClaimStart(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.starting == nil {
		b.starting = map[string]bool{}
	}
	if b.starting[id] {
		return false
	}
	b.starting[id] = true
	return true
}

// ReleaseStart frees the parallel verification startup reservation for id.
func (b *Book) ReleaseStart(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.starting, id)
}

// PersonalTurnIDs returns cached todo ids that currently hold an active personal-agent turn.
func (b *Book) PersonalTurnIDs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var ids []string
	for id, p := range b.byTodo {
		if p.PersonalTurn != nil && p.PersonalTurn.ID != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// Outstanding returns cached pipelines whose stage delivery awaits reconciliation.
func (b *Book) Outstanding() map[string]*assistantwire.RolePipeline {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Outstanding(b.byTodo)
}
