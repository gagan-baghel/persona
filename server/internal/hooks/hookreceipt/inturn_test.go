package hookreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPostToolUseGatedDelivery(t *testing.T) {
	var q Queue
	calls, checks := 0, 0
	owns := func(id string) bool { checks++; return id == "chat" }
	post := func(id, tool string, out any, call callFunc) (any, func()) {
		t.Helper()
		return q.Attach(t.Context(), id, tool, out, owns, call)
	}
	signal := func() { q.Signal(assistantwire.EventInTurn, json.RawMessage(`{"session_id":"chat","pending":true}`)) }
	fail := func(ctx context.Context, method string, params, out any) error { calls++; return errors.New("offline") }
	for _, tool := range []string{"Bash", "Read", "Edit"} {
		post("chat", tool, nil, fail)
	}
	signal()
	post("other", "Read", nil, fail)
	post("chat", "mcp__persona__todo_list", nil, fail)
	if checks != 0 || calls != 0 {
		t.Fatal("clean hooks did work")
	}
	q.Save(proto.Interaction{SessionID: "chat", ID: "card", CanAttachReceipt: true}, proto.Resolution{AnsweredBy: proto.AnsweredByAssistant, AttachReceipt: true, ReceiptMessage: "allowed"}, "chat/Bash", "key")
	receipt := q.Result("PostToolUse", "chat/Bash", "", "key")
	if out, done := post("chat", "Bash", receipt, fail); !reflect.DeepEqual(out, receipt) || done != nil || calls != 1 {
		t.Fatalf("failure changed result: %v", out)
	}
	call := func(ctx context.Context, method string, params, out any) error {
		calls++
		req := params.(assistantwire.InTurnQuery)
		if method != assistantwire.NodeInTurn || req.SessionID != "chat" || req.Used != len("allowed\n\n") {
			t.Fatal(req)
		}
		if req.Receipt == "" {
			*out.(*assistantwire.InTurnReply) = assistantwire.InTurnReply{Block: "update", Receipt: "r"}
		} else if req.Receipt != "r" {
			t.Fatal(req)
		}
		return nil
	}
	out, done := post("chat", "Bash", receipt, call)
	if done == nil || calls != 2 {
		t.Fatal("missing pull or premature ack")
	}
	detail := out.(result).Output
	if detail.Event != "PostToolUse" || detail.Text != "allowed\n\nupdate" {
		t.Fatal(detail)
	}
	done()
	post("chat", "Edit", nil, fail)
	if calls != 3 {
		t.Fatal("drained hook pulled again")
	}
	signal()
	empty := func(ctx context.Context, method string, params, out any) error {
		calls++
		if calls == 4 {
			signal()
			post("chat", "Edit", nil, fail)
		}
		return nil
	}
	for range 3 {
		post("chat", "Read", nil, empty)
	}
	if calls != 5 {
		t.Fatalf("lost a concurrent signal or failed to clear empty pull: %d", calls)
	}
}

func TestPostToolUseTimeoutKeepsSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var q Queue
		q.mark("chat", true)
		start := time.Now()
		calls := 0
		call := func(ctx context.Context, method string, params, out any) error {
			calls++
			<-ctx.Done()
			return ctx.Err()
		}
		owns := func(string) bool { return false }
		q.Attach(t.Context(), "chat", "Read", nil, owns, call)
		if calls != 0 {
			t.Fatal("unverified hook claimed updates")
		}
		for range 2 {
			out, ack := q.Attach(t.Context(), "chat", "Read", nil, func(string) bool { return true }, call)
			if out != nil || ack != nil {
				t.Fatal("failed pull changed hook")
			}
		}
		if calls != 2 || time.Since(start) > time.Second {
			t.Fatal("unbounded hook or lost retry")
		}
	})
}
