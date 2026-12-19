package devices

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/sessionhost"
)

func sampleHandoverDigest(gen uint64, convs ...sessionhost.ConvID) string {
	entries := make([]sessionhost.Hosted, 0, len(convs))
	for i, c := range convs {
		entries = append(entries, sessionhost.Hosted{
			Conv:       c,
			Runtime:    "codex",
			HostImpl:   sessionhost.ImplNodeRunner,
			HostPID:    100 + i,
			HostStart:  "host-start",
			ChildPID:   200 + i,
			ChildStart: "child-start",
			Phase:      sessionhost.PhaseRunning,
		})
	}
	return sessionhost.Snapshot{
		SchemaVersion: sessionhost.SchemaHandoverV2,
		Generation:    gen,
		CreatedAt:     time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
		Entries:       entries,
	}.ComputeDigest()
}

func parseStructuredDeployError(t *testing.T, errText string) handoverErrorPayload {
	t.Helper()
	raw, ok := strings.CutPrefix(errText, "handover_verify_failed: ")
	if !ok {
		t.Fatalf("deploy_error %q missing handover_verify_failed prefix", errText)
	}
	var payload handoverErrorPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("deploy_error %q is not valid structured JSON: %v", errText, err)
	}
	return payload
}

func withSwitchingQueueBounds(t *testing.T, maxWait time.Duration, maxCap int) {
	t.Helper()
	prevWait, prevCap := switchingSendMaxWait, switchingSendQueueMax
	switchingSendMaxWait = maxWait
	switchingSendQueueMax = maxCap
	t.Cleanup(func() {
		switchingSendMaxWait = prevWait
		switchingSendQueueMax = prevCap
	})
}

func TestSessionHostCapabilityCompatibility(t *testing.T) {
	without := proto.NodeInfo{
		Protocol:     nodeproto.Version,
		ProtocolMin:  nodeproto.MinManagerVersion,
		Capabilities: []string{nodeproto.Sessions, nodeproto.NodeUpdate},
	}
	if c := compatOf(without); c.Incompatible != "" {
		t.Fatalf("older node without %s rejected as %q", nodeproto.SessionHost, c.Incompatible)
	}
	if nodeHas(without, nodeproto.SessionHost) {
		t.Fatalf("node omitting %s unexpectedly reported true", nodeproto.SessionHost)
	}
	for _, legacy := range []proto.NodeInfo{{Version: "v0.1"}, {}} {
		if nodeHas(legacy, nodeproto.SessionHost) {
			t.Fatalf("pre-handshake node %+v unexpectedly reported %s", legacy, nodeproto.SessionHost)
		}
	}

	with := without
	with.Capabilities = append(slices.Clone(without.Capabilities), nodeproto.SessionHost)
	if c := compatOf(with); c.Incompatible != "" {
		t.Fatalf("node announcing %s rejected as %q", nodeproto.SessionHost, c.Incompatible)
	}
	if !nodeHas(with, nodeproto.SessionHost) {
		t.Fatalf("node announcing %s reported false", nodeproto.SessionHost)
	}

	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "box", Name: "box"})
	d.addEntry(m)
	m.mu.Lock()
	m.info = with
	m.mu.Unlock()
	if d.NodeAnnounced("box", nodeproto.SessionHost) {
		t.Fatal("disconnected machine reported NodeAnnounced true")
	}
	m.mu.Lock()
	m.peer = rpc.New("h", io.Discard)
	m.info = without
	m.mu.Unlock()
	if d.NodeAnnounced("box", nodeproto.SessionHost) {
		t.Fatal("older connected node reported NodeAnnounced true")
	}
	m.mu.Lock()
	m.info = with
	m.mu.Unlock()
	if !d.NodeAnnounced("box", nodeproto.SessionHost) {
		t.Fatal("connected session_host_v1 node reported NodeAnnounced false")
	}
}

func TestVerifySessionHostHandoverMatrix(t *testing.T) {
	now := time.Now().UTC()
	d2 := sampleHandoverDigest(2, "c1", "c2", "c3")
	dOther := sampleHandoverDigest(2, "c1", "c2")
	dEmpty := sampleHandoverDigest(1)

	baseRecord := func() *nodeDeployRecord {
		return &nodeDeployRecord{
			Target:             "v2",
			TransactionID:      "tx-1",
			SessionHost:        true,
			PreviousInstance:   "inst-old",
			PreviousGeneration: 1,
			ExpectedGeneration: 2,
		}
	}
	baseInfo := func() proto.NodeInfo {
		return proto.NodeInfo{
			Version:      "v2",
			Protocol:     nodeproto.Version,
			Capabilities: []string{nodeproto.Sessions, nodeproto.NodeUpdate, nodeproto.NodeInstance, nodeproto.SessionHost},
			Instance:     &proto.NodeInstance{ID: "inst-new", PID: 42, StartedAt: now},
			Handover: &sessionhost.Report{
				Update:       "tx-1",
				Generation:   2,
				Before:       3,
				Reattached:   2,
				Finished:     1,
				DigestBefore: d2,
				DigestAfter:  d2,
				Outcome:      sessionhost.OutcomeCommitted,
			},
		}
	}

	// Passing case: before == reattached + finished (3 == 2 + 1), digest equal, gen +1.
	if verr := verifySessionHostHandover(baseInfo(), baseRecord()); verr != nil {
		t.Fatalf("valid handover rejected: %v", verr)
	}
	if !replacementProcessReady(baseInfo(), baseRecord(), nil, nil, "v1") {
		t.Fatal("replacementProcessReady rejected valid session_host_v1 handover")
	}

	// Passing case: expectedHandoverGeneration never fabricates generation 1 when no prior
	// generation was observed (first deploy or post-cold-start).
	if got := expectedHandoverGeneration(nil); got != 0 {
		t.Fatalf("expectedHandoverGeneration(nil) = %d, want 0", got)
	}
	if got := expectedHandoverGeneration(&nodeDeployRecord{SessionHost: false, PreviousGeneration: 3}); got != 0 {
		t.Fatalf("expectedHandoverGeneration(non-sessionhost) = %d, want 0", got)
	}
	if got := expectedHandoverGeneration(&nodeDeployRecord{SessionHost: true}); got != 0 {
		t.Fatalf("expectedHandoverGeneration(cold start) = %d, want 0", got)
	}
	if got := expectedHandoverGeneration(&nodeDeployRecord{SessionHost: true, PreviousGeneration: 3}); got != 4 {
		t.Fatalf("expectedHandoverGeneration(prev=3) = %d, want 4", got)
	}
	if got := expectedHandoverGeneration(&nodeDeployRecord{SessionHost: true, PreviousGeneration: 3, ExpectedGeneration: 4}); got != 4 {
		t.Fatalf("expectedHandoverGeneration(expected=4) = %d, want 4", got)
	}
	if p, e := observedHandoverGeneration(proto.NodeInfo{}); p != 0 || e != 0 {
		t.Fatalf("observedHandoverGeneration(nil) = (%d,%d), want (0,0)", p, e)
	}
	if p, e := observedHandoverGeneration(proto.NodeInfo{Handover: &sessionhost.Report{Generation: 0}}); p != 0 || e != 0 {
		t.Fatalf("observedHandoverGeneration(gen=0) = (%d,%d), want (0,0)", p, e)
	}
	if p, e := observedHandoverGeneration(proto.NodeInfo{Handover: &sessionhost.Report{Generation: 3, Outcome: sessionhost.OutcomeCommitted}}); p != 3 || e != 4 {
		t.Fatalf("observedHandoverGeneration(committed gen=3) = (%d,%d), want (3,4)", p, e)
	}
	if p, e := observedHandoverGeneration(proto.NodeInfo{Handover: &sessionhost.Report{Generation: 3, Outcome: sessionhost.OutcomeRollbackFailed}}); p != 0 || e != 0 {
		t.Fatalf("observedHandoverGeneration(rollback_failed gen=3) = (%d,%d), want (0,0)", p, e)
	}

	// Passing case: zero sessions (0 == 0 + 0) on first handover (cold start, no prior generation).
	zeroInfo := baseInfo()
	zeroInfo.Handover = &sessionhost.Report{
		Update:       "tx-0",
		Generation:   1,
		Before:       0,
		Reattached:   0,
		Finished:     0,
		DigestBefore: dEmpty,
		DigestAfter:  dEmpty,
		Outcome:      sessionhost.OutcomeCommitted,
	}
	zeroRecord := &nodeDeployRecord{
		Target:           "v2",
		TransactionID:    "tx-0",
		SessionHost:      true,
		PreviousInstance: "inst-old",
	}
	if verr := verifySessionHostHandover(zeroInfo, zeroRecord); verr != nil {
		t.Fatalf("zero-session handover rejected: %v", verr)
	}

	// Passing case: cold start after N=3 prior committed handovers on disk (pre-deploy
	// node.info.handover == nil, so ExpectedGeneration == 0), replacement reports Generation=4
	// bound to the active TransactionID.
	d4 := sampleHandoverDigest(4, "c1", "c2")
	coldInfo := baseInfo()
	coldInfo.Handover = &sessionhost.Report{
		Update:       "tx-cold",
		Generation:   4,
		Before:       2,
		Reattached:   2,
		Finished:     0,
		DigestBefore: d4,
		DigestAfter:  d4,
		Outcome:      sessionhost.OutcomeCommitted,
	}
	coldRecord := &nodeDeployRecord{
		Target:           "v2",
		TransactionID:    "tx-cold",
		SessionHost:      true,
		PreviousInstance: "inst-old",
	}
	if verr := verifySessionHostHandover(coldInfo, coldRecord); verr != nil {
		t.Fatalf("cold-start generation 4 handover rejected: %v", verr)
	}
	if !replacementProcessReady(coldInfo, coldRecord, nil, nil, "v1") {
		t.Fatal("replacementProcessReady rejected valid cold-start generation 4 handover")
	}

	cases := []struct {
		name     string
		mutate   func(*proto.NodeInfo, *nodeDeployRecord)
		wantCode string
		terminal bool
		check    func(t *testing.T, p handoverErrorPayload)
	}{
		{
			name: "count mismatch before != reattached + finished",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Reattached = 1
				info.Handover.Finished = 1
			},
			wantCode: "count_mismatch",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if p.Before != 3 || p.Reattached != 1 || p.Finished != 1 {
					t.Fatalf("unexpected counts: %+v", p)
				}
			},
		},
		{
			name: "negative counts rejected",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Before = 0
				info.Handover.Reattached = 1
				info.Handover.Finished = -1
			},
			wantCode: "count_mismatch",
			terminal: true,
		},
		{
			name: "digest mismatch",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.DigestAfter = dOther
			},
			wantCode: "digest_mismatch",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if p.DigestBefore != d2 || p.DigestAfter != dOther {
					t.Fatalf("digests not preserved: %+v", p)
				}
			},
		},
		{
			name: "digest missing",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.DigestAfter = ""
			},
			wantCode: "digest_missing",
			terminal: true,
		},
		{
			name: "digest invalid format",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.DigestBefore = "sha256:short"
				info.Handover.DigestAfter = "sha256:short"
			},
			wantCode: "digest_invalid",
			terminal: true,
		},
		{
			name: "missing sessions sorted deterministically",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Missing = []sessionhost.ConvID{"c3", "c1"}
			},
			wantCode: "sessions_missing",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if !slices.Equal(p.Missing, []sessionhost.ConvID{"c1", "c3"}) {
					t.Fatalf("missing = %v, want [c1 c3]", p.Missing)
				}
			},
		},
		{
			name: "unexpected sessions rejected",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Unexpected = []sessionhost.ConvID{"c-extra"}
			},
			wantCode: "sessions_unexpected",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if !slices.Equal(p.Unexpected, []sessionhost.ConvID{"c-extra"}) {
					t.Fatalf("unexpected = %v, want [c-extra]", p.Unexpected)
				}
			},
		},
		{
			name: "generation skipped is terminal",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Generation = 3
			},
			wantCode: "generation_mismatch",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if p.Generation != 3 || p.ExpectedGeneration != 2 {
					t.Fatalf("generation = %d expected = %d", p.Generation, p.ExpectedGeneration)
				}
			},
		},
		{
			name: "generation unchanged with matching tx is terminal",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Generation = 1
			},
			wantCode: "generation_mismatch",
			terminal: true,
		},
		{
			name: "generation unchanged without tx waits pending",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Update = ""
				info.Handover.Generation = 1
			},
			wantCode: "generation_mismatch",
			terminal: false,
		},
		{
			name: "generation zero is terminal",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Generation = 0
			},
			wantCode: "generation_mismatch",
			terminal: true,
		},
		{
			name: "rolled back outcome carries stage and causes",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Outcome = sessionhost.OutcomeRolledBack
				info.Handover.FailedStage = sessionhost.StageVerify
				info.Handover.Cause = "probe failed"
				info.Handover.RollbackCause = "partial"
			},
			wantCode: "outcome_not_committed",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if p.Outcome != sessionhost.OutcomeRolledBack || p.FailedStage != sessionhost.StageVerify || p.Cause != "probe failed" || p.RollbackCause != "partial" {
					t.Fatalf("rollback metadata lost: %+v", p)
				}
			},
		},
		{
			name: "empty outcome stays pending",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Outcome = ""
			},
			wantCode: "outcome_not_committed",
			terminal: false,
		},
		{
			name: "update_id mismatch at new generation is terminal",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover.Update = "tx-other"
			},
			wantCode: "update_id_mismatch",
			terminal: true,
		},
		{
			name: "capability downgrade on replacement is terminal",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Capabilities = []string{nodeproto.Sessions, nodeproto.NodeUpdate, nodeproto.NodeInstance}
			},
			wantCode: "capability_missing",
			terminal: true,
		},
		{
			name: "missing instance stays pending",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Instance = nil
			},
			wantCode: "instance_missing",
			terminal: false,
		},
		{
			name: "unchanged instance stays pending",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Instance = &proto.NodeInstance{ID: "inst-old", PID: 42, StartedAt: now}
			},
			wantCode: "instance_unchanged",
			terminal: false,
		},
		{
			name: "missing handover report stays pending",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Handover = nil
			},
			wantCode: "handover_missing",
			terminal: false,
		},
		{
			name: "in-place rollback on previous instance surfaces immediately",
			mutate: func(info *proto.NodeInfo, _ *nodeDeployRecord) {
				info.Instance = &proto.NodeInstance{ID: "inst-old", PID: 42, StartedAt: now}
				info.Handover.Outcome = sessionhost.OutcomeRefused
				info.Handover.FailedStage = sessionhost.StageFreeze
				info.Handover.Cause = "freeze timed out"
			},
			wantCode: "outcome_not_committed",
			terminal: true,
		},
		{
			name: "cold start with generation zero is rejected",
			mutate: func(info *proto.NodeInfo, rec *nodeDeployRecord) {
				rec.PreviousGeneration = 0
				rec.ExpectedGeneration = 0
				info.Handover.Generation = 0
			},
			wantCode: "generation_mismatch",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if p.ExpectedGeneration != 0 || p.Generation != 0 {
					t.Fatalf("expected (gen=0, expected=0), got (%d, %d)", p.Generation, p.ExpectedGeneration)
				}
			},
		},
		{
			name: "cold start with mismatched update_id is rejected",
			mutate: func(info *proto.NodeInfo, rec *nodeDeployRecord) {
				rec.PreviousGeneration = 0
				rec.ExpectedGeneration = 0
				info.Handover.Generation = 4
				info.Handover.Update = "tx-stale"
			},
			wantCode: "update_id_mismatch",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if p.ExpectedGeneration != 0 || p.UpdateID != "tx-stale" {
					t.Fatalf("unexpected cold-start mismatch payload: %+v", p)
				}
			},
		},
		{
			name: "cold start with empty update_id is rejected",
			mutate: func(info *proto.NodeInfo, rec *nodeDeployRecord) {
				rec.PreviousGeneration = 0
				rec.ExpectedGeneration = 0
				info.Handover.Generation = 4
				info.Handover.Update = ""
			},
			wantCode: "update_id_mismatch",
			terminal: true,
			check: func(t *testing.T, p handoverErrorPayload) {
				if p.ExpectedGeneration != 0 || p.UpdateID != "" {
					t.Fatalf("unexpected cold-start empty-update payload: %+v", p)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := baseInfo()
			rec := baseRecord()
			tc.mutate(&info, rec)
			verr := verifySessionHostHandover(info, rec)
			if verr == nil {
				t.Fatalf("expected failure %q, got nil", tc.wantCode)
			}
			if verr.code != tc.wantCode || verr.terminal != tc.terminal {
				t.Fatalf("got code=%q terminal=%v, want code=%q terminal=%v (err=%v)",
					verr.code, verr.terminal, tc.wantCode, tc.terminal, verr)
			}
			if replacementProcessReady(info, rec, nil, nil, "v1") {
				t.Fatalf("replacementProcessReady accepted failing handover %q", tc.wantCode)
			}
			payload := parseStructuredDeployError(t, verr.Error())
			if payload.Code != tc.wantCode {
				t.Fatalf("payload.Code = %q, want %q", payload.Code, tc.wantCode)
			}
			if tc.check != nil {
				tc.check(t, payload)
			}
		})
	}
}

func makeSessionHostNode(m *Machine, prevInstance proto.NodeInstanceID, prevGen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.info.Protocol = nodeproto.Version
	m.info.Capabilities = []string{
		nodeproto.Sessions,
		nodeproto.NodeUpdate,
		nodeproto.NodeUpdateIdle,
		nodeproto.NodeUpdateDrain,
		nodeproto.NodeInstance,
		nodeproto.SessionHost,
	}
	m.info.Instance = &proto.NodeInstance{ID: prevInstance, PID: 100, StartedAt: time.Now().UTC()}
	if prevGen > 0 {
		d := sampleHandoverDigest(prevGen, "c1")
		m.info.Handover = &sessionhost.Report{
			Generation:   prevGen,
			Before:       1,
			Reattached:   1,
			Finished:     0,
			DigestBefore: d,
			DigestAfter:  d,
			Outcome:      sessionhost.OutcomeCommitted,
		}
	}
}

func TestSessionHostDeploySkipsIdleAndConfirmsOnValidHandover(t *testing.T) {
	withShortDrainTimers(t, time.Second, 10*time.Millisecond, time.Second, time.Second)
	h, m, n, bin := linkedDeployFixture(t, kindLink)
	h.opts.Store = newMemStore()
	makeSessionHostNode(m, "inst-old", 1)

	// Any idle poll (sessions.list) must fail the test immediately.
	n.sessionErr = errors.New("sessions.list must not be called for session_host_v1")
	d2 := sampleHandoverDigest(2, "c1", "c2", "c3")
	n.hotCommit = func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.deployPhase != "switching" {
			t.Errorf("commit phase = %q, want switching", m.deployPhase)
		}
		m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
		m.info.Handover = &sessionhost.Report{
			Update:       "update-one",
			Generation:   2,
			Before:       3,
			Reattached:   2,
			Finished:     1,
			DigestBefore: d2,
			DigestAfter:  d2,
			Outcome:      sessionhost.OutcomeCommitted,
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	record := nodeDeployRecord{Target: h.hubVersion(), State: "queued"}
	m.runRPCDeployment(ctx, nodePackage{Version: record.Target, path: bin}, record)

	if s := m.snapshot(); s.Deploying || s.DeployError != "" || s.DeployPhase != "" {
		t.Fatalf("unexpected final snapshot: %+v", s)
	}
	var saved nodeDeployRecord
	found, err := h.opts.Store.Setting(ctx, m.deployRecordKey(), &saved)
	if err != nil || !found || saved.State != "succeeded" || !saved.SessionHost || saved.PreviousGeneration != 1 || saved.ExpectedGeneration != 2 {
		t.Fatalf("saved record = %+v found=%v err=%v", saved, found, err)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.begin != 1 || n.commits != 1 || n.confirms != 1 || n.aborts != 0 {
		t.Fatalf("begin=%d commits=%d confirms=%d aborts=%d", n.begin, n.commits, n.confirms, n.aborts)
	}
}

func TestSessionHostDeployEventuallyReattachesViaNodeInfoPoll(t *testing.T) {
	withShortDrainTimers(t, 2*time.Second, 10*time.Millisecond, time.Second, time.Second)
	h, m, n, bin := linkedDeployFixture(t, kindLink)
	h.opts.Store = newMemStore()
	makeSessionHostNode(m, "inst-old", 0)
	n.sessionErr = errors.New("sessions.list must not be called")

	d1 := sampleHandoverDigest(1, "c1", "c2")
	n.hotCommit = func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
		m.info.Handover = nil // Reattach still running when replacement first connects.
	}
	n.hotInfo = func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.info.Handover = &sessionhost.Report{
			Update:       "update-one",
			Generation:   1,
			Before:       2,
			Reattached:   2,
			Finished:     0,
			DigestBefore: d1,
			DigestAfter:  d1,
			Outcome:      sessionhost.OutcomeCommitted,
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	record := nodeDeployRecord{Target: h.hubVersion(), State: "queued"}
	if err := m.performRPCDeployment(ctx, bin, &record); err != nil {
		t.Fatalf("expected eventual handover confirmation, got %v", err)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.infoCalls == 0 || n.confirms != 1 {
		t.Fatalf("infoCalls=%d confirms=%d", n.infoCalls, n.confirms)
	}
	if record.PreviousGeneration != 0 || record.ExpectedGeneration != 0 {
		t.Fatalf("cold-start deploy should not invent expected generation: prev=%d expected=%d", record.PreviousGeneration, record.ExpectedGeneration)
	}
}

func TestSessionHostDeployAfterColdStartAcceptsHigherGeneration(t *testing.T) {
	t.Run("accepts_generation_4_with_matching_transaction", func(t *testing.T) {
		withShortDrainTimers(t, time.Second, 10*time.Millisecond, time.Second, time.Second)
		h, m, n, bin := linkedDeployFixture(t, kindLink)
		h.opts.Store = newMemStore()
		// Node cold-started after 3 prior committed handovers on disk: pre-deploy Handover is nil.
		makeSessionHostNode(m, "inst-old", 0)
		n.sessionErr = errors.New("sessions.list must not be called")

		d4 := sampleHandoverDigest(4, "c1", "c2")
		n.hotCommit = func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
			m.info.Handover = &sessionhost.Report{
				Update:       "update-one",
				Generation:   4,
				Before:       2,
				Reattached:   2,
				Finished:     0,
				DigestBefore: d4,
				DigestAfter:  d4,
				Outcome:      sessionhost.OutcomeCommitted,
			}
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		record := nodeDeployRecord{Target: h.hubVersion(), State: "queued"}
		m.runRPCDeployment(ctx, nodePackage{Version: record.Target, path: bin}, record)

		if s := m.snapshot(); s.Deploying || s.DeployError != "" || s.DeployPhase != "" {
			t.Fatalf("unexpected final snapshot after cold-start handover: %+v", s)
		}
		var saved nodeDeployRecord
		found, err := h.opts.Store.Setting(ctx, m.deployRecordKey(), &saved)
		if err != nil || !found || saved.State != "succeeded" || !saved.SessionHost || saved.PreviousGeneration != 0 || saved.ExpectedGeneration != 0 {
			t.Fatalf("saved record = %+v found=%v err=%v", saved, found, err)
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.confirms != 1 {
			t.Fatalf("confirms = %d, want 1", n.confirms)
		}
	})

	t.Run("rejects_stale_update_id_and_zero_generation", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			gen      uint64
			updateID sessionhost.UpdateID
			wantCode string
		}{
			{name: "stale_update_id", gen: 4, updateID: "update-old", wantCode: "update_id_mismatch"},
			{name: "empty_update_id", gen: 4, updateID: "", wantCode: "update_id_mismatch"},
			{name: "zero_generation", gen: 0, updateID: "update-one", wantCode: "generation_mismatch"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				withShortDrainTimers(t, 2*time.Second, 10*time.Millisecond, time.Second, time.Second)
				h, m, n, bin := linkedDeployFixture(t, kindLink)
				h.opts.Store = newMemStore()
				makeSessionHostNode(m, "inst-old", 0)
				n.sessionErr = errors.New("sessions.list must not be called")

				d4 := sampleHandoverDigest(4, "c1")
				n.hotCommit = func() {
					m.mu.Lock()
					defer m.mu.Unlock()
					m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
					m.info.Handover = &sessionhost.Report{
						Update:       tc.updateID,
						Generation:   tc.gen,
						Before:       1,
						Reattached:   1,
						Finished:     0,
						DigestBefore: d4,
						DigestAfter:  d4,
						Outcome:      sessionhost.OutcomeCommitted,
					}
				}

				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				record := nodeDeployRecord{Target: h.hubVersion(), State: "queued"}
				m.runRPCDeployment(ctx, nodePackage{Version: record.Target, path: bin}, record)

				var saved nodeDeployRecord
				found, err := h.opts.Store.Setting(ctx, m.deployRecordKey(), &saved)
				if err != nil || !found || saved.State != "failed" {
					t.Fatalf("saved = %+v found=%v err=%v", saved, found, err)
				}
				payload := parseStructuredDeployError(t, saved.Error)
				if payload.Code != tc.wantCode {
					t.Fatalf("code = %q, want %q (raw=%q)", payload.Code, tc.wantCode, saved.Error)
				}
				n.mu.Lock()
				confirms := n.confirms
				n.mu.Unlock()
				if confirms != 0 {
					t.Fatalf("confirms = %d, want 0", confirms)
				}
			})
		}
	})
}

func TestSessionHostDeploySurfacesInPlaceFailureViaNodeInfoPoll(t *testing.T) {
	for _, tc := range []struct {
		name    string
		report  sessionhost.Report
		outcome sessionhost.Outcome
		stage   sessionhost.Stage
	}{
		{
			name: "freeze_refused_same_peer_old_version",
			report: sessionhost.Report{
				Update:      "update-one",
				Generation:  0,
				Outcome:     sessionhost.OutcomeRefused,
				FailedStage: sessionhost.StageFreeze,
				Cause:       "freeze timed out",
			},
			outcome: sessionhost.OutcomeRefused,
			stage:   sessionhost.StageFreeze,
		},
		{
			name: "spawn_rolled_back_same_peer_old_version",
			report: sessionhost.Report{
				Update:       "update-one",
				Generation:   2,
				Before:       1,
				Reattached:   1,
				Finished:     0,
				DigestBefore: sampleHandoverDigest(2, "c1"),
				DigestAfter:  sampleHandoverDigest(2, "c1"),
				Outcome:      sessionhost.OutcomeRolledBack,
				FailedStage:  sessionhost.StageSpawn,
				Cause:        "spawn exited with status 1",
			},
			outcome: sessionhost.OutcomeRolledBack,
			stage:   sessionhost.StageSpawn,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Long confirm timeout (10s) vs shorter ctx (2s): proves fast-path returns via
			// same-peer node.info refresh instead of waiting for confirmation timeout.
			withShortDrainTimers(t, 10*time.Second, 10*time.Millisecond, time.Second, time.Second)
			h, m, n, bin := linkedDeployFixture(t, kindLink)
			h.opts.Store = newMemStore()
			makeSessionHostNode(m, "inst-old", 1)
			n.sessionErr = errors.New("sessions.list must not be called")
			n.stayOld = true // Old process never switches peer or version.

			var polls atomic.Int32
			rep := tc.report
			n.hotInfo = func() {
				if polls.Add(1) < 2 {
					return
				}
				m.mu.Lock()
				defer m.mu.Unlock()
				cp := rep
				m.info.Handover = &cp
			}

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			record := nodeDeployRecord{Target: h.hubVersion(), State: "queued"}
			m.runRPCDeployment(ctx, nodePackage{Version: record.Target, path: bin}, record)
			if ctx.Err() != nil {
				t.Fatalf("deploy did not fail fast on same-peer node.info report: %v", ctx.Err())
			}

			var saved nodeDeployRecord
			found, err := h.opts.Store.Setting(t.Context(), m.deployRecordKey(), &saved)
			if err != nil || !found || saved.State != "failed" {
				t.Fatalf("saved = %+v found=%v err=%v", saved, found, err)
			}
			payload := parseStructuredDeployError(t, saved.Error)
			if payload.Code != "outcome_not_committed" || payload.Outcome != tc.outcome || payload.FailedStage != tc.stage {
				t.Fatalf("payload = %+v, want outcome_not_committed / %s / %s", payload, tc.outcome, tc.stage)
			}
			snap := m.snapshot()
			if snap.Deploying || snap.DeployError != saved.Error {
				t.Fatalf("snapshot = %+v, want DeployError=%q", snap, saved.Error)
			}
			if m.isSwitching() {
				t.Fatal("failed in-place handover left switching queue active")
			}
			n.mu.Lock()
			infoCalls, confirms := n.infoCalls, n.confirms
			n.mu.Unlock()
			if infoCalls < 2 || confirms != 0 {
				t.Fatalf("infoCalls=%d confirms=%d, want >=2 / 0", infoCalls, confirms)
			}
		})
	}
}

func TestSessionHostDeployRejectsFailuresWithStructuredDeployError(t *testing.T) {
	d2 := sampleHandoverDigest(2, "c1", "c2")
	dWrong := sampleHandoverDigest(2, "c1")

	cases := []struct {
		name     string
		setup    func(m *Machine)
		wantCode string
	}{
		{
			name: "digest_mismatch",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = &sessionhost.Report{
					Update:       "update-one",
					Generation:   2,
					Before:       2,
					Reattached:   2,
					Finished:     0,
					DigestBefore: d2,
					DigestAfter:  dWrong,
					Outcome:      sessionhost.OutcomeCommitted,
				}
			},
			wantCode: "digest_mismatch",
		},
		{
			name: "count_mismatch",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = &sessionhost.Report{
					Update:       "update-one",
					Generation:   2,
					Before:       2,
					Reattached:   1,
					Finished:     0,
					DigestBefore: d2,
					DigestAfter:  d2,
					Outcome:      sessionhost.OutcomeCommitted,
				}
			},
			wantCode: "count_mismatch",
		},
		{
			name: "sessions_missing",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = &sessionhost.Report{
					Update:       "update-one",
					Generation:   2,
					Before:       2,
					Reattached:   2,
					Finished:     0,
					DigestBefore: d2,
					DigestAfter:  d2,
					Missing:      []sessionhost.ConvID{"c2"},
					Outcome:      sessionhost.OutcomeCommitted,
				}
			},
			wantCode: "sessions_missing",
		},
		{
			name: "sessions_unexpected",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = &sessionhost.Report{
					Update:       "update-one",
					Generation:   2,
					Before:       2,
					Reattached:   2,
					Finished:     0,
					DigestBefore: d2,
					DigestAfter:  d2,
					Unexpected:   []sessionhost.ConvID{"c-rogue"},
					Outcome:      sessionhost.OutcomeCommitted,
				}
			},
			wantCode: "sessions_unexpected",
		},
		{
			name: "generation_skipped",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = &sessionhost.Report{
					Update:       "update-one",
					Generation:   3,
					Before:       2,
					Reattached:   2,
					Finished:     0,
					DigestBefore: d2,
					DigestAfter:  d2,
					Outcome:      sessionhost.OutcomeCommitted,
				}
			},
			wantCode: "generation_mismatch",
		},
		{
			name: "generation_not_incremented_timeout",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = &sessionhost.Report{
					Generation:   1,
					Before:       1,
					Reattached:   1,
					Finished:     0,
					DigestBefore: sampleHandoverDigest(1, "c1"),
					DigestAfter:  sampleHandoverDigest(1, "c1"),
					Outcome:      sessionhost.OutcomeCommitted,
				}
			},
			wantCode: "generation_mismatch",
		},
		{
			name: "rolled_back_outcome",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = &sessionhost.Report{
					Update:        "update-one",
					Generation:    2,
					Before:        2,
					Reattached:    1,
					Finished:      0,
					DigestBefore:  d2,
					DigestAfter:   d2,
					Missing:       []sessionhost.ConvID{"c2"},
					Outcome:       sessionhost.OutcomeRolledBack,
					FailedStage:   sessionhost.StageVerify,
					Cause:         "attach failed",
					RollbackCause: "",
				}
			},
			wantCode: "outcome_not_committed",
		},
		{
			name: "capability_downgrade",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Capabilities = []string{nodeproto.Sessions, nodeproto.NodeUpdate, nodeproto.NodeInstance}
				m.info.Handover = nil
			},
			wantCode: "capability_missing",
		},
		{
			name: "handover_missing_timeout",
			setup: func(m *Machine) {
				m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 100, StartedAt: time.Now().UTC()}
				m.info.Handover = nil
			},
			wantCode: "handover_missing",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withShortDrainTimers(t, 150*time.Millisecond, 10*time.Millisecond, time.Second, time.Second)
			h, m, n, bin := linkedDeployFixture(t, kindLink)
			h.opts.Store = newMemStore()
			makeSessionHostNode(m, "inst-old", 1)
			n.sessionErr = errors.New("sessions.list must not be called")
			n.hotCommit = func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				tc.setup(m)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			record := nodeDeployRecord{Target: h.hubVersion(), State: "queued"}
			m.runRPCDeployment(ctx, nodePackage{Version: record.Target, path: bin}, record)

			var saved nodeDeployRecord
			found, err := h.opts.Store.Setting(ctx, m.deployRecordKey(), &saved)
			if err != nil || !found || saved.State != "failed" {
				t.Fatalf("saved = %+v found=%v err=%v", saved, found, err)
			}
			payload := parseStructuredDeployError(t, saved.Error)
			if payload.Code != tc.wantCode {
				t.Fatalf("saved error code = %q, want %q (raw=%q)", payload.Code, tc.wantCode, saved.Error)
			}
			// Structured deploy_error must remain visible on the machine snapshot even while
			// the unconfirmed replacement instance is still connected before watchdog rollback.
			snap := m.snapshot()
			if snap.Deploying || snap.DeployError != saved.Error {
				t.Fatalf("snapshot DeployError = %q, want %q (deploying=%v)", snap.DeployError, saved.Error, snap.Deploying)
			}
			n.mu.Lock()
			defer n.mu.Unlock()
			if n.confirms != 0 {
				t.Fatalf("sent node.update.confirm on failed handover %q (%d times)", tc.wantCode, n.confirms)
			}
		})
	}
}

func TestSessionHostDeployDoesNotRetryNodeUpdateBusy(t *testing.T) {
	withShortDrainTimers(t, time.Second, 10*time.Millisecond, time.Second, time.Second)
	h, m, n, bin := linkedDeployFixture(t, kindLink)
	h.opts.Store = newMemStore()
	makeSessionHostNode(m, "inst-old", 0)
	n.sessionErr = errors.New("sessions.list must not be called")
	n.busyCommit = true

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	record := nodeDeployRecord{Target: h.hubVersion(), State: "queued"}
	err := m.performRPCDeployment(ctx, bin, &record)
	if err == nil {
		t.Fatal("expected busy commit refusal to fail without legacy retry")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.begin != 1 || n.commits != 1 || n.aborts != 1 || n.confirms != 0 {
		t.Fatalf("begin=%d commits=%d aborts=%d confirms=%d, want 1/1/1/0", n.begin, n.commits, n.aborts, n.confirms)
	}
	if m.isSwitching() {
		t.Fatal("failed commit left switching queue active")
	}
}

func TestSessionHostReconnectCannotDowngradeOrSkipVerification(t *testing.T) {
	t.Run("failed record blocks downgraded replacement", func(t *testing.T) {
		h, m, n, _ := linkedDeployFixture(t, kindLink)
		h.opts.Store = newMemStore()
		record := nodeDeployRecord{
			Target:             h.hubVersion(),
			State:              "failed",
			Phase:              "",
			Error:              "handover_verify_failed: prior mismatch",
			SessionHost:        true,
			PreviousInstance:   "inst-old",
			PreviousGeneration: 1,
			ExpectedGeneration: 2,
		}
		if err := m.saveDeployRecord(t.Context(), record); err != nil {
			t.Fatal(err)
		}
		m.mu.Lock()
		m.info.Version = h.hubVersion()
		m.info.Protocol = nodeproto.Version
		m.info.Capabilities = []string{nodeproto.Sessions, nodeproto.NodeUpdate, nodeproto.NodeInstance}
		m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 55, StartedAt: time.Now().UTC()}
		info, peer := m.info, m.peer
		m.mu.Unlock()

		m.nodeUpdateConnected(t.Context(), peer, info)
		n.mu.Lock()
		confirms := n.confirms
		n.mu.Unlock()
		if confirms != 0 {
			t.Fatalf("downgraded replacement confirmed %d times", confirms)
		}
		if snap := m.snapshot(); snap.DeployError != record.Error {
			t.Fatalf("snapshot DeployError = %q, want %q", snap.DeployError, record.Error)
		}
	})

	t.Run("hub restart resumes pending session_host_v1 handover even with auto-update off", func(t *testing.T) {
		withShortDrainTimers(t, 2*time.Second, 10*time.Millisecond, time.Second, time.Second)
		h, m, n, _ := linkedDeployFixture(t, kindLink)
		h.cfg.AutoUpdateNodes = false
		h.opts.Store = newMemStore()
		makeSessionHostNode(m, "inst-new", 0)
		m.mu.Lock()
		m.info.Version = h.hubVersion()
		m.info.Handover = nil // Still finishing reattach on reconnect.
		info, peer := m.info, m.peer
		m.mu.Unlock()

		d2 := sampleHandoverDigest(2, "c1")
		n.hotInfo = func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.info.Handover = &sessionhost.Report{
				Update:       "tx-resume",
				Generation:   2,
				Before:       1,
				Reattached:   1,
				Finished:     0,
				DigestBefore: d2,
				DigestAfter:  d2,
				Outcome:      sessionhost.OutcomeCommitted,
			}
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := m.saveDeployRecord(ctx, nodeDeployRecord{
			Target:             h.hubVersion(),
			TransactionID:      "tx-resume",
			State:              "queued",
			Phase:              "switching",
			SessionHost:        true,
			PreviousInstance:   "inst-old",
			PreviousGeneration: 1,
			ExpectedGeneration: 2,
		}); err != nil {
			t.Fatal(err)
		}
		m.nodeUpdateConnected(ctx, peer, info)
		waitMachineFast(t, m, 2*time.Second, func(s proto.Machine) bool { return !s.Deploying && s.DeployError == "" })
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.begin != 0 || n.commits != 0 || n.confirms != 1 {
			t.Fatalf("begin=%d commits=%d confirms=%d, want 0/0/1", n.begin, n.commits, n.confirms)
		}
	})

	t.Run("hub restart surfaces terminal mismatch without re-transferring", func(t *testing.T) {
		h, m, n, _ := linkedDeployFixture(t, kindLink)
		h.cfg.AutoUpdateNodes = false
		h.opts.Store = newMemStore()
		makeSessionHostNode(m, "inst-new", 0)
		d2 := sampleHandoverDigest(2, "c1")
		dBad := sampleHandoverDigest(2, "c2")
		m.mu.Lock()
		m.info.Version = h.hubVersion()
		m.info.Handover = &sessionhost.Report{
			Update:       "tx-bad",
			Generation:   2,
			Before:       1,
			Reattached:   1,
			Finished:     0,
			DigestBefore: d2,
			DigestAfter:  dBad,
			Outcome:      sessionhost.OutcomeCommitted,
		}
		info, peer := m.info, m.peer
		m.mu.Unlock()

		ctx := t.Context()
		if err := m.saveDeployRecord(ctx, nodeDeployRecord{
			Target:             h.hubVersion(),
			TransactionID:      "tx-bad",
			State:              "queued",
			Phase:              "switching",
			SessionHost:        true,
			PreviousInstance:   "inst-old",
			PreviousGeneration: 1,
			ExpectedGeneration: 2,
		}); err != nil {
			t.Fatal(err)
		}
		m.nodeUpdateConnected(ctx, peer, info)
		snap := m.snapshot()
		if snap.Deploying {
			t.Fatal("started worker on terminal handover mismatch")
		}
		payload := parseStructuredDeployError(t, snap.DeployError)
		if payload.Code != "digest_mismatch" {
			t.Fatalf("code = %q, want digest_mismatch", payload.Code)
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.begin != 0 || n.confirms != 0 {
			t.Fatalf("begin=%d confirms=%d, want 0/0", n.begin, n.confirms)
		}
	})
}

func TestLegacyNodeWithoutSessionHostRoutesToLegacyFlow(t *testing.T) {
	_, m, n, bin := linkedDeployFixture(t, kindLink)
	// Node without session_host_v1 keeps legacy waiting_idle isolation in deploy_legacy.go.
	m.mu.Lock()
	m.info.Protocol = nodeproto.Version
	m.info.Capabilities = []string{nodeproto.Sessions, nodeproto.NodeUpdate}
	m.mu.Unlock()
	n.busySession = true

	record := nodeDeployRecord{Target: "new-build", State: "queued"}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := m.performRPCDeployment(ctx, bin, &record); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("legacy node err = %v, want DeadlineExceeded waiting for idle", err)
	}
	if record.Phase != "waiting_idle" || record.SessionHost {
		t.Fatalf("legacy record mutated unexpectedly: %+v", record)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.begin != 0 || n.commits != 0 {
		t.Fatalf("legacy busy node started transfer: begin=%d commits=%d", n.begin, n.commits)
	}
}

func TestSessionSendQueuesDuringSwitchingAndResumesSeamlessly(t *testing.T) {
	withShortDrainTimers(t, 3*time.Second, 10*time.Millisecond, time.Second, time.Second)
	withSwitchingQueueBounds(t, 5*time.Second, 16)
	h, m, n, bin := linkedDeployFixture(t, kindLink)
	h.opts.Store = newMemStore()
	makeSessionHostNode(m, "inst-old", 1)
	n.sessionErr = errors.New("sessions.list must not be called")

	// Track session.send and assistant.send calls arriving on the replacement node.
	var deliveredMu sync.Mutex
	var delivered []string
	var oldPeerSends atomic.Int32
	origHandle := n.peer.OnRequest
	n.peer.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method == "session.send" || method == "assistant.send" {
			oldPeerSends.Add(1)
			return nil, errors.New("old peer received " + method + " during switching")
		}
		return origHandle(ctx, method, params)
	}

	commitEntered := make(chan struct{})
	n.stayOld = true
	n.hotCommit = func() {
		// Simulate the node disconnecting on kindLink during Spawn (no warmUntil on kindLink).
		m.mu.Lock()
		m.online = false
		m.peer = nil
		m.mu.Unlock()
		close(commitEntered)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	run, err := m.startRPCDeploymentRun(nodePackage{Version: h.hubVersion(), path: bin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	deployDone := make(chan error, 1)
	go func() { deployDone <- m.waitDeploy(ctx, run) }()

	select {
	case <-commitEntered:
	case <-ctx.Done():
		t.Fatalf("commit did not enter switching: %v", ctx.Err())
	}

	// Fire both session.send and assistant.send requests while m is in switching and disconnected.
	type sendOutcome struct {
		label string
		err   error
	}
	requests := []struct{ method, sid, text string }{
		{"session.send", "s1", "hello-1"},
		{"session.send", "s2", "hello-2"},
		{"session.send", "s3", "hello-3"},
		{"assistant.send", "main", "hello-main"},
		{"assistant.send", "director", "hello-dir"},
	}
	sendCh := make(chan sendOutcome, len(requests))
	for _, msg := range requests {
		go func(method, sid, text string) {
			params, _ := json.Marshal(map[string]any{"session_id": sid, "text": text})
			_, callErr := h.Call(ctx, devicewire.NodeCall{
				MachineID: m.cfg.ID,
				Method:    method,
				Params:    params,
			})
			sendCh <- sendOutcome{label: method + ":" + sid + ":" + text, err: callErr}
		}(msg.method, msg.sid, msg.text)
	}

	// Wait until all 5 session.send / assistant.send requests are queued in the switching queue.
	eventually(t, 2*time.Second, "5 send waiters queued", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.switching.waiters) == len(requests)
	})
	select {
	case out := <-sendCh:
		t.Fatalf("send returned prematurely during switching: %+v", out)
	default:
	}

	// Stand up the replacement node peer with passing generation-2 handover evidence.
	toNode, nodeIn := io.Pipe()
	toHub, hubIn := io.Pipe()
	t.Cleanup(func() { _ = toNode.Close(); _ = toHub.Close() })
	newHubPeer := rpc.New("hub-new", nodeIn)
	newNodePeer := rpc.New("node-new", hubIn)
	newHubPeer.OnEvent = m.onEvent
	newNodePeer.OnRequest = func(rctx context.Context, method string, params json.RawMessage) (any, error) {
		if method == "session.send" || method == "assistant.send" {
			var p struct {
				SessionID string `json:"session_id"`
				Text      string `json:"text"`
			}
			_ = json.Unmarshal(params, &p)
			deliveredMu.Lock()
			delivered = append(delivered, method+":"+p.SessionID+":"+p.Text)
			deliveredMu.Unlock()
			return map[string]any{"ok": true}, nil
		}
		return n.handle(rctx, method, params)
	}
	go newHubPeer.Serve(ctx, toHub)
	go newNodePeer.Serve(ctx, toNode)

	d2 := sampleHandoverDigest(2, "s1", "s2", "s3")
	m.mu.Lock()
	m.peer = newHubPeer
	m.online = true
	m.info.Version = h.hubVersion()
	m.info.Instance = &proto.NodeInstance{ID: "inst-new", PID: 101, StartedAt: time.Now().UTC()}
	m.info.Handover = &sessionhost.Report{
		Update:       "update-one",
		Generation:   2,
		Before:       3,
		Reattached:   3,
		Finished:     0,
		DigestBefore: d2,
		DigestAfter:  d2,
		Outcome:      sessionhost.OutcomeCommitted,
	}
	m.mu.Unlock()

	if err := <-deployDone; err != nil {
		t.Fatalf("session_host_v1 deploy failed: %v", err)
	}
	for range len(requests) {
		select {
		case out := <-sendCh:
			if out.err != nil {
				t.Fatalf("queued %s failed after handover: %v", out.label, out.err)
			}
		case <-ctx.Done():
			t.Fatalf("queued send did not resume: %v", ctx.Err())
		}
	}
	if oldPeerSends.Load() != 0 {
		t.Fatalf("old peer received %d sends during switching", oldPeerSends.Load())
	}
	deliveredMu.Lock()
	slices.Sort(delivered)
	got := slices.Clone(delivered)
	deliveredMu.Unlock()
	want := []string{
		"assistant.send:director:hello-dir",
		"assistant.send:main:hello-main",
		"session.send:s1:hello-1",
		"session.send:s2:hello-2",
		"session.send:s3:hello-3",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("delivered = %v, want %v", got, want)
	}
}

func TestSessionSendSwitchingQueueBoundsWaitAndCapacity(t *testing.T) {
	for _, method := range []string{"session.send", "assistant.send"} {
		t.Run(method, func(t *testing.T) {
			t.Run("bounded_wait_timeout", func(t *testing.T) {
				withSwitchingQueueBounds(t, 60*time.Millisecond, 8)
				h, m, _, _ := linkedDeployFixture(t, kindLink)
				m.enterSwitching()
				defer m.exitSwitching()

				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				_, rawErr := h.callNode(ctx, devicewire.NodeCall{
					MachineID: m.cfg.ID,
					Method:    method,
					Params:    json.RawMessage(`{"session_id":"s1","text":"hi"}`),
				})
				if !errors.Is(rawErr, rpc.ErrNotSent) || !errors.Is(rawErr, apierr.ErrReconnecting) || !errors.Is(rawErr, context.DeadlineExceeded) {
					t.Fatalf("rawErr = %v, want reconnectingNotSent(DeadlineExceeded)", rawErr)
				}
				var wired *rpc.Error
				if !errors.As(wireError(rawErr), &wired) || wired.Code != devicewire.CodeNodeReconnecting {
					t.Fatalf("wireError = %v, want %s", wireError(rawErr), devicewire.CodeNodeReconnecting)
				}
			})

			t.Run("bounded_queue_capacity", func(t *testing.T) {
				withSwitchingQueueBounds(t, 5*time.Second, 2)
				h, m, n, _ := linkedDeployFixture(t, kindLink)
				var sent atomic.Int32
				orig := n.peer.OnRequest
				n.peer.OnRequest = func(ctx context.Context, reqMethod string, params json.RawMessage) (any, error) {
					if reqMethod == method {
						sent.Add(1)
						return map[string]any{"ok": true}, nil
					}
					return orig(ctx, reqMethod, params)
				}
				m.enterSwitching()

				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				queuedErrs := make(chan error, 2)
				for _, sid := range []string{"s1", "s2"} {
					go func(id string) {
						_, err := h.callNode(ctx, devicewire.NodeCall{
							MachineID: m.cfg.ID,
							Method:    method,
							Params:    json.RawMessage(`{"session_id":"` + id + `","text":"queued"}`),
						})
						queuedErrs <- err
					}(sid)
				}
				eventually(t, 2*time.Second, "switching queue full", func() bool {
					m.mu.Lock()
					defer m.mu.Unlock()
					return len(m.switching.waiters) == 2
				})

				// Third request exceeds switchingSendQueueMax=2 and fails fast without blocking.
				_, overflowErr := h.callNode(ctx, devicewire.NodeCall{
					MachineID: m.cfg.ID,
					Method:    method,
					Params:    json.RawMessage(`{"session_id":"s3","text":"overflow"}`),
				})
				if !errors.Is(overflowErr, rpc.ErrNotSent) || !errors.Is(overflowErr, apierr.ErrReconnecting) || !errors.Is(overflowErr, errSwitchingQueueFull) {
					t.Fatalf("overflowErr = %v, want reconnectingNotSent(errSwitchingQueueFull)", overflowErr)
				}

				// Releasing switching lets the 2 queued sends complete cleanly.
				m.exitSwitching()
				for range 2 {
					if err := <-queuedErrs; err != nil {
						t.Fatalf("queued send failed after exitSwitching: %v", err)
					}
				}
				if sent.Load() != 2 {
					t.Fatalf("sent = %d, want 2", sent.Load())
				}
			})

			t.Run("caller_cancel_removes_waiter", func(t *testing.T) {
				withSwitchingQueueBounds(t, 5*time.Second, 8)
				h, m, _, _ := linkedDeployFixture(t, kindLink)
				m.enterSwitching()
				defer m.exitSwitching()

				reqCtx, reqCancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() {
					_, err := h.callNode(reqCtx, devicewire.NodeCall{
						MachineID: m.cfg.ID,
						Method:    method,
						Params:    json.RawMessage(`{"session_id":"s1","text":"cancel-me"}`),
					})
					done <- err
				}()
				eventually(t, 2*time.Second, "waiter enqueued", func() bool {
					m.mu.Lock()
					defer m.mu.Unlock()
					return len(m.switching.waiters) == 1
				})
				reqCancel()
				err := <-done
				if !errors.Is(err, rpc.ErrNotSent) || !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled err = %v, want NotSent(Canceled)", err)
				}
				m.mu.Lock()
				remaining := len(m.switching.waiters)
				m.mu.Unlock()
				if remaining != 0 {
					t.Fatalf("canceled waiter leaked in switching queue: %d", remaining)
				}
			})

			t.Run("ambiguous_drop_never_replayed_during_switching", func(t *testing.T) {
				withSwitchingQueueBounds(t, 2*time.Second, 8)
				d := newTestDevices(t)
				m := newMachine(d, MachineConfig{ID: "example-node", Name: "Example node", Kind: kindLink})
				var attempts atomic.Int32
				a, b := net.Pipe()
				t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
				hubPeer := rpc.New("hub", a)
				nodePeer := rpc.New("node", b)
				nodePeer.OnRequest = func(_ context.Context, reqMethod string, _ json.RawMessage) (any, error) {
					if reqMethod == method {
						attempts.Add(1)
						// Transition to switching and drop the connection mid-flight: ambiguous delivery must not replay.
						m.enterSwitching()
						_ = b.Close()
						return nil, rpc.ErrClosed
					}
					return map[string]any{"ok": true}, nil
				}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				go hubPeer.Serve(ctx, a)
				go nodePeer.Serve(ctx, b)
				m.mu.Lock()
				m.peer = hubPeer
				m.online = true
				m.info = proto.NodeInfo{Version: "v1"}
				m.mu.Unlock()
				d.addEntry(m)
				defer m.exitSwitching()

				_, err := d.Call(ctx, devicewire.NodeCall{
					MachineID: m.cfg.ID,
					Method:    method,
					Params:    json.RawMessage(`{"session_id":"s1","text":"once"}`),
				})
				var wired *rpc.Error
				if !errors.As(err, &wired) || wired.Code != devicewire.CodeNodeClosed || attempts.Load() != 1 {
					t.Fatalf("ambiguous drop err=%v attempts=%d, want %s and 1 attempt", err, attempts.Load(), devicewire.CodeNodeClosed)
				}
			})
		})
	}
}
