package handover_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

func entries() ([]sessionhost.Hosted, []sessionhost.Hosted) {
	sessions := []sessionhost.Hosted{
		{Conv: "c1", Runtime: "claude", HostImpl: sessionhost.ImplNodeRunner, HostPID: 10, HostStart: "s10",
			ChildPID: 11, ChildStart: "s11", OutSeq: 40, InSeq: 3, Phase: sessionhost.PhaseRunning,
			AdapterBlob: []byte(`{"model":"m","effort":"high"}`)},
		{Conv: "c2", Runtime: "codex", HostImpl: sessionhost.ImplNodeRunner, HostPID: 12, HostStart: "s12",
			ChildPID: 13, ChildStart: "s13", OutSeq: 7, Phase: sessionhost.PhaseStarting},
		{Conv: "t1", Runtime: "terminal:codex", HostImpl: sessionhost.ImplHerdr, HostPID: 20, HostStart: "s20",
			OutSeq: 2, Phase: sessionhost.PhaseRunning},
	}
	companions := []sessionhost.Hosted{
		{Conv: "agy-1", Runtime: "agy", HostImpl: sessionhost.ImplNodeRunner, HostPID: 30, HostStart: "s30",
			ChildPID: 31, ChildStart: "s31", Phase: sessionhost.PhaseRunning, Companion: true},
	}
	return sessions, companions
}

func snapshotAt(gen uint64) sessionhost.Snapshot {
	sessions, companions := entries()
	return sessionhost.Snapshot{
		Update: "update-1", Generation: gen, FromInstance: "node-a",
		CreatedAt: time.Date(2026, 12, 4, 8, 0, 0, 5, time.UTC), Entries: sessions, Companions: companions,
	}
}

func TestStoreWritesAtomicallyAndCommitsOneGeneration(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run", "handover")
	st := handover.NewStore(dir)
	if _, err := st.Current(); !errors.Is(err, handover.ErrNoSnapshot) {
		t.Fatalf("Current of an empty store = %v, want no snapshot", err)
	}
	if gen, err := st.Committed(); err != nil || gen != 0 {
		t.Fatalf("Committed of an empty store = %d, %v", gen, err)
	}

	written, err := st.Write(snapshotAt(1))
	if err != nil {
		t.Fatal(err)
	}
	if written.SchemaVersion != sessionhost.SchemaHandoverV2 || written.Digest != written.ComputeDigest() {
		t.Errorf("Write returned %+v, want it sealed", written)
	}
	if names := dirNames(t, dir); !slices.Equal(names, []string{"current", "gen-1.json"}) {
		t.Errorf("after one write the directory holds %v", names)
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{"current", "gen-1.json"} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Errorf("%s is %o, want 0600", name, perm)
			}
		}
	}
	got, err := st.Current()
	if err != nil {
		t.Fatal(err)
	}
	if got.Digest != written.Digest || got.Generation != 1 || len(got.Entries) != 3 || len(got.Companions) != 1 {
		t.Errorf("Current = %+v, want what was written", got)
	}

	if _, err := st.Write(snapshotAt(2)); err != nil {
		t.Fatal(err)
	}
	// An interrupted write leaves a temporary file; a commit sweeps it.
	if err := os.WriteFile(filepath.Join(dir, ".tmp-123"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.Commit(2); err != nil {
		t.Fatal(err)
	}
	if names := dirNames(t, dir); !slices.Equal(names, []string{"committed", "current", "gen-2.json"}) {
		t.Errorf("after the commit the directory holds %v", names)
	}
	if gen, err := st.Committed(); err != nil || gen != 2 {
		t.Errorf("Committed = %d, %v; want 2", gen, err)
	}
	if _, err := st.Read(1); !errors.Is(err, handover.ErrNoSnapshot) {
		t.Errorf("Read of a pruned generation = %v, want no snapshot", err)
	}
}

func TestStoreRefusesAFileUnderAnotherGenerationsName(t *testing.T) {
	dir := t.TempDir()
	st := handover.NewStore(dir)
	if _, err := st.Write(snapshotAt(2)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "gen-2.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gen-5.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Read(5); !errors.Is(err, handover.ErrInvalid) {
		t.Errorf("Read(5) of generation 2's content = %v, want invalid", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "current"), []byte("five\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Current(); !errors.Is(err, handover.ErrInvalid) {
		t.Errorf("Current with a garbled pointer = %v, want invalid", err)
	}
}

// fields is a sealed snapshot as a generic JSON document, to write what another version would.
func fields(t *testing.T, s sessionhost.Snapshot) map[string]any {
	t.Helper()
	data, err := json.Marshal(handover.Seal(s))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func encode(t *testing.T, doc map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDecodeReadsANewerAndAnOlderNodesSnapshot(t *testing.T) {
	want := handover.Seal(snapshotAt(3))

	// Version N+1 added optional fields, top level and per entry; version N ignores them and reads the same digest.
	newer := fields(t, snapshotAt(3))
	newer["hub_epoch"] = 7
	newer["handover_budget_ms"] = 3000
	for _, list := range []string{"sessions", "companions"} {
		for _, e := range newer[list].([]any) {
			e.(map[string]any)["lease"] = map[string]any{"holder": "node-b", "until": "2026-12-04T08:01:00Z"}
		}
	}
	got, err := handover.Decode(encode(t, newer))
	if err != nil {
		t.Fatalf("Decode of a newer node's snapshot: %v", err)
	}
	if got.Digest != want.Digest || got.ComputeDigest() != want.Digest || len(got.Entries) != 3 {
		t.Errorf("Decode = %+v, want the same snapshot", got)
	}

	// Version N-1 wrote no optional field it did not use: no companions, update, instance or blobs.
	sessions, _ := entries()
	sessions[0].AdapterBlob = nil
	older := sessionhost.Snapshot{Generation: 3, CreatedAt: time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC), Entries: sessions}
	doc := fields(t, older)
	for _, optional := range []string{"companions", "update_id", "from_instance"} {
		if _, ok := doc[optional]; ok {
			t.Fatalf("an older snapshot still carries %s", optional)
		}
	}
	got, err = handover.Decode(encode(t, doc))
	if err != nil {
		t.Fatalf("Decode of an older node's snapshot: %v", err)
	}
	if got.Companions != nil || got.Digest != handover.Seal(older).Digest {
		t.Errorf("Decode = %+v", got)
	}
}

func TestDecodeRefusesWhatV2DoesNotAllow(t *testing.T) {
	cases := map[string]struct {
		edit func(map[string]any)
		want error
	}{
		"another schema": {func(d map[string]any) { d["schema"] = "persona.handover/v3" }, handover.ErrSchema},
		"v1 record":      {func(d map[string]any) { delete(d, "schema") }, handover.ErrSchema},
		"tampered":       {func(d map[string]any) { d["generation"] = 9 }, handover.ErrDigest},
		"no digest":      {func(d map[string]any) { delete(d, "digest") }, handover.ErrDigest},
		"generation 0":   {func(d map[string]any) { d["generation"] = 0 }, handover.ErrInvalid},
		"repeated conversation": {func(d map[string]any) {
			list := d["sessions"].([]any)
			d["sessions"] = append(list, list[0])
		}, handover.ErrInvalid},
		"unknown phase": {func(d map[string]any) {
			d["sessions"].([]any)[0].(map[string]any)["phase"] = "paused"
		}, handover.ErrInvalid},
		"no conversation": {func(d map[string]any) {
			d["sessions"].([]any)[1].(map[string]any)["conv"] = ""
		}, handover.ErrInvalid},
		"no host": {func(d map[string]any) {
			delete(d["sessions"].([]any)[1].(map[string]any), "host_impl")
		}, handover.ErrInvalid},
		"companion among sessions": {func(d map[string]any) {
			d["sessions"].([]any)[1].(map[string]any)["companion"] = true
		}, handover.ErrInvalid},
	}
	for name, tc := range cases {
		doc := fields(t, snapshotAt(3))
		tc.edit(doc)
		if _, err := handover.Decode(encode(t, doc)); !errors.Is(err, tc.want) {
			t.Errorf("%s: Decode = %v, want %v", name, err, tc.want)
		}
	}
	if _, err := handover.Decode([]byte("{not json")); !errors.Is(err, handover.ErrSchema) {
		t.Errorf("Decode of garbage = %v, want a schema failure", err)
	}
	if _, err := handover.NewStore(t.TempDir()).Write(sessionhost.Snapshot{}); !errors.Is(err, handover.ErrInvalid) ||
		!strings.Contains(err.Error(), "generation 0") {
		t.Errorf("Write of generation 0 = %v, want refused", err)
	}
}
