package apierr

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A start the node refused for a machine problem (#20496) is said in the request's language with the problem's
// numbers, its fields kept for clients; a stored receipt replays it in another language the same way. A kind this hub
// does not know keeps the node's words.
func TestMachineUnhealthySpeaksTheClientsLanguage(t *testing.T) {
	const words = "node's own words"
	for _, c := range []struct {
		p     proto.MachineProblem
		key   string
		names []string
	}{
		{proto.MachineProblem{Kind: proto.ProblemProcesses, Severity: proto.ProblemCritical, Used: 2666, Limit: 2666},
			"rpc-errors.machine_unhealthy_processes", []string{"2666"}},
		{proto.MachineProblem{Kind: proto.ProblemProcesses, Severity: proto.ProblemCritical, Used: 4915, Limit: 4915, Culprit: "Helper", CulpritCount: 900},
			"rpc-errors.machine_unhealthy_processes_culprit", []string{"4915", "Helper", "900"}},
		{proto.MachineProblem{Kind: proto.ProblemOpenFiles, Severity: proto.ProblemCritical, Used: 10100, Limit: 10240},
			"rpc-errors.machine_unhealthy_open_files", []string{"10100", "10240"}},
		{proto.MachineProblem{Kind: proto.ProblemDisk, Severity: proto.ProblemCritical, Used: 100<<30 - 300<<20, Limit: 100 << 30,
			Mount: "/data", Holds: []string{proto.DiskHoldsWorkspace}}, "rpc-errors.machine_unhealthy_disk", []string{"/data", "300.0 MiB"}},
	} {
		data := MachineProblemData(c.p)
		data["delivered"] = "none"
		raw, _ := json.Marshal(data)
		err := &rpc.Error{Code: proto.MachineUnhealthy, Message: words, Data: raw}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			rec := httptest.NewRecorder()
			body := call(t, langWriter{rec, lang}, rec, err)
			want := MachineProblemText(lang, c.p)
			if want == c.key || body["error"] != want || i18n.T(lang, c.key, MachineProblemArgs(c.p)) != want {
				t.Fatalf("%s %s: %v, want %q", c.key, lang, body["error"], want)
			}
			for _, name := range c.names {
				if !strings.Contains(want, name) {
					t.Fatalf("%s %s: %q does not name %q", c.key, lang, want, name)
				}
			}
			if body["code"] != proto.MachineUnhealthy || body["reason"] != string(c.p.Kind) || body["delivered"] != "none" || body["limit"] != float64(c.p.Limit) {
				t.Fatalf("%s %s: fields lost: %v", c.key, lang, body)
			}
			stored, _ := json.Marshal(body)
			var replayed map[string]any
			_ = json.Unmarshal(LocalizeErrorJSON(i18n.Ja, stored), &replayed)
			if replayed["error"] != MachineProblemText(i18n.Ja, c.p) {
				t.Fatalf("%s replayed in ja: %v", c.key, replayed["error"])
			}
		}
	}
	err := &rpc.Error{Code: proto.MachineUnhealthy, Message: words, Data: json.RawMessage(`{"delivered":"none","reason":"inodes","used":1,"limit":1}`)}
	rec := httptest.NewRecorder()
	if body := call(t, langWriter{rec, i18n.En}, rec, err); body["error"] != words {
		t.Fatalf("an unknown kind reworded: %v", body)
	}
}

func TestBinaryBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 300 << 20: "300.0 MiB", 3 << 30: "3.0 GiB", 5 << 40: "5.0 TiB"} {
		if got := binaryBytes(n); got != want {
			t.Errorf("binaryBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
