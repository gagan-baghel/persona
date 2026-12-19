package noderunner

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/procinfo"
	"github.com/nwverse/persona/server/internal/sessionhost"
)

// The runners as the stdio session host sees them (docs/operations/node-update.md "Session host handover"): which
// sessions the data directory's runners hold, whether one runs or finished with exit evidence, and attaching to one by
// its own metadata. Everything here is read from the runners' records and process identities, never from a node's
// memory, so a node process that just started answers the same as the one that launched them. The node's
// sessionhost.Host for runners (node/runner_handover.go) is built on these.

// List is every session the runners under dataDir hold: a runner that runs and answers on its socket (running, or
// finished once its child exited), and a runner that ended after its child with only its exit evidence left
// (finished). A name whose owner is gone without evidence is not listed; Reclaim removes it.
func List(ctx context.Context, dataDir string) ([]sessionhost.Hosted, error) {
	convs := map[string]bool{}
	for _, root := range runnerRoots(dataDir) {
		entries, err := os.ReadDir(root)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			for _, suffix := range []string{".json", ".ended"} {
				if conv, ok := strings.CutSuffix(e.Name(), suffix); ok && validID.MatchString(conv) {
					convs[conv] = true
				}
			}
		}
	}
	var out []sessionhost.Hosted
	for _, conv := range slices.Sorted(maps.Keys(convs)) {
		if h, ok := hosted(ctx, dataDir, conv); ok {
			out = append(out, h)
		}
	}
	return out, nil
}

// Probe is what conv's runner says of its session now: alive (the runner runs and answers, its child runs), exited
// (exit evidence: the runner's Ended record, or a child no longer running under a runner that still does), or neither,
// for a session no runner accounts for. It never dials the control socket, so the runner's controller is left alone.
func Probe(ctx context.Context, dataDir, conv string) (sessionhost.Health, error) {
	if _, _, err := paths(dataDir, conv); err != nil {
		return sessionhost.Health{}, err
	}
	h, ok := hosted(ctx, dataDir, conv)
	if !ok {
		return sessionhost.Health{}, nil
	}
	health := sessionhost.Health{ChildPID: h.ChildPID, ChildStart: h.ChildStart, OutSeq: h.OutSeq, InSeq: h.InSeq}
	if h.Phase == sessionhost.PhaseFinished {
		health.Exited = true
	} else {
		health.Alive = true
	}
	return health, nil
}

// Attach becomes the controller of the runner that holds conv now, by the identity its metadata names, and resumes its
// output after last (Adopt). The runner replays strictly later events; a cursor older than its retention fails with
// the host's replay-gap error and nothing is attached.
func Attach(ctx context.Context, dataDir, conv string, last uint64) (*Client, runnerproto.Metadata, error) {
	_, metaPath, err := paths(dataDir, conv)
	if err != nil {
		return nil, runnerproto.Metadata{}, err
	}
	m, err := ReadMetadata(metaPath)
	if err != nil {
		return nil, m, err
	}
	return Adopt(ctx, dataDir, conv, m.PID, m.StartTime, last)
}

// hosted is conv's session as its runner records it, and whether any runner accounts for it.
func hosted(ctx context.Context, dataDir, conv string) (sessionhost.Hosted, bool) {
	socket, metaPath, err := paths(dataDir, conv)
	if err != nil {
		return sessionhost.Hosted{}, false
	}
	h := sessionhost.Hosted{Conv: sessionhost.ConvID(conv), HostImpl: sessionhost.ImplNodeRunner}
	ended, hasEnded := readEnded(dataDir, conv)
	m, err := ReadMetadata(metaPath)
	if err == nil && m.Conv == conv && m.Socket == socket && (osproc.ProcIdentity{Start: m.StartTime}).StillIs(m.PID) && answered(ctx, socket) {
		h.Runtime, h.HostPID, h.HostStart, h.ChildPID, h.ChildStart = m.Runtime, m.PID, m.StartTime, m.ChildPID, m.ChildStartTime
		h.Phase = sessionhost.PhaseRunning
		if hasEnded && ended.PID == m.PID && ended.StartTime == m.StartTime {
			h.OutSeq, h.InSeq, h.Phase = ended.OutSeq, ended.InSeq, sessionhost.PhaseFinished
		} else if childGone(m) {
			h.Phase = sessionhost.PhaseFinished // the runner still holds its cache; its child is gone
		}
		return h, true
	}
	if !hasEnded {
		return sessionhost.Hosted{}, false
	}
	h.Runtime, h.HostPID, h.HostStart, h.ChildPID, h.ChildStart = ended.Runtime, ended.PID, ended.StartTime, ended.ChildPID, ended.ChildStartTime
	h.OutSeq, h.InSeq, h.Phase = ended.OutSeq, ended.InSeq, sessionhost.PhaseFinished
	return h, true
}

// childGone: the metadata names a child by its exact identity, and that process no longer runs. A child the metadata
// cannot identify is never counted gone.
func childGone(m runnerproto.Metadata) bool {
	return m.ChildPID > 1 && m.ChildStartTime != "" && !(osproc.ProcIdentity{Start: m.ChildStartTime}).StillIs(m.ChildPID)
}

// readEnded is conv's exit evidence, its child start mark in procinfo's canonical form as ReadMetadata gives it.
func readEnded(dataDir, conv string) (runnerproto.Ended, bool) {
	_, metaPath, err := paths(dataDir, conv)
	if err != nil {
		return runnerproto.Ended{}, false
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(metaPath), conv+".ended"))
	if err != nil {
		return runnerproto.Ended{}, false
	}
	var e runnerproto.Ended
	if json.Unmarshal(b, &e) != nil || e.Conv != conv || e.PID < 2 || e.StartTime == "" {
		return runnerproto.Ended{}, false
	}
	if canonical, ok := procinfo.CanonicalStartMark(e.ChildStartTime); ok {
		e.ChildStartTime = canonical
	}
	return e, true
}

// writePrivate replaces path atomically with data, readable by this account only.
func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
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
	}
	return err
}
