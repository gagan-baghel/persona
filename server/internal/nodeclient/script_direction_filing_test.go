package nodeclient

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The read of a session's filing (#33333) is its own kind, with no direction field, so an old node or manager can
// only refuse it; and its replies are checked as strictly as direction.file's.
func TestReadDirectionFilingNodeWireAndReplies(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  assistantwire.DirectionFilingRequest
		want string
	}{
		{"explicit machine", assistantwire.DirectionFilingRequest{MachineID: "machine-example", SessionID: "session-example"},
			`{"kind":"direction.filing","input":{"machine_id":"machine-example","session_id":"session-example"}}`},
		{"omitting machine", assistantwire.DirectionFilingRequest{SessionID: "session-example"},
			`{"kind":"direction.filing","input":{"session_id":"session-example"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			rep, err := ReadDirectionFilingNode(context.Background(), func(_ context.Context, value any) ([]byte, error) {
				calls++
				wire, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				if string(wire) != tc.want {
					t.Fatalf("wire %s, want exactly %s", wire, tc.want)
				}
				return []byte(`{"status":"ok","direction":"conv_lead_a","project":"release"}` + "\n"), nil
			}, tc.req)
			if err != nil || calls != 1 || rep.Status != assistantwire.DirectionFileOK || rep.Direction == nil ||
				*rep.Direction != "conv_lead_a" || rep.Project != "release" {
				t.Fatalf("reply %+v, error %v, calls %d", rep, err, calls)
			}
		})
	}

	for _, tc := range []struct {
		name       string
		reply      string
		wantStatus assistantwire.DirectionFileStatus
		wantDir    *string
		wantError  string
	}{
		{name: "not filed is null", reply: `{"status":"ok","direction":null}`, wantStatus: assistantwire.DirectionFileOK},
		{name: "on its own is empty", reply: `{"status":"ok","direction":""}`, wantStatus: assistantwire.DirectionFileOK, wantDir: new(string)},
		{name: "old node is unavailable", reply: `{"error":"unknown kind"}`, wantStatus: assistantwire.DirectionFileUnavailable, wantError: "unknown kind"},
		{name: "old manager is unavailable", reply: `{"status":"unavailable","error":"unknown kind"}`, wantStatus: assistantwire.DirectionFileUnavailable, wantError: "unknown kind"},
		{name: "invalid", reply: `{"status":"invalid","error":"a valid session_id is required"}`, wantStatus: assistantwire.DirectionFileInvalid, wantError: "a valid session_id is required"},
		{name: "ok missing direction", reply: `{"status":"ok"}`, wantError: "no direction field"},
		{name: "a write's reply is not a read's", reply: `{"status":"ok","previous":null,"changed":false}`, wantError: "no direction field"},
		{name: "malformed", reply: `not json`, wantError: "bad answer"},
		{name: "unknown status", reply: `{"status":"later"}`, wantError: `unknown status "later"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			rep, err := ReadDirectionFilingNode(context.Background(), func(context.Context, any) ([]byte, error) {
				calls++
				return []byte(tc.reply + "\n"), nil
			}, assistantwire.DirectionFilingRequest{SessionID: "s1"})
			if calls != 1 {
				t.Fatalf("calls %d, want one", calls)
			}
			if tc.wantStatus == "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("error %v, want it to contain %q", err, tc.wantError)
				}
				return
			}
			if err != nil || rep.Status != tc.wantStatus || (tc.wantError != "" && rep.Message != tc.wantError) {
				t.Fatalf("reply %+v, error %v; want status %q error %q", rep, err, tc.wantStatus, tc.wantError)
			}
			if (rep.Direction == nil) != (tc.wantDir == nil) || (rep.Direction != nil && *rep.Direction != *tc.wantDir) {
				t.Fatalf("direction %v, want %v", rep.Direction, tc.wantDir)
			}
		})
	}

	calls := 0
	_, err := ReadDirectionFilingNode(context.Background(), func(context.Context, any) ([]byte, error) {
		calls++
		return nil, errors.New("socket dropped")
	}, assistantwire.DirectionFilingRequest{SessionID: "s1"})
	if err == nil || err.Error() != "socket dropped" || calls != 1 {
		t.Fatalf("transport error %v, calls %d; want single shot", err, calls)
	}
}
