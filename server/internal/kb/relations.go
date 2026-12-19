package kb

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/kb/kbrel"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// Relations are a small, file-first graph beside the knowledge directories. The cache has its own leaf lock and
// reloads when another process atomically replaces the ledger.
type relationCache struct {
	mu     sync.Mutex
	loaded bool
	mtime  time.Time
	size   int64
	edges  []kbwire.Relation
	err    error
}

type relationIdentity struct {
	kbwire.RelationKey
	Space string
}

func (s *Store) relationsPath() string { return filepath.Join(s.Dir, ".relations.json") }

func (s *Store) loadRelationsLocked() ([]kbwire.Relation, error) {
	path := s.relationsPath()
	info, statErr := os.Stat(path)
	if errors.Is(statErr, fs.ErrNotExist) {
		if c := &s.relations; c.loaded && c.mtime.IsZero() && c.size == 0 {
			return append([]kbwire.Relation(nil), c.edges...), c.err
		}
		s.relations.loaded = true
		s.relations.mtime = time.Time{}
		s.relations.size = 0
		s.relations.edges = nil
		s.relations.err = nil
		return nil, nil
	}
	if statErr != nil {
		return nil, statErr
	}
	c := &s.relations
	if c.loaded && c.mtime.Equal(info.ModTime()) && c.size == info.Size() {
		return append([]kbwire.Relation(nil), c.edges...), c.err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	edges, err := kbrel.Decode(raw)
	c.loaded = true
	c.mtime = info.ModTime()
	c.size = info.Size()
	c.err = err
	c.edges = nil
	if err == nil {
		c.edges = edges
	}
	return append([]kbwire.Relation(nil), c.edges...), err
}

// Relations returns a copy of all readable edges. Callers that must distinguish a corrupt ledger from an empty one
// use RelationsStrict.
func (s *Store) Relations() []kbwire.Relation {
	edges, _ := s.RelationsStrict()
	return edges
}

// RelationsStrict returns a copy of all edges or the ledger's decode/read error.
func (s *Store) RelationsStrict() ([]kbwire.Relation, error) {
	c := &s.relations
	c.mu.Lock()
	defer c.mu.Unlock()
	return s.loadRelationsLocked()
}

func relationID(r kbwire.Relation) relationIdentity {
	return relationIdentity{RelationKey: r.Key(), Space: r.Space}
}

func normalizeForRemove(r kbwire.Relation) (kbwire.Relation, error) {
	if r.Origin == "" {
		r.Origin = kbwire.RelationOriginAgent
	}
	return kbrel.Normalize(r)
}

// UpdateRelations applies removals and additions atomically. Additions must already name their canonical endpoints
// and origin. Agent statements never replace a human statement for the same triple and space.
func (s *Store) UpdateRelations(add, remove []kbwire.Relation) error {
	return s.updateRelations(add, remove, false)
}

func (s *Store) updateRelations(add, remove []kbwire.Relation, recoverInvalid bool) error {
	if s.ReadOnly() {
		return ErrReadOnly
	}
	normalizedAdd := make([]kbwire.Relation, len(add))
	for i, r := range add {
		if r.Origin == "" {
			r.Origin = kbwire.RelationOriginAgent
		}
		n, err := kbrel.Normalize(r)
		if err != nil {
			return err
		}
		normalizedAdd[i] = n
	}
	normalizedRemove := make([]kbwire.Relation, len(remove))
	for i, r := range remove {
		n, err := normalizeForRemove(r)
		if err != nil {
			return err
		}
		normalizedRemove[i] = n
	}
	c := &s.relations
	c.mu.Lock()
	defer c.mu.Unlock()
	edges, err := s.loadRelationsLocked()
	if err != nil {
		if !recoverInvalid {
			return err
		}
		raw, readErr := os.ReadFile(s.relationsPath())
		if readErr != nil {
			return readErr
		}
		edges, _, err = kbrel.DecodeRecover(raw)
		if err != nil {
			return err
		}
	}
	byID := map[relationIdentity]kbwire.Relation{}
	for _, edge := range edges {
		byID[relationID(edge)] = edge
	}
	changed := false
	for _, r := range normalizedRemove {
		id := relationID(r)
		if old, ok := byID[id]; ok {
			if old.Origin == kbwire.RelationOriginHuman && r.Origin == kbwire.RelationOriginAgent {
				continue
			}
			delete(byID, id)
			changed = true
		}
	}
	now := time.Now().UTC()
	for _, incoming := range normalizedAdd {
		id := relationID(incoming)
		if old, ok := byID[id]; ok {
			if old.Origin == kbwire.RelationOriginHuman && incoming.Origin == kbwire.RelationOriginAgent {
				continue
			}
			if incoming.At.IsZero() {
				incoming.At = now
			}
			byID[id] = incoming
			changed = true
			continue
		}
		if incoming.At.IsZero() {
			incoming.At = now
		}
		if err := makeRelationRoom(byID, incoming); err != nil {
			return err
		}
		byID[id] = incoming
		changed = true
	}
	if !changed {
		return nil
	}
	out := make([]kbwire.Relation, 0, len(byID))
	for _, edge := range byID {
		out = append(out, edge)
	}
	return s.writeRelationsLocked(out)
}

func makeRelationRoom(byID map[relationIdentity]kbwire.Relation, incoming kbwire.Relation) error {
	fromCount := 0
	for _, edge := range byID {
		if edge.From == incoming.From {
			fromCount++
		}
	}
	for fromCount >= kbrel.MaxEdgesPerFrom {
		if !evictRelation(byID, incoming.From) {
			return fmt.Errorf("relation source %s already has %d protected edges", incoming.From, kbrel.MaxEdgesPerFrom)
		}
		fromCount--
	}
	for len(byID) >= kbrel.MaxEdgesTotal {
		if !evictRelation(byID, "") {
			return fmt.Errorf("relation ledger already has %d protected edges", kbrel.MaxEdgesTotal)
		}
	}
	return nil
}

func evictRelation(byID map[relationIdentity]kbwire.Relation, from string) bool {
	var victim relationIdentity
	var oldest kbwire.Relation
	found := false
	for id, edge := range byID {
		if edge.Origin != kbwire.RelationOriginAgent || from != "" && edge.From != from {
			continue
		}
		if !found || kbrel.OldestAgentLess(edge, oldest) {
			victim, oldest, found = id, edge, true
		}
	}
	if found {
		delete(byID, victim)
	}
	return found
}

func (s *Store) writeRelationsLocked(edges []kbwire.Relation) error {
	raw, err := kbrel.Encode(edges)
	if err != nil {
		return err
	}
	if err := writeFile(s.relationsPath(), raw); err != nil {
		return err
	}
	info, err := os.Stat(s.relationsPath())
	if err != nil {
		s.relations.loaded = false
		return nil
	}
	s.relations.loaded = true
	s.relations.mtime = info.ModTime()
	s.relations.size = info.Size()
	s.relations.edges = kbrel.Sort(edges)
	s.relations.err = nil
	return nil
}

// RemoveEntityRelations removes every edge touching any ref and returns the removed edges. It is used before an
// entity directory disappears so a later entity with the same reference cannot inherit old statements.
func (s *Store) RemoveEntityRelations(refs []string) ([]kbwire.Relation, error) {
	removed, _, err := s.RemoveEntityRelationsRecover(refs, false)
	return removed, err
}

// RemoveEntityRelationsRecover can discard invalid ledger entries while cleaning entity references. The skipped count
// lets the caller log that repair. Serious I/O or JSON syntax errors are still returned.
func (s *Store) RemoveEntityRelationsRecover(refs []string, recoverInvalid bool) ([]kbwire.Relation, int, error) {
	set := map[string]bool{}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if _, _, ok := kbrel.SplitRef(ref); ok {
			set[ref] = true
		}
	}
	return s.removeRelations(func(edge kbwire.Relation) bool { return set[edge.From] || set[edge.To] }, recoverInvalid)
}

// RemoveRelationsBySource removes statements supplied by one forgotten archive source.
func (s *Store) RemoveRelationsBySource(sources ...string) ([]kbwire.Relation, error) {
	removed, _, err := s.RemoveRelationsBySourceRecover(false, sources...)
	return removed, err
}

// RemoveRelationsBySourceRecover is the forgetting-path variant with optional invalid-entry recovery.
func (s *Store) RemoveRelationsBySourceRecover(recoverInvalid bool, sources ...string) ([]kbwire.Relation, int, error) {
	set := map[string]bool{}
	for _, source := range sources {
		if source != "" {
			set[source] = true
		}
	}
	if len(set) == 0 {
		return nil, 0, nil
	}
	return s.removeRelations(func(edge kbwire.Relation) bool { return set[edge.Source] }, recoverInvalid)
}

func (e *Engine) noteRelationRecovery(skipped int, err error) {
	if err != nil {
		e.logf("kb: relation cleanup skipped after ledger error: %v", err)
		return
	}
	if skipped > 0 {
		e.logf("kb: recovered %d invalid relation ledger entries during cleanup", skipped)
	}
}

func (s *Store) removeRelations(match func(kbwire.Relation) bool, recoverInvalid ...bool) ([]kbwire.Relation, int, error) {
	if s.ReadOnly() {
		return nil, 0, ErrReadOnly
	}
	recover := len(recoverInvalid) > 0 && recoverInvalid[0]
	c := &s.relations
	c.mu.Lock()
	defer c.mu.Unlock()
	edges, err := s.loadRelationsLocked()
	skipped := 0
	if err != nil {
		if !recover {
			return nil, 0, err
		}
		raw, readErr := os.ReadFile(s.relationsPath())
		if readErr != nil {
			return nil, 0, readErr
		}
		edges, skipped, err = kbrel.DecodeRecover(raw)
		if err != nil {
			return nil, 0, err
		}
	}
	kept := make([]kbwire.Relation, 0, len(edges))
	var removed []kbwire.Relation
	for _, edge := range edges {
		if match(edge) {
			removed = append(removed, edge)
		} else {
			kept = append(kept, edge)
		}
	}
	if len(removed) == 0 && skipped == 0 {
		return nil, 0, nil
	}
	if err := s.writeRelationsLocked(kept); err != nil {
		return nil, skipped, err
	}
	return removed, skipped, nil
}

// RestoreRelations puts back deleted edges whose two endpoints still identify live entities. An endpoint that is
// absent, or a project/topic created after the statement was deleted, is treated as a new occupant and skipped.
func (s *Store) RestoreRelations(edges []kbwire.Relation) error {
	return s.restoreRelations(edges, time.Time{})
}

// restoreRelationsDeletedAt additionally refuses endpoints created after the trash batch was deleted, which means a
// new entity now occupies a reference that belonged to the old graph.
func (s *Store) restoreRelationsDeletedAt(edges []kbwire.Relation, deletedAt time.Time) error {
	return s.restoreRelations(edges, deletedAt)
}

func (s *Store) restoreRelations(edges []kbwire.Relation, deletedAt time.Time) error {
	if s.ReadOnly() {
		return ErrReadOnly
	}
	available := make([]kbwire.Relation, 0, len(edges))
	for _, edge := range edges {
		if s.relationEndpointRestorable(edge.From, deletedAt) && s.relationEndpointRestorable(edge.To, deletedAt) {
			available = append(available, edge)
		}
	}
	if len(available) == 0 {
		return nil
	}
	return s.updateRelations(available, nil, true)
}

func (s *Store) relationEndpointRestorable(ref string, deletedAt time.Time) bool {
	kind, id, ok := kbrel.SplitRef(ref)
	if !ok {
		return false
	}
	var created time.Time
	switch kind {
	case KindPerson:
		p, exists := s.Person(id)
		return exists && p != nil
	case KindProject:
		p, exists := s.Project(id)
		if !exists || p == nil || !p.Live() {
			return false
		}
		created = p.Created
	case KindTopic:
		topic, exists := s.Topic(id)
		if !exists || topic == nil {
			return false
		}
		created = topic.Created
	}
	return created.IsZero() || deletedAt.IsZero() || !created.After(deletedAt)
}
