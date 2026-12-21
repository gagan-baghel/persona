package scriptcli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeclient"
)

// `personad file-session --get` (#33333): one read request of its own kind, the read printed as one JSON line, and the
// same exit codes as a write's reply; combined with another mode it is a usage error that never dials.
func TestFileSessionGetReadsTheFiling(t *testing.T) {
	setScriptTerminal(t, "en")
	for _, tc := range []struct {
		name      string
		args      []string
		reply     string
		wantInput map[string]any
		wantOut   string
	}{
		{
			name:      "filed under a direction with a project",
			args:      []string{"--get", "--session", "session-example"},
			reply:     `{"status":"ok","direction":"conv_lead_a","project":"release"}`,
			wantInput: map[string]any{"session_id": "session-example"},
			wantOut:   "{\"status\":\"ok\",\"direction\":\"conv_lead_a\",\"project\":\"release\"}\n",
		},
		{
			name:      "explicit machine, on its own",
			args:      []string{"--machine", "machine-example", "--session", "session-example", "--get"},
			reply:     `{"status":"ok","direction":""}`,
			wantInput: map[string]any{"machine_id": "machine-example", "session_id": "session-example"},
			wantOut:   "{\"status\":\"ok\",\"direction\":\"\"}\n",
		},
		{
			name:      "not filed",
			args:      []string{"--session", "session-example", "--get"},
			reply:     `{"status":"ok","direction":null}`,
			wantInput: map[string]any{"session_id": "session-example"},
			wantOut:   "{\"status\":\"ok\",\"direction\":null}\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{reply: tc.reply}
			got := fileSessionForTest(f, tc.args...)
			wantReq := map[string]any{"kind": nodeclient.DirectionFilingKind, "input": tc.wantInput}
			if len(f.reqs) != 1 || !reflect.DeepEqual(f.reqs[0], wantReq) {
				t.Fatalf("requests %#v, want exactly %#v", f.reqs, wantReq)
			}
			if got != (result{code: ExitOK, out: tc.wantOut}) {
				t.Fatalf("result %+v, want exit 0 stdout %q", got, tc.wantOut)
			}
		})
	}

	for _, args := range [][]string{
		{"--session", "s1", "--get", "--remove"},
		{"--session", "s1", "--get", "--own"},
		{"--session", "s1", "--get", "--direction", "d1"},
		{"--get"},
	} {
		f := &fake{reply: `{"status":"ok","direction":null}`}
		got := fileSessionForTest(f, args...)
		if got.code != ExitUsage || got.out != "" || len(f.reqs) != 0 || !strings.HasPrefix(got.errOut, "personad file-session: ") {
			t.Fatalf("%v: result %+v, requests %d; want a usage error without dialing", args, got, len(f.reqs))
		}
	}

	for _, tc := range []struct {
		name, reply, errText string
		code                 int
	}{
		{"manager invalid", `{"status":"invalid","error":"a valid session_id is required"}`, "a valid session_id is required", ExitUsage},
		{"manager unavailable", `{"status":"unavailable","error":"direction sessions could not be read"}`, "could not be read", ExitUnreachable},
		{"old node", `{"error":"unknown kind"}`, "unknown kind", ExitUnreachable},
		{"ok without direction", `{"status":"ok"}`, "no direction field", ExitUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{reply: tc.reply}
			got := fileSessionForTest(f, "--session", "s1", "--get")
			if got.code != tc.code || got.out != "" || len(f.reqs) != 1 || !strings.Contains(got.errOut, tc.errText) {
				t.Fatalf("result %+v, requests %d; want exit %d containing %q after 1 call", got, len(f.reqs), tc.code, tc.errText)
			}
		})
	}
}
