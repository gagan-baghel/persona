package aggregatecursor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	maxSourceBatch   = 128
	maxRevisionBytes = 128
	maxItemIDBytes   = 1024
)

// Source is one extension's read-only change stream. Implementations must return at most MaxChanges and must never put
// credentials or other private fields in AggregateCursorChange.Value.
type Source interface {
	ReadAggregateCursor(context.Context, assistantwire.AggregateCursorSourceRequest) (assistantwire.AggregateCursorSourceResponse, error)
}

// SourceFunc adapts a function to Source.
type SourceFunc func(context.Context, assistantwire.AggregateCursorSourceRequest) (assistantwire.AggregateCursorSourceResponse, error)

// ReadAggregateCursor calls f.
func (f SourceFunc) ReadAggregateCursor(ctx context.Context, request assistantwire.AggregateCursorSourceRequest) (assistantwire.AggregateCursorSourceResponse, error) {
	return f(ctx, request)
}

type registeredSource struct {
	id     assistantwire.AggregateCursorSourceID
	source Source
}

// Registry holds independent sources without importing an extension or an extension-specific contract. Registration
// is composition-time configuration; ServeHTTP only reads a consistent snapshot.
type Registry struct {
	mu      sync.RWMutex
	sources map[assistantwire.AggregateCursorSourceID]Source
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{sources: make(map[assistantwire.AggregateCursorSourceID]Source)}
}

// Register adds one source. Names are lowercase ASCII identifiers so their cursor encoding stays bounded.
func (r *Registry) Register(id assistantwire.AggregateCursorSourceID, source Source) error {
	if r == nil || source == nil {
		return errors.New("aggregate cursor source is nil")
	}
	if !validSourceID(id) {
		return errors.New("invalid aggregate cursor source name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sources) >= maxCursorSources {
		return errors.New("aggregate cursor source limit reached")
	}
	if _, exists := r.sources[id]; exists {
		return fmt.Errorf("aggregate cursor source %q is already registered", id)
	}
	if r.sources == nil {
		r.sources = make(map[assistantwire.AggregateCursorSourceID]Source)
	}
	r.sources[id] = source
	return nil
}

func (r *Registry) snapshot() []registeredSource {
	r.mu.RLock()
	defer r.mu.RUnlock()
	sources := make([]registeredSource, 0, len(r.sources))
	for id, source := range r.sources {
		sources = append(sources, registeredSource{id: id, source: source})
	}
	for i := 1; i < len(sources); i++ {
		for j := i; j > 0 && sources[j].id < sources[j-1].id; j-- {
			sources[j], sources[j-1] = sources[j-1], sources[j]
		}
	}
	return sources
}

func validSourceID(id assistantwire.AggregateCursorSourceID) bool {
	if len(id) == 0 || len(id) > 64 || id[0] < 'a' || id[0] > 'z' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if (id[i] < 'a' || id[i] > 'z') && (id[i] < '0' || id[i] > '9') && id[i] != '-' {
			return false
		}
	}
	return true
}

func validRevision(revision assistantwire.AggregateCursorRevision) bool {
	if len(revision) == 0 || len(revision) > maxRevisionBytes {
		return false
	}
	for i := range len(revision) {
		c := revision[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' && c != '~' {
			return false
		}
	}
	return true
}

func validChange(change assistantwire.AggregateCursorChange) bool {
	return change.ID != "" && len(change.ID) <= maxItemIDBytes && utf8.ValidString(string(change.ID)) &&
		utf8.ValidString(change.Value) && change.Kind.Valid() && validRevision(change.Revision) &&
		(change.Kind != assistantwire.AggregateCursorRemove || change.Value == "")
}
