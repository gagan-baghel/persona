package fleetinventory_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/fleetinventory"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
)

func TestFoldMachinePresence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rows     []db.LogicalConversation
		err      error
		keepRoot bool
		keepGone bool
	}{
		{name: "known", rows: []db.LogicalConversation{{MachineID: "root"}}, keepRoot: true},
		{name: "empty"},
		{name: "unknown", err: errors.New("index unavailable"), keepRoot: true, keepGone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			keep := fleetinventory.FoldMachinePresence(func(id string) bool { return id == "mac" }, func() ([]db.LogicalConversation, error) {
				reads++
				return tc.rows, tc.err
			})
			if !keep("mac") || reads != 0 {
				t.Fatalf("physical machine did not bypass the logical read, reads = %d", reads)
			}
			if keep("root") != tc.keepRoot || keep("gone") != tc.keepGone || reads != 1 {
				t.Fatalf("want keep root = %t, gone = %t after one read, got root = %t, gone = %t, %d reads",
					tc.keepRoot, tc.keepGone, keep("root"), keep("gone"), reads)
			}
		})
	}
}

func TestProjectMachines(t *testing.T) {
	offline := devices.Summary{ID: "laptop", Name: "Laptop"}
	online := devices.Summary{ID: "mac", Name: "Mac", Online: true}
	physical := map[string]devices.Summary{offline.ID: offline, online.ID: online}
	summary := func(id string) (devices.Summary, bool) { m, ok := physical[id]; return m, ok }
	conversation := func(root, host, state string) db.LogicalConversation {
		var segment logwire.Segment
		segment.MachineID, segment.State = host, state
		return db.LogicalConversation{MachineID: root, Segments: []logwire.Segment{segment}}
	}
	rows := []db.LogicalConversation{
		conversation("laptop", "mac", "active"),
		conversation("root", "missing", "active"),
		conversation("root", "mac", "active"),
		conversation("root", "mac", "active"),
		conversation("retired", "mac", "retired"),
	}
	list := fleetinventory.ProjectMachines([]devices.Summary{offline, online}, rows, summary)
	offline.Online = true
	projected := online
	projected.ID = "root"
	if want := []devices.Summary{offline, online, projected}; !reflect.DeepEqual(list, want) {
		t.Fatalf("projected machines = %+v, want %+v", list, want)
	}
	if got, ok := fleetinventory.ProjectedSummary(rows, "root", summary); ok || got.ID != "root" {
		t.Fatalf("single-root summary must use the first active segment, got %+v, %t", got, ok)
	}
	if active, ok := fleetinventory.ActiveMachine(rows, "laptop"); !ok || active != "mac" {
		t.Fatalf("ActiveMachine(laptop) = (%q, %t), want (mac, true)", active, ok)
	}
	if active, ok := fleetinventory.ActiveMachine(rows, "retired"); ok || active != "" {
		t.Fatalf("ActiveMachine(retired) = (%q, %t), want (\"\", false)", active, ok)
	}
	got, ok := fleetinventory.ResolvePhysicalSummary("laptop", func(id string) string { return id }, summary, func(string) (string, bool) { return "mac", true })
	if !ok || !got.Online || got.ID != "laptop" {
		t.Fatalf("ResolvePhysicalSummary(laptop) = (%+v, %t), want online laptop", got, ok)
	}
}
