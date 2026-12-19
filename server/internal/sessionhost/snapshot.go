package sessionhost

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// SchemaHandoverV2 is the snapshot schema a handing-over node writes to run/handover/gen-<N>.json.
//
// The schema is frozen: a later version adds only optional fields and never removes, renames or retypes one, and both
// version N and N-1 must reattach from a snapshot the other wrote. A reader ignores the fields it does not know, and
// the digest covers only the frozen fields, so it reads the same in every version.
const SchemaHandoverV2 = "persona.handover/v2"

// DigestPrefix starts every snapshot digest.
const DigestPrefix = "sha256:"

// UpdateID names the node update a handover belongs to.
type UpdateID string

// Snapshot is the persona.handover/v2 snapshot: every session the hosts held when the node handed over, under one
// generation, sealed by a digest.
type Snapshot struct {
	SchemaVersion string    `json:"schema"`
	Update        UpdateID  `json:"update_id,omitempty"`
	Generation    uint64    `json:"generation"`
	FromInstance  string    `json:"from_instance,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	Entries       []Hosted  `json:"sessions"`
	Companions    []Hosted  `json:"companions,omitempty"`
	Digest        string    `json:"digest"`
}

// digestEntry is a Hosted's frozen v2 fields, in a fixed order. It never gains a field: a field added to Hosted later
// is optional, and a reader that does not know it must still compute the same digest.
type digestEntry struct {
	Conv        ConvID   `json:"conv"`
	Runtime     string   `json:"runtime"`
	HostImpl    HostImpl `json:"host_impl"`
	HostPID     int      `json:"host_pid"`
	HostStart   string   `json:"host_start"`
	ChildPID    int      `json:"child_pid"`
	ChildStart  string   `json:"child_start"`
	OutSeq      uint64   `json:"out_seq"`
	InSeq       uint64   `json:"in_seq"`
	Phase       Phase    `json:"phase"`
	AdapterBlob []byte   `json:"adapter_blob"`
}

// digestDoc is a Snapshot's frozen v2 fields, in a fixed order, without the digest itself.
type digestDoc struct {
	Schema     string        `json:"schema"`
	Update     UpdateID      `json:"update_id"`
	Generation uint64        `json:"generation"`
	From       string        `json:"from_instance"`
	CreatedAt  string        `json:"created_at"`
	Sessions   []digestEntry `json:"sessions"`
	Companions []digestEntry `json:"companions"`
}

// ComputeDigest is the snapshot's digest: "sha256:" and the hex SHA-256 of the canonical JSON of its frozen fields,
// with the sessions and the companions each sorted by Conv, CreatedAt in UTC RFC 3339 with nanoseconds, absent lists
// and blobs as empty ones, and Digest itself left out. The same snapshot gives the same digest whatever order its
// entries were listed in and whatever optional fields a newer version added.
func (s Snapshot) ComputeDigest() string {
	doc := digestDoc{
		Schema:     s.SchemaVersion,
		Update:     s.Update,
		Generation: s.Generation,
		From:       s.FromInstance,
		CreatedAt:  s.CreatedAt.UTC().Format(time.RFC3339Nano),
		Sessions:   canonicalEntries(s.Entries),
		Companions: canonicalEntries(s.Companions),
	}
	data, err := json.Marshal(doc)
	if err != nil {
		// A struct of strings, integers and byte slices always encodes.
		panic("sessionhost: encode digest document: " + err.Error())
	}
	sum := sha256.Sum256(data)
	return DigestPrefix + hex.EncodeToString(sum[:])
}

// canonicalEntries projects entries onto their frozen fields, sorted by Conv (then by host, for a snapshot a reader
// will refuse for its duplicate anyway).
func canonicalEntries(entries []Hosted) []digestEntry {
	out := make([]digestEntry, 0, len(entries))
	for _, h := range entries {
		blob := h.AdapterBlob
		if blob == nil {
			blob = []byte{}
		}
		out = append(out, digestEntry{
			Conv: h.Conv, Runtime: h.Runtime, HostImpl: h.HostImpl,
			HostPID: h.HostPID, HostStart: h.HostStart, ChildPID: h.ChildPID, ChildStart: h.ChildStart,
			OutSeq: h.OutSeq, InSeq: h.InSeq, Phase: h.Phase, AdapterBlob: blob,
		})
	}
	slices.SortStableFunc(out, func(a, b digestEntry) int {
		if c := cmp.Compare(a.Conv, b.Conv); c != 0 {
			return c
		}
		return cmp.Compare(a.HostImpl, b.HostImpl)
	})
	return out
}

// Stage is a step of the hot-handover state machine.
type Stage string

const (
	StageIdle     Stage = "idle"
	StageFreeze   Stage = "freeze"   // stop admitting new launches and inputs; queue them
	StageSnapshot Stage = "snapshot" // detach every session and write the next generation's snapshot
	StageSpawn    Stage = "spawn"    // start the next node (exec in place, or exit for the supervisor)
	StageVerify   Stage = "verify"   // reattach every session and prove none was lost
	StageCommit   Stage = "commit"   // record the generation and drop older snapshots
	StageRollback Stage = "rollback" // the old node reattaches from the same snapshot
)

// Outcome is how one handover ended.
type Outcome string

const (
	// OutcomeCommitted: every session was reattached or finished with evidence, and the generation is recorded.
	OutcomeCommitted Outcome = "committed"
	// OutcomeRolledBack: a stage failed and the old node took every session back from the same snapshot.
	OutcomeRolledBack Outcome = "rolled_back"
	// OutcomeRollbackFailed: a stage failed and so did taking the sessions back; the report says which ones.
	OutcomeRollbackFailed Outcome = "rollback_failed"
	// OutcomeRefused: the handover never started (another one held the freeze, or the freeze did not take); no
	// session was touched.
	OutcomeRefused Outcome = "refused"
)

// Report is one handover's result, what the node reports in node.info.handover and, when it did not commit, the
// structured detail behind its deploy_error.
type Report struct {
	Update     UpdateID `json:"update_id,omitempty"`
	Generation uint64   `json:"generation"`
	// Before is how many entries (sessions and companions) the snapshot lists; Reattached how many were attached
	// again with their process identity unchanged; Finished how many exited with evidence in between. A handover
	// commits only when Before == Reattached + Finished and the identifiers match exactly.
	Before       int    `json:"before"`
	Reattached   int    `json:"reattached"`
	Finished     int    `json:"finished"`
	DigestBefore string `json:"digest_before,omitempty"`
	DigestAfter  string `json:"digest_after,omitempty"`
	// Missing are the snapshot's entries that were neither reattached nor finished with evidence; Unexpected the
	// entries a host holds that the snapshot does not list.
	Missing    []ConvID `json:"missing,omitempty"`
	Unexpected []ConvID `json:"unexpected,omitempty"`
	Outcome    Outcome  `json:"outcome"`
	// FailedStage and Cause say where and why a handover that did not commit stopped; RollbackCause why taking the
	// sessions back failed too.
	FailedStage   Stage  `json:"failed_stage,omitempty"`
	Cause         string `json:"cause,omitempty"`
	RollbackCause string `json:"rollback_cause,omitempty"`
}

// Committed reports whether the handover committed.
func (r Report) Committed() bool { return r.Outcome == OutcomeCommitted }

// Attached is a session a node holds again after a handover or a rollback: the snapshot's entry and the stream it
// was attached through.
type Attached struct {
	Entry  Hosted
	Stream Stream
}
