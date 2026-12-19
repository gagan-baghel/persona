package turnread

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestOwnerQueuedInput(t *testing.T) {
	for _, tc := range []struct {
		name    string
		queued  []string
		relayed uint16
		want    bool
	}{
		{name: "empty"},
		{name: "owner typed input", queued: []string{"owner"}, want: true},
		{name: "only relayed input", queued: []string{"relayed"}, relayed: 1},
		{name: "owner then relayed", queued: []string{"owner", "relayed"}, relayed: 1, want: true},
		{name: "inconsistent relayed count", queued: []string{"one", "two"}, relayed: 1, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := proto.Session{Queued: tc.queued, QueuedRelayed: tc.relayed}
			if got := OwnerQueuedInput(c); got != tc.want {
				t.Fatalf("OwnerQueuedInput(%+v) = %v, want %v", c, got, tc.want)
			}
		})
	}
}

func TestMechanicalWakeSurvivesIdle(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	for _, tc := range []struct {
		name           string
		on             string
		resetsAt       time.Time
		protectedQuota bool
		openTodo       bool
		want           bool
	}{
		{name: "open task transient retry", on: proto.WaitTransient, openTodo: true, want: true},
		{name: "ordinary transient retry", on: proto.WaitTransient},
		{name: "open task quota continuation", on: proto.WaitExternal, resetsAt: reset, openTodo: true, want: true},
		{name: "protected quota continuation", on: proto.WaitExternal, resetsAt: reset, protectedQuota: true, want: true},
		{name: "ordinary quota continuation", on: proto.WaitExternal, resetsAt: reset},
		{name: "open task external wake", on: proto.WaitExternal, openTodo: true},
		{name: "protected flag without a quota reset", on: proto.WaitExternal, protectedQuota: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := proto.WorkState{On: tc.on, ResetsAt: tc.resetsAt}
			if got := MechanicalWakeSurvivesIdle(w, tc.protectedQuota, tc.openTodo); got != tc.want {
				t.Fatalf("MechanicalWakeSurvivesIdle(%+v, %v, %v) = %v, want %v",
					w, tc.protectedQuota, tc.openTodo, got, tc.want)
			}
		})
	}
}
