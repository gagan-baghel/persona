// Package grouptest provides the revisioned rows and request observations shared by
// the conversation-group HTTP tests and the manager's private cache tests.
//
//persona:layer testkit
package grouptest

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
)

// Store adds row revisions to the batch-only MemStore. Its mutex covers both the
// JSON written by a transaction and every revision the transaction advances.
type Store struct {
	platformtest.MemStore
	mu   sync.Mutex
	revs map[string]int64
}

func (s *Store) SettingWithRevision(ctx context.Context, key string, out any) (int64, bool, error) {
	s.mu.Lock()
	ok, err := s.MemStore.Setting(ctx, key, out)
	rev := s.revs[key]
	s.mu.Unlock()
	if p := observation(ctx); p != nil && p.AfterBookRead != nil && key == convtags.BookKey && ok && err == nil {
		p.AfterBookRead()
	}
	return rev, ok, err
}

func (s *Store) PutSetting(ctx context.Context, key string, v any) error {
	return s.PutSettings(ctx, map[string]any{key: v})
}
func (s *Store) PutSettings(ctx context.Context, values map[string]any) error {
	_, _, err := s.commit(ctx, nil, values)
	return err
}
func (s *Store) CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
	if p := observation(ctx); p != nil {
		p.Calls++
		p.Expected, p.Writes = maps.Clone(expected), slices.Sorted(maps.Keys(values))
		if p.BeforeCAS != nil {
			p.BeforeCAS()
		}
	}
	return s.commit(ctx, expected, values)
}

// This in-memory store has no channel admission rows; its complete rename transaction checks only settings.
func (s *Store) CompareSettingsWithPendingAdmissions(ctx context.Context, expected map[string]int64, values map[string]any, _ func([]byte, []byte) ([]byte, []byte, error)) (map[string]int64, bool, error) {
	return s.CompareSettingsRevisions(ctx, expected, values)
}

func (s *Store) commit(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, rev := range expected {
		if rev >= 0 && s.revs[k] != rev {
			return nil, false, nil
		}
	}
	if err := s.MemStore.PutSettings(ctx, values); err != nil {
		return nil, false, &db.SettingsRollbackError{Err: err}
	}
	if s.revs == nil {
		s.revs = map[string]int64{}
	}
	next := make(map[string]int64, len(values))
	for k := range values {
		s.revs[k]++
		next[k] = s.revs[k]
	}
	return next, true, nil
}

// CompositeStore models the independent digest and outside-binding tables as side rows
// in the same transaction; checking the profile revision does not imply writing the profile.
const DigestRow, BindingsRow = "test.attention_digest", "test.outside_bindings"

type CompositeStore struct{ Store }

func (s *CompositeStore) SettingsWithAttentionDigestRevision(ctx context.Context, key string, out any) (int64, *int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.Setting(ctx, key, out); err != nil {
		return 0, nil, err
	}
	var minutes *int
	_, err := s.Setting(ctx, DigestRow, &minutes)
	return s.revs[key], minutes, err
}
func (s *CompositeStore) SettingsWithAttentionDigest(ctx context.Context, key string, out any) (*int, error) {
	_, minutes, err := s.SettingsWithAttentionDigestRevision(ctx, key, out)
	if p := observation(ctx); err == nil && p != nil && p.AfterDigestRead != nil {
		p.AfterDigestRead()
	}
	return minutes, err
}
func (s *CompositeStore) PutAttentionDigest(ctx context.Context, minutes int) error {
	return s.PutSetting(ctx, DigestRow, minutes)
}
func side(values map[string]any, key string, v any) map[string]any {
	batch := make(map[string]any, len(values)+1)
	maps.Copy(batch, values)
	batch[key] = v
	return batch
}
func (s *CompositeStore) PutSettingsWithAttentionDigest(ctx context.Context, v map[string]any, minutes int) error {
	return s.PutSettings(ctx, side(v, DigestRow, minutes))
}
func (s *CompositeStore) CompareSettingsWithAttentionDigest(ctx context.Context, expected map[string]int64, v map[string]any, minutes int) (bool, error) {
	_, saved, err := s.CompareSettingsRevisions(ctx, expected, side(v, DigestRow, minutes))
	return saved, err
}
func (s *CompositeStore) OutsideDirections(ctx context.Context) (map[string]db.OutsideDirection, error) {
	refs := map[string]db.OutsideDirection{}
	_, err := s.Setting(ctx, BindingsRow, &refs)
	return refs, err
}

// The manager also requires this legacy operation to discover the outside-direction store.
// A revision-capable profile writer must never pick it instead of the conditional transaction.
func (s *CompositeStore) CreateOutsideDirection(context.Context, string, db.OutsideDirection, map[string]any) error {
	return errors.New("unconditional outside-direction transaction used")
}
func (s *CompositeStore) CreateOutsideDirectionWithRevision(ctx context.Context, id string, ref db.OutsideDirection, rev int64, values map[string]any) error {
	refs, err := s.OutsideDirections(ctx)
	if err != nil {
		return err
	}
	refs[id] = ref
	_, saved, err := s.CompareSettingsRevisions(ctx, map[string]int64{settings.ProfileKey: rev}, side(values, BindingsRow, refs))
	if err == nil && !saved {
		return db.ErrSettingRevisionConflict
	}
	return err
}

// JSON takes a detached copy, including the complete records and their timestamps.
func JSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Row is comparable: equality covers the complete saved JSON and the revision, not just selected fields.
type Row struct {
	JSON string
	Rev  int64
}

func ReadRow(t *testing.T, st settings.RevisionStore, key string) Row {
	t.Helper()
	var raw json.RawMessage
	rev, ok, err := st.SettingWithRevision(t.Context(), key, &raw)
	if err != nil || !ok {
		t.Fatalf("read %s: present=%v err=%v", key, ok, err)
	}
	return Row{string(raw), rev}
}
func Pair(t *testing.T, st settings.RevisionStore) [2]Row {
	t.Helper()
	return [2]Row{ReadRow(t, st, settings.ProfileKey), ReadRow(t, st, convtags.BookKey)}
}
func Read[T any](t *testing.T, st platform.Store, key string) T {
	t.Helper()
	var v T
	if ok, err := st.Setting(t.Context(), key, &v); err != nil || !ok {
		t.Fatalf("read %s: present=%v err=%v", key, ok, err)
	}
	return v
}
func Put(t *testing.T, st platform.Store, key string, v any) {
	t.Helper()
	if err := st.PutSetting(t.Context(), key, v); err != nil {
		t.Fatal(err)
	}
}
