package cardpolicy

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCodexDispatchAncestor(t *testing.T) {
	child := func(id, parent string) proto.Session {
		return proto.Session{SessionID: id, Agent: "codex", SourceKind: "codex_app_server",
			IsSubagent: true, ParentThreadID: "raw-thread", ParentSessionID: parent}
	}
	crossMachine := child("child", "worker")
	crossMachine.SetParentMachineID("another-node")
	runtime := child("child", "worker")
	runtime.SourceKind = proto.SourceRuntime
	for _, tc := range []struct {
		name, hint, want string
		rows             []proto.Session
	}{
		{name: "nested, nearest worker", rows: []proto.Session{child("child", "helper"), child("helper", "worker")}, want: "worker"},
		{name: "request before inventory", hint: "worker", want: "worker"},
		{name: "inventory maps parent to wrapper", rows: []proto.Session{child("child", "worker")}, hint: "raw-thread", want: "worker"},
		{name: "cross machine", rows: []proto.Session{crossMachine}},
		{name: "runtime supplied ancestry", rows: []proto.Session{runtime}},
		{name: "cycle", rows: []proto.Session{child("child", "helper"), child("helper", "child")}},
		{name: "no dispatch", rows: []proto.Session{child("child", "manual-agent")}},
		{name: "workspace alone", rows: []proto.Session{{SessionID: "child", Cwd: "/example/work"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := make(map[string]proto.Session)
			for _, row := range tc.rows {
				rows[row.SessionID] = row
			}
			got := CodexDispatchAncestor("child", tc.hint, 8, func(id string) (proto.Session, bool) {
				row, ok := rows[id]
				return row, ok
			}, func(id string) bool { return id == "worker" })
			if got != tc.want {
				t.Fatalf("dispatch ancestor = %q, want %q", got, tc.want)
			}
		})
	}
}
