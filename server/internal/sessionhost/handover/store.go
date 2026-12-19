// Package handover is the one hot-handover state machine a node update goes through: Freeze/Prepare, Snapshot,
// Spawn, Reattach & Verify, then Commit or Rollback. It keeps the generations'
// persona.handover/v2 snapshots on disk (Store), drives the hosts through the sessionhost contract (Coordinator) and
// keeps a replayed input from reaching a child twice (InSeqTracker). Runtimes, platforms and how the next node is
// started stay behind the Spawner, Locker and VerifyFunc hooks.
//
//persona:layer application
package handover

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/sessionhost"
)

// The failures a snapshot read can end in; each error wraps one.
var (
	// ErrNoSnapshot: the directory has no current snapshot.
	ErrNoSnapshot = errors.New("handover: no snapshot")
	// ErrSchema: the snapshot is not persona.handover/v2, or not JSON.
	ErrSchema = errors.New("handover: snapshot schema not supported")
	// ErrInvalid: a v2 snapshot whose content breaks the schema (no generation, an empty or repeated conversation,
	// an unknown phase).
	ErrInvalid = errors.New("handover: invalid snapshot")
	// ErrDigest: the digest the snapshot carries is not the digest of its content.
	ErrDigest = errors.New("handover: snapshot digest mismatch")
)

const (
	currentFile   = "current"   // the generation of the last snapshot written, in decimal
	committedFile = "committed" // the generation of the last snapshot a node reattached from, in decimal
	genPrefix     = "gen-"
	genSuffix     = ".json"
)

// Store is a node's handover directory (run/handover): gen-<N>.json per generation, current naming the last one
// written and committed the last one a node took its sessions back from. Every file is replaced atomically.
type Store struct {
	dir string
}

// NewStore is the store in dir.
func NewStore(dir string) Store { return Store{dir: dir} }

// Seal fills in the schema and the digest of s.
func Seal(s sessionhost.Snapshot) sessionhost.Snapshot {
	s.SchemaVersion = sessionhost.SchemaHandoverV2
	s.Digest = s.ComputeDigest()
	return s
}

// Validate checks s against the v2 schema, the digest aside.
func Validate(s sessionhost.Snapshot) error {
	if s.SchemaVersion != sessionhost.SchemaHandoverV2 {
		return fmt.Errorf("%w: %q", ErrSchema, s.SchemaVersion)
	}
	if s.Generation == 0 {
		return fmt.Errorf("%w: generation 0", ErrInvalid)
	}
	for _, list := range []struct {
		name      string
		entries   []sessionhost.Hosted
		companion bool
	}{{"sessions", s.Entries, false}, {"companions", s.Companions, true}} {
		seen := make(map[sessionhost.ConvID]bool, len(list.entries))
		for _, h := range list.entries {
			switch {
			case h.Conv == "":
				return fmt.Errorf("%w: an entry of %s has no conversation", ErrInvalid, list.name)
			case seen[h.Conv]:
				return fmt.Errorf("%w: %s lists %s twice", ErrInvalid, list.name, h.Conv)
			case h.HostImpl == "":
				return fmt.Errorf("%w: %s in %s names no host", ErrInvalid, h.Conv, list.name)
			case !h.Phase.Valid():
				return fmt.Errorf("%w: %s in %s has phase %q", ErrInvalid, h.Conv, list.name, h.Phase)
			case h.Companion != list.companion:
				return fmt.Errorf("%w: %s is listed under %s", ErrInvalid, h.Conv, list.name)
			}
			seen[h.Conv] = true
		}
	}
	return nil
}

// Decode reads a snapshot: JSON whose fields this version does not know are ignored (a newer node's optional
// fields), the schema must be v2, and the digest it carries must be the digest of its content.
func Decode(data []byte) (sessionhost.Snapshot, error) {
	s, err := decode(data)
	if err != nil {
		return sessionhost.Snapshot{}, err
	}
	if got := s.ComputeDigest(); got != s.Digest {
		return sessionhost.Snapshot{}, fmt.Errorf("%w: carries %s, content is %s", ErrDigest, s.Digest, got)
	}
	return s, nil
}

// decode is Decode without the digest check, for a caller that reports both digests.
func decode(data []byte) (sessionhost.Snapshot, error) {
	var s sessionhost.Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return sessionhost.Snapshot{}, fmt.Errorf("%w: %v", ErrSchema, err)
	}
	if err := Validate(s); err != nil {
		return sessionhost.Snapshot{}, err
	}
	return s, nil
}

// Write seals s, writes it as its generation's file and then points current at it. It returns the sealed snapshot.
// current moves only once the generation's file is on disk.
func (st Store) Write(s sessionhost.Snapshot) (sessionhost.Snapshot, error) {
	s = Seal(s)
	if err := Validate(s); err != nil {
		return sessionhost.Snapshot{}, err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return sessionhost.Snapshot{}, fmt.Errorf("handover: encode snapshot: %w", err)
	}
	if err := writeAtomic(st.genPath(s.Generation), append(data, '\n')); err != nil {
		return sessionhost.Snapshot{}, fmt.Errorf("handover: write generation %d: %w", s.Generation, err)
	}
	if err := writeAtomic(filepath.Join(st.dir, currentFile), genText(s.Generation)); err != nil {
		return sessionhost.Snapshot{}, fmt.Errorf("handover: point current at generation %d: %w", s.Generation, err)
	}
	return s, nil
}

// Read is generation gen's snapshot, checked as Decode checks it.
func (st Store) Read(gen uint64) (sessionhost.Snapshot, error) {
	data, err := os.ReadFile(st.genPath(gen))
	if errors.Is(err, os.ErrNotExist) {
		return sessionhost.Snapshot{}, fmt.Errorf("%w: generation %d", ErrNoSnapshot, gen)
	}
	if err != nil {
		return sessionhost.Snapshot{}, fmt.Errorf("handover: read generation %d: %w", gen, err)
	}
	s, err := Decode(data)
	if err == nil && s.Generation != gen {
		return sessionhost.Snapshot{}, fmt.Errorf("%w: gen-%d.json holds generation %d", ErrInvalid, gen, s.Generation)
	}
	return s, err
}

// CurrentGeneration is the generation current names, or 0 when there is none.
func (st Store) CurrentGeneration() (uint64, error) { return st.readGen(currentFile) }

// Committed is the generation of the last snapshot a node took its sessions back from, or 0 before the first.
func (st Store) Committed() (uint64, error) { return st.readGen(committedFile) }

// Current is the snapshot current names.
func (st Store) Current() (sessionhost.Snapshot, error) {
	gen, err := st.CurrentGeneration()
	if err != nil {
		return sessionhost.Snapshot{}, err
	}
	if gen == 0 {
		return sessionhost.Snapshot{}, ErrNoSnapshot
	}
	return st.Read(gen)
}

// currentRaw is current's snapshot decoded without the digest check, and the digest its content has, for a caller
// that reports a mismatch rather than failing on it.
func (st Store) currentRaw() (sessionhost.Snapshot, string, error) {
	gen, err := st.CurrentGeneration()
	if err != nil {
		return sessionhost.Snapshot{}, "", err
	}
	if gen == 0 {
		return sessionhost.Snapshot{}, "", ErrNoSnapshot
	}
	data, err := os.ReadFile(st.genPath(gen))
	if errors.Is(err, os.ErrNotExist) {
		return sessionhost.Snapshot{}, "", fmt.Errorf("%w: generation %d", ErrNoSnapshot, gen)
	}
	if err != nil {
		return sessionhost.Snapshot{}, "", fmt.Errorf("handover: read generation %d: %w", gen, err)
	}
	s, err := decode(data)
	if err != nil {
		return sessionhost.Snapshot{}, "", err
	}
	if s.Generation != gen {
		return sessionhost.Snapshot{}, "", fmt.Errorf("%w: gen-%d.json holds generation %d", ErrInvalid, gen, s.Generation)
	}
	return s, s.ComputeDigest(), nil
}

// Commit records gen as taken back and removes every other generation's snapshot and any temporary file left by an
// interrupted write. Only recording gen can fail it; the cleanup is best effort.
func (st Store) Commit(gen uint64) error {
	if err := writeAtomic(filepath.Join(st.dir, committedFile), genText(gen)); err != nil {
		return fmt.Errorf("handover: commit generation %d: %w", gen, err)
	}
	entries, err := os.ReadDir(st.dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, tmpPrefix) {
			_ = os.Remove(filepath.Join(st.dir, name))
			continue
		}
		if g, ok := parseGenName(name); ok && g != gen {
			_ = os.Remove(filepath.Join(st.dir, name))
		}
	}
	return nil
}

func (st Store) genPath(gen uint64) string {
	return filepath.Join(st.dir, genPrefix+strconv.FormatUint(gen, 10)+genSuffix)
}

func (st Store) readGen(name string) (uint64, error) {
	data, err := os.ReadFile(filepath.Join(st.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("handover: read %s: %w", name, err)
	}
	gen, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %s holds %q", ErrInvalid, name, strings.TrimSpace(string(data)))
	}
	return gen, nil
}

func genText(gen uint64) []byte { return []byte(strconv.FormatUint(gen, 10) + "\n") }

// parseGenName is the generation a gen-<N>.json file name holds.
func parseGenName(name string) (uint64, bool) {
	digits, ok := strings.CutPrefix(name, genPrefix)
	if !ok {
		return 0, false
	}
	digits, ok = strings.CutSuffix(digits, genSuffix)
	if !ok {
		return 0, false
	}
	gen, err := strconv.ParseUint(digits, 10, 64)
	return gen, err == nil
}

const tmpPrefix = ".tmp-"

// writeAtomic replaces path with data, readable by this account only: it writes a temporary file beside it, syncs
// it, renames it over path and syncs the directory, so a crash leaves either the old file or the new one.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data) // CreateTemp made it 0600
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	syncDir(dir)
	return nil
}

// syncDir makes a rename in dir durable where the platform allows it; Windows cannot sync a directory handle, and
// a failure only weakens durability, never the rename.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
