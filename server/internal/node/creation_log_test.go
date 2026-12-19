package node

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type creationLogFailedWriter struct{}

func (creationLogFailedWriter) Write([]byte) (int, error) {
	return 0, errors.New("synthetic private content token=must-not-be-logged")
}

func TestShareCreationLogActualNotification(t *testing.T) {
	const id = "10000000-0000-4000-8000-000000000002"
	for _, mode := range []string{"sent", "failed", "no_peer", "no_callback"} {
		t.Run(mode, func(t *testing.T) {
			var logs, wire bytes.Buffer
			n := &Node{state: newState(), logger: log.New(&logs, "", 0)}
			if mode != "no_callback" {
				n.state.persist = n.persistState
			}
			if mode == "sent" {
				n.peer = rpc.New("synthetic", &wire)
			}
			if mode == "failed" {
				n.peer = rpc.New("synthetic", creationLogFailedWriter{})
			}
			out, err := n.creationResult(&proto.Session{SessionID: id}, nil, "", "private-creation-id", "private-incarnation")
			if err != nil || out.(map[string]any)["creation_id"] != "private-creation-id" {
				t.Fatal("diagnostics changed start behavior")
			}
			want := map[string]string{"sent": "sent_unacknowledged", "failed": "send_error", "no_peer": "peer_unavailable", "no_callback": "persist_unavailable"}[mode]
			if !strings.Contains(logs.String(), `"result":"`+want+`"`) {
				t.Fatal("missing outcome log")
			}
			for _, forbidden := range []string{"private-creation-id", "private-incarnation", "must-not-be-logged", "private content"} {
				if strings.Contains(logs.String(), forbidden) {
					t.Fatal("private value in logs")
				}
			}
			if mode == "sent" && !strings.Contains(wire.String(), `"event":"state.put"`) {
				t.Fatal("actual receipt notification missing")
			}
		})
	}
}

func TestShareCreationLogSkippedReceipt(t *testing.T) {
	for _, mode := range []string{"resume", "missing", "conflict", "failed"} {
		t.Run(mode, func(t *testing.T) {
			var logs bytes.Buffer
			n := &Node{state: newState(), logger: log.New(&logs, "", 0)}
			s := &proto.Session{SessionID: "synthetic-skipped"}
			creation, incarnation, resume := "private-creation", "private-incarnation", ""
			var startErr error
			switch mode {
			case "resume":
				resume = "private-resume"
			case "missing":
				creation = ""
			case "conflict":
				n.state.put(s.SessionID, sessionState{CreationID: "private-old", Incarnation: "private-old-incarnation"})
			case "failed":
				startErr = errors.New("token=must-not-be-logged")
			}
			out, err := n.creationResult(s, startErr, resume, creation, incarnation)
			if err != startErr || out.(map[string]any)["creation_id"] != nil {
				t.Fatal("skip behavior changed")
			}
			if !strings.Contains(logs.String(), `"step":"node_receipt"`) || strings.Contains(logs.String(), "private-") || strings.Contains(logs.String(), "must-not-be-logged") {
				t.Fatal("missing or unsafe skip log")
			}
		})
	}
}

func TestShareCreationLogStartFailureReasonsStayStaticAndSafe(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason string
	}{
		{"pool_full", &rpc.Error{Code: proto.CodeAgyPoolFull, Message: "token=secret pool full"}, "agy_pool_full"},
		{"upgrading", &rpc.Error{Code: proto.CodeAgyUpgrading, Message: "path=/secret/agy"}, "agy_upgrading"},
		{"cold_start_timeout", &rpc.Error{Code: proto.CodeAgyColdStartTimeout, Message: "cold start timed out"}, "agy_cold_start_timeout"},
		{"incompatible", &rpc.Error{Code: proto.CodeAgyIncompatible, Message: "bad version"}, "agy_incompatible"},
		{"rpc_timeout", context.DeadlineExceeded, "rpc_timeout"},
		{"rpc_cancelled", context.Canceled, "rpc_cancelled"},
		{"runtime_closed", rpc.ErrClosed, "runtime_away"},
		{"unlisted_code", &rpc.Error{Code: "custom_secret_code", Message: "token=secret"}, "runtime_error"},
		{"plain_error", errors.New("token=secret"), "start_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			n := &Node{state: newState(), logger: log.New(&logs, "", 0)}
			_, err := n.creationResult(nil, tc.err, "", "", "")
			if err != tc.err {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			out := logs.String()
			if !strings.Contains(out, `"result":"start_failed"`) || !strings.Contains(out, `"reason":"`+tc.reason+`"`) {
				t.Fatalf("logs = %q, want start_failed with reason %q", out, tc.reason)
			}
			for _, forbidden := range []string{"token=secret", "/secret/agy", "custom_secret_code"} {
				if strings.Contains(out, forbidden) {
					t.Fatalf("private error text leaked into logs: %q", out)
				}
			}
		})
	}
}
