package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type creationLogStore struct {
	*memStore
	err error
}

func (s creationLogStore) PutNodeSession(context.Context, string, string, db.NodeSession) error {
	return s.err
}
func (s creationLogStore) NodeSessions(context.Context, string) (map[string]db.NodeSession, error) {
	return nil, nil
}

func TestShareCreationLogManagerPersistence(t *testing.T) {
	for _, mode := range []string{"receipt", "partial_receipt", "no_receipt", "failed", "no_store", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			var logs []string
			d := New(Options{Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
			if mode != "no_store" {
				s := creationLogStore{memStore: newMemStore()}
				if mode == "failed" {
					s.err = errors.New("token=private-error-content")
				}
				d.opts.Store = s
			}
			p := map[string]any{"session_id": "synthetic-persistence", "state": map[string]any{"creation_id": "private-creation", "incarnation": "private-incarnation", "cwd": "/private/workspace"}}
			switch mode {
			case "no_receipt":
				p["state"] = map[string]any{"cwd": "/private/workspace"}
			case "partial_receipt":
				p["state"] = map[string]any{"creation_id": "private-creation", "cwd": "/private/workspace"}
			}
			raw, _ := json.Marshal(p)
			if mode == "invalid" {
				raw = json.RawMessage(`not-json-private-content`)
			}
			(&Machine{d: d, cfg: MachineConfig{ID: "private-machine"}}).onEvent("state.put", raw)
			joined := strings.Join(logs, "\n")
			if mode == "no_receipt" {
				if len(logs) != 0 {
					t.Fatalf("non-creation state.put emitted unexpected share_creation logs: %v", logs)
				}
				return
			}
			want := map[string]string{
				"receipt":         "committed_with_receipt",
				"partial_receipt": "committed_without_receipt",
				"failed":          "store_error",
				"no_store":        "store_unavailable",
				"invalid":         "invalid_state",
			}[mode]
			if !strings.Contains(joined, `"result":"`+want+`"`) {
				t.Fatalf("missing durable-write outcome %q in logs: %q", want, joined)
			}
			if mode == "partial_receipt" && !strings.Contains(joined, `"result":"received_without_receipt"`) {
				t.Fatalf("missing partial-receipt receive log: %q", joined)
			}
			if strings.Contains(joined, "private-") || strings.Contains(joined, "/private/") {
				t.Fatal("private diagnostic data")
			}
			if mode == "failed" && strings.Contains(joined, `"result":"committed_`) {
				t.Fatal("failed write claimed committed")
			}
		})
	}
}

func TestShareCreationLogAsyncStateWriterSuppressesNonCreationRefresh(t *testing.T) {
	var logs []string
	w, cancel := newTestWriter(t, func(context.Context, string, string, db.NodeSession) error { return nil })
	w.logf = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	go w.run()

	w.enqueue("synthetic-refresh", db.NodeSession{Cwd: "/workspace"})
	w.enqueue("synthetic-created", db.NodeSession{Cwd: "/workspace", CreationID: "c1", Incarnation: "i1"})
	w.enqueue("synthetic-partial", db.NodeSession{Cwd: "/workspace", CreationID: "c2"})
	if !w.flushed(t.Context()) {
		t.Fatal("writer did not flush")
	}
	cancel()
	if !w.waitDone(2 * time.Second) {
		t.Fatal("writer did not stop")
	}
	joined := strings.Join(logs, "\n")
	if strings.Contains(joined, "synthetic-refresh") {
		t.Fatalf("non-creation refresh emitted share_creation log: %q", joined)
	}
	if !strings.Contains(joined, `"session_id":"synthetic-created"`) || !strings.Contains(joined, `"result":"committed_with_receipt"`) {
		t.Fatalf("missing committed_with_receipt log: %q", joined)
	}
	if !strings.Contains(joined, `"session_id":"synthetic-partial"`) || !strings.Contains(joined, `"result":"committed_without_receipt"`) {
		t.Fatalf("missing committed_without_receipt log: %q", joined)
	}
}

func TestShareCreationLogSystemStartDoesNotExpectReceipt(t *testing.T) {
	var logs []string
	d := New(Options{Store: new(db.DB), Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
	p := devicewire.NodeCall{MachineID: "synthetic-machine", Method: "session.start", Caller: &devicewire.Caller{Kind: "system"}}
	params := json.RawMessage(`{"creation_id":"forged","incarnation":"forged"}`)
	prepared, receipt, result, err := d.prepareShareCall(t.Context(), p, params)
	if err != nil || string(prepared) != `{}` || receipt != "" {
		t.Fatalf("unexpected preparation: %s, receipt %q, error %v", prepared, receipt, err)
	}
	out := json.RawMessage(`{"session":{"session_id":"synthetic-start-result"}}`)
	d.observeCreationCall(p, prepared, out, result, nil)
	if len(logs) != 2 || !strings.Contains(logs[0], `"result":"caller_not_device"`) || !strings.Contains(logs[1], `"result":"receipt_not_requested"`) {
		t.Fatalf("system start logs = %v", logs)
	}
}

func TestShareCreationLogNodeReplyFailureReason(t *testing.T) {
	var logs []string
	d := New(Options{Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
	p := devicewire.NodeCall{MachineID: "synthetic-machine", Method: "session.start", Caller: &devicewire.Caller{Kind: "system"}}
	err := &rpc.Error{Code: proto.CodeAgyPoolFull, Message: "secret-token-must-not-leak"}
	d.observeCreationCall(p, json.RawMessage(`{}`), nil, "caller_not_device", err)
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, `"step":"node_reply"`) || !strings.Contains(joined, `"result":"start_failed"`) || !strings.Contains(joined, `"reason":"agy_pool_full"`) {
		t.Fatalf("logs = %q, want node_reply start_failed reason=agy_pool_full", joined)
	}
	if strings.Contains(joined, "secret-token-must-not-leak") {
		t.Fatalf("raw error text leaked into logs: %q", joined)
	}
}

func TestShareCreationLogPreparationAndReply(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	ctx := context.Background()
	store, err := db.Open(ctx, dsn, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, mode := range []string{"created", "no_store", "unbound", "no_authority", "stale", "resume", "no_capability", "prepare_error"} {
		t.Run(mode, func(t *testing.T) {
			var logs []string
			d := New(Options{Store: store, Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
			a := devicewire.ShareAuthority{Issuer: "synthetic-log-issuer", Machine: "synthetic-log-machine", Generation: "synthetic-log-generation"}
			c := devicewire.Caller{Kind: "device", Issuer: a.Issuer, OwnerSubject: "10000000-0000-4000-8000-000000000003"}
			d.cfg.ShareAuthorities = map[string]devicewire.ShareAuthority{a.Machine: a}
			m := newMachine(d, MachineConfig{ID: a.Machine})
			m.info.Capabilities = []string{devicewire.CreationCapability}
			d.byID[a.Machine] = m
			p := devicewire.NodeCall{MachineID: a.Machine, Method: "session.start", Caller: &c, Authority: &a}
			params := json.RawMessage(`{"creation_id":"forged-private-id","incarnation":"forged-private-incarnation","prompt":"private-content"}`)
			switch mode {
			case "no_store":
				d.opts.Store = nil
			case "unbound":
				c.OwnerSubject = ""
			case "no_authority":
				p.Authority = nil
			case "stale":
				delete(d.cfg.ShareAuthorities, a.Machine)
			case "resume":
				params = json.RawMessage(`{"resume_session_id":"private-resume"}`)
			case "no_capability":
				m.info.Capabilities = nil
			case "prepare_error":
				c.Issuer = "synthetic-wrong-issuer"
			}
			prepared, _, result, prepareErr := d.prepareShareCall(ctx, p, params)
			want := map[string]string{"created": "intent_created", "no_store": "store_unavailable", "unbound": "caller_unbound", "no_authority": "authority_missing", "stale": "authority_stale", "resume": "resume_skipped", "no_capability": "capability_missing", "prepare_error": "prepare_error"}[mode]
			if result != want || (prepareErr != nil) != (mode == "prepare_error") {
				t.Fatal("wrong preparation outcome")
			}
			var fields map[string]any
			_ = json.Unmarshal(prepared, &fields)
			if mode != "created" && (fields["creation_id"] != nil || fields["incarnation"] != nil) {
				t.Fatal("skip weakened provenance stripping")
			}
			out, _ := json.Marshal(map[string]any{"session": map[string]any{"session_id": "synthetic-start-result"}, "creation_id": fields["creation_id"], "incarnation": fields["incarnation"]})
			d.observeCreationCall(p, prepared, out, result, prepareErr)
			joined := strings.Join(logs, "\n")
			if !strings.Contains(joined, `"result":"`+want+`"`) || strings.Contains(joined, "private-") || strings.Contains(joined, "synthetic-log-issuer") {
				t.Fatal("missing or private preparation log")
			}
			if mode == "created" && !strings.Contains(joined, `"result":"receipt_match"`) {
				t.Fatal("prepared/returned identity equality not observed")
			}
		})
	}
}
