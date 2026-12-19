package devices

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A build that succeeded on a machine is sent once more when the machine answers on another build later (#24544):
// on a Mac the hub-started personad served the connection while the resident node was not running, so it was the
// program updated; the resident started afterwards on its old build and the ssh relay handed the connection to it.
// The record of the success kept every automatic update away until someone pressed Redeploy.

func seedDeployRecord(t *testing.T, d *Devices, m *Machine, record nodeDeployRecord) {
	t.Helper()
	if err := d.opts.Store.(*memStore).PutSetting(context.Background(), m.deployRecordKey(), record); err != nil {
		t.Fatal(err)
	}
}

func readDeployRecord(t *testing.T, d *Devices, m *Machine) (nodeDeployRecord, bool) {
	t.Helper()
	var record nodeDeployRecord
	found, err := d.opts.Store.(*memStore).Setting(context.Background(), m.deployRecordKey(), &record)
	if err != nil {
		t.Fatal(err)
	}
	return record, found
}

// requireNothingStarted runs updateOnConnect as a connection does and checks it started no deploy. The connection's
// own call decides on the same state: one that already went shows as deploying or in the ssh calls, and one still to
// come decides as this one did, so a "nothing sent" needs no wait.
func requireNothingStarted(t *testing.T, m *Machine) {
	t.Helper()
	m.updateOnConnect(context.Background())
	if s := m.snapshot(); s.Deploying {
		t.Fatalf("an automatic update started: %+v", s)
	}
}

// connectWithRecord connects a machine whose node.deploy record is already record, as after a hub restart.
func connectWithRecord(t *testing.T, d *Devices, cfg MachineConfig, n *buildNode, record nodeDeployRecord) *Machine {
	t.Helper()
	m := newMachine(d, cfg)
	seedDeployRecord(t, d, m, record)
	m.dialNode = n.dial
	d.addEntry(m)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, 5*time.Second, cfg.ID+" connected", func() bool { return m.reachable() && n.seen("sessions.list") > 0 })
	return m
}

// An ssh machine back on another build after the hub's had succeeded there is sent it once more. That attempt fails
// here (the machine cannot be reached over ssh): the card says why, the record keeps that it was the second attempt,
// and the next connection sends nothing.
func TestMachineBackOnAnotherBuildAfterASuccessGetsItOnceMore(t *testing.T) {
	hubNodeBinary(t, "linux", "amd64", "hub-build") // before fakeSSH: building it needs the go tool on PATH
	calls := fakeSSH(t)
	d := newTestDevices(t)
	d.cfg.HubVersion = "hub-build"
	d.cfg.AutoUpdateNodes = true
	n := &buildNode{info: proto.NodeInfo{Hostname: "laptop", OS: "linux", Arch: "amd64", Version: "old-build"}}
	m := connectWithRecord(t, d, MachineConfig{ID: "laptop", Name: "laptop", Kind: "ssh", SSHHost: "laptop.invalid"}, n,
		nodeDeployRecord{Target: "hub-build", State: "succeeded", At: time.Now().UTC()})
	eventually(t, 5*time.Second, "the hub's build sent again", func() bool { return len(sshCalls(t, calls)) > 0 })
	var record nodeDeployRecord
	eventually(t, 5*time.Second, "the second attempt kept", func() bool {
		var found bool
		record, found = readDeployRecord(t, d, m)
		return found && record.State != "succeeded"
	})
	if record.Target != "hub-build" || record.State != "failed" || !record.Resent {
		t.Fatalf("record after the second attempt: %+v", record)
	}
	if s := m.snapshot(); s.DeployError == "" || !s.NodeMismatch {
		t.Fatalf("a failed automatic update must show on the machine's card: %+v", s)
	}

	sent := len(sshCalls(t, calls))
	m.reconnect()
	eventually(t, 5*time.Second, "connected again", func() bool { return n.seen("sessions.list") > 1 })
	requireNothingStarted(t, m)
	if got := len(sshCalls(t, calls)); got != sent {
		t.Fatalf("a failed second attempt was sent again on the next connection: %d ssh calls, want %d", got, sent)
	}
}

// A machine that comes back on another build after the second attempt succeeded waits for Redeploy: no third one.
func TestMachineBackOnAnotherBuildAfterAResentSuccessWaitsForRedeploy(t *testing.T) {
	hubNodeBinary(t, "linux", "amd64", "hub-build") // before fakeSSH: building it needs the go tool on PATH
	calls := fakeSSH(t)
	d := newTestDevices(t)
	d.cfg.HubVersion = "hub-build"
	d.cfg.AutoUpdateNodes = true
	n := &buildNode{info: proto.NodeInfo{Hostname: "laptop", OS: "linux", Arch: "amd64", Version: "old-build"}}
	m := connectWithRecord(t, d, MachineConfig{ID: "laptop", Name: "laptop", Kind: "ssh", SSHHost: "laptop.invalid"}, n,
		nodeDeployRecord{Target: "hub-build", State: "succeeded", Resent: true, At: time.Now().UTC()})
	requireNothingStarted(t, m)
	if got := sshCalls(t, calls); len(got) != 0 {
		t.Fatalf("a third automatic attempt went out: %q", got)
	}
	if s := m.snapshot(); !s.NodeMismatch || s.Deploying {
		t.Fatalf("the machine must show the mismatch and wait for Redeploy: %+v", s)
	}
	if record, _ := readDeployRecord(t, d, m); record.State != "succeeded" || !record.Resent {
		t.Fatalf("the record changed without an attempt: %+v", record)
	}
}

// The resident node the relay hands the connection to is sent the build over the update protocol, and the queued
// record already says it is the second attempt (it survives a hub restart that way).
func TestResidentNodeBackOnAnotherBuildAfterASuccessGetsItOverTheUpdateProtocol(t *testing.T) {
	hubNodeBinary(t, "linux", "amd64", "hub-build") // before fakeSSH: building it needs the go tool on PATH
	fakeSSH(t)
	d := newTestDevices(t)
	d.cfg.HubVersion = "hub-build"
	d.cfg.AutoUpdateNodes = true
	n := &buildNode{info: proto.NodeInfo{Hostname: "mac", OS: "linux", Arch: "amd64", Version: "old-build", NodeUpdate: true}}
	m := connectWithRecord(t, d, MachineConfig{ID: "mac", Name: "mac", Kind: "ssh", SSHHost: "mac.invalid"}, n,
		nodeDeployRecord{Target: "hub-build", State: "succeeded", At: time.Now().UTC()})
	eventually(t, 5*time.Second, "the update sent over the update protocol", func() bool { return n.updateCalls() > 0 })
	record, _ := readDeployRecord(t, d, m)
	if record.Target != "hub-build" || !record.Resent {
		t.Fatalf("record of the second attempt: %+v", record)
	}
	if got := n.updateCalls(); got != 1 {
		t.Fatalf("one connection began %d updates, want 1", got)
	}
}

// Nothing changes for a machine back on another build after a failed attempt, or with automatic updates off.
func TestMachineBackOnAnotherBuildAfterAFailureOrWithUpdatesOffGetsNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		auto   bool
		record nodeDeployRecord
	}{
		{"failed before", true, nodeDeployRecord{Target: "hub-build", State: "failed", Error: "unreachable", At: time.Now().UTC()}},
		{"automatic updates off", false, nodeDeployRecord{Target: "hub-build", State: "succeeded", At: time.Now().UTC()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hubNodeBinary(t, "linux", "amd64", "hub-build")
			calls := fakeSSH(t)
			d := newTestDevices(t)
			d.cfg.HubVersion = "hub-build"
			d.cfg.AutoUpdateNodes = tc.auto
			n := &buildNode{info: proto.NodeInfo{Hostname: "laptop", OS: "linux", Arch: "amd64", Version: "old-build"}}
			m := connectWithRecord(t, d, MachineConfig{ID: "laptop", Name: "laptop", Kind: "ssh", SSHHost: "laptop.invalid"}, n, tc.record)
			requireNothingStarted(t, m)
			if got := sshCalls(t, calls); len(got) != 0 {
				t.Fatalf("sent: %q", got)
			}
			if record, _ := readDeployRecord(t, d, m); record.State != tc.record.State || record.Resent {
				t.Fatalf("record changed: %+v", record)
			}
		})
	}
}
