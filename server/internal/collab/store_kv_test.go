package collab

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/collabwire"
)

// jsonbRejectNUL mirrors PostgreSQL jsonb rejecting NUL: encoding/json spells the
// byte as the six-character escape \u0000 inside the saved JSON.
func jsonbRejectNUL(raw []byte) error {
	if bytes.Contains(raw, []byte(`\u0000`)) {
		return errors.New("pg: invalid byte sequence for encoding \"UTF8\": 0x00")
	}
	return nil
}

// kvCell is one key of a settings-like key-value store.
type kvCell struct {
	mu   sync.Mutex
	raw  []byte
	fail error
}

func (c *kvCell) load() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.raw...), nil
}

func (c *kvCell) save(raw []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail != nil {
		return c.fail
	}
	c.raw = append([]byte(nil), raw...)
	return nil
}

func TestKVStoreSurvivesRestartAndRollsBackFailedSaves(t *testing.T) {
	ctx := context.Background()
	cell := &kvCell{}
	store, err := NewKVStore(cell.load, cell.save)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store)
	g, err := eng.CreateGroup(ctx, collabwire.CreateGroupRequest{Name: "Release room"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.AddMember(ctx, collabwire.AddMemberRequest{GroupID: g.ID, ParticipantID: "owner", DisplayName: "Owner",
		Kind: collabwire.ParticipantKindHuman, Role: collabwire.GroupMemberRoleOwner,
		Binding: collabwire.ParticipantBinding{EndpointKind: collabwire.BindingEndpointKindHumanDevice}}); err != nil {
		t.Fatal(err)
	}

	// A save that fails leaves nothing behind: the group keeps its last durable name.
	cell.mu.Lock()
	cell.fail = errors.New("database is away")
	cell.mu.Unlock()
	if _, err := eng.CreateGroup(ctx, collabwire.CreateGroupRequest{Name: "Never saved"}); err == nil {
		t.Fatal("expected the failed save to surface")
	}
	groups, _ := eng.ListGroups(ctx)
	if len(groups) != 1 {
		t.Fatalf("failed save left %d groups in memory, want 1", len(groups))
	}
	cell.mu.Lock()
	cell.fail = nil
	cell.mu.Unlock()

	// A new store over the same value is the same state, and new ids never reuse old ones.
	reopened, err := NewKVStore(cell.load, cell.save)
	if err != nil {
		t.Fatal(err)
	}
	eng2 := NewEngine(reopened)
	got, err := eng2.GetGroup(ctx, g.ID)
	if err != nil || got.Name != "Release room" {
		t.Fatalf("reloaded group = %+v, %v", got, err)
	}
	members, _ := eng2.ListMembers(ctx, g.ID)
	if len(members) != 1 || members[0].ParticipantID != "owner" {
		t.Fatalf("reloaded members = %+v", members)
	}
	g2, err := eng2.CreateGroup(ctx, collabwire.CreateGroupRequest{Name: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	if g2.ID == g.ID {
		t.Fatalf("reloaded engine reused id %s", g.ID)
	}
}

func TestKVStoreNeedsLoadAndSave(t *testing.T) {
	if _, err := NewKVStore(nil, nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("NewKVStore(nil, nil) = %v, want ErrInvalidInput", err)
	}
}

// TestKVStoreReadPositionWithoutNULEscape reproduces #31820: the read-position key
// used to join group and participant with NUL, so the whole snapshot marshaled to
// JSON contained \u0000 and PostgreSQL jsonb rejected every save, rolling the
// SetReadPosition change back and surfacing 502 to the client.
func TestKVStoreReadPositionWithoutNULEscape(t *testing.T) {
	ctx := context.Background()
	var saved []byte
	saveSnapshot := func(raw []byte) error {
		if err := jsonbRejectNUL(raw); err != nil {
			return err
		}
		saved = append(saved[:0], raw...)
		return nil
	}
	store, err := NewKVStore(func() ([]byte, error) { return nil, nil }, saveSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetReadPosition(ctx, "group-1", "owner", 42); err != nil {
		t.Fatalf("SetReadPosition failed on a jsonb-style save: %v", err)
	}
	got, err := store.GetReadPosition(ctx, "group-1", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if got != 42 {
		t.Fatalf("GetReadPosition = %d, want 42", got)
	}
	if saved == nil {
		t.Fatal("save was never called")
	}
	if bytes.Contains(saved, []byte(`\u0000`)) {
		t.Fatalf("saved snapshot contains the NUL escape accepted by no jsonb: %s", saved)
	}

	// Reload the same saved snapshot through a fresh KV store and read the position
	// back: the U+001F key must survive the json encode/decode round trip.
	reloaded, err := NewKVStore(func() ([]byte, error) { return saved, nil }, saveSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	reloadedPos, err := reloaded.GetReadPosition(ctx, "group-1", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if reloadedPos != 42 {
		t.Fatalf("reloaded GetReadPosition = %d, want 42", reloadedPos)
	}
}

// TestFileStoreMigratesLegacyNULReadPositionKeys covers snapshots left on disk by
// older builds, where the JSON text carries the \u0000 escape for the NUL separator.
func TestFileStoreMigratesLegacyNULReadPositionKeys(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "collab.json")
	legacy := []byte(`{"read_positions":{"room-1\u0000owner":7,"room-2\u0000reader":3}}`)
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetReadPosition(ctx, "room-1", "owner"); err != nil || got != 7 {
		t.Fatalf("legacy room-1 position = %d, %v; want 7", got, err)
	}
	if got, err := store.GetReadPosition(ctx, "room-2", "reader"); err != nil || got != 3 {
		t.Fatalf("legacy room-2 position = %d, %v; want 3", got, err)
	}

	// A later mutation rewrites the whole snapshot with the new separator.
	if err := store.SetReadPosition(ctx, "room-1", "owner", 7); err != nil {
		t.Fatalf("SetReadPosition after migration: %v", err)
	}
	rewritten, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rewritten, []byte(`\u0000`)) {
		t.Fatalf("rewritten snapshot still contains the NUL escape: %s", rewritten)
	}
	if !bytes.Contains(rewritten, []byte(`\u001f`)) {
		t.Fatalf("rewritten snapshot does not use the unit-separator key: %s", rewritten)
	}
}

// TestMigrateLegacyReadPositionKeysKeepsLargerValue checks the merge when a pair has
// both a legacy NUL key and a current unit-separator key.
func TestMigrateLegacyReadPositionKeysKeepsLargerValue(t *testing.T) {
	snap := emptySnapshot()
	snap.ReadPositions["a\x00p"] = 5
	snap.ReadPositions["a\x1fp"] = 9
	snap.ReadPositions["b\x00p"] = 12
	snap.ReadPositions["b\x1fp"] = 7

	migrateLegacyReadPositionKeys(&snap)
	first := maps.Clone(snap.ReadPositions)
	// Migration runs on every load, so a second pass must leave the map unchanged.
	migrateLegacyReadPositionKeys(&snap)
	if !maps.Equal(first, snap.ReadPositions) {
		t.Fatalf("second migration changed the read positions: first=%v second=%v", first, snap.ReadPositions)
	}

	for _, tc := range []struct {
		key  string
		want int64
	}{
		{"a\x1fp", 9},
		{"b\x1fp", 12},
	} {
		if got := snap.ReadPositions[tc.key]; got != tc.want {
			t.Fatalf("ReadPositions[%q] = %d, want %d", tc.key, got, tc.want)
		}
	}
	for _, legacyKey := range []string{"a\x00p", "b\x00p"} {
		if _, ok := snap.ReadPositions[legacyKey]; ok {
			t.Fatalf("legacy key %q was not removed", legacyKey)
		}
	}
}
