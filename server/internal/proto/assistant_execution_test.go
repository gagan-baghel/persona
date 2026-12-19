package proto

import "testing"

func TestExecutionStateForSessionStatus(t *testing.T) {
	cases := []struct {
		name     string
		status   string
		starting bool
		want     string
	}{
		{name: "working", status: StatusWorking, want: ExecutionRunning},
		{name: "blocked", status: StatusBlocked, want: ExecutionRunning},
		{name: "idle", status: StatusIdle, want: ExecutionStopped},
		{name: "done", status: StatusDone, want: ExecutionStopped},
		{name: "interrupted", status: StatusInterrupted, want: ExecutionStopped},
		{name: "offline", status: StatusOffline, want: ExecutionOffline},
		{name: "unknown", status: StatusUnknown, want: ExecutionUnknown},
		{name: "empty", status: "", want: ExecutionUnknown},
		// The Starting flag is applied by the caller on top of this mapping.
		{name: "starting is not mapped here", status: StatusIdle, starting: true, want: ExecutionStopped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExecutionStateForSessionStatus(tc.status); got != tc.want {
				t.Fatalf("status=%q -> %q, want %q", tc.status, got, tc.want)
			}
		})
	}
}
