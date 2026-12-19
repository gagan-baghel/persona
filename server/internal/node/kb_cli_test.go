package node

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/rpc"
)

// kbCLIHub is the fake manager side of the node link for `personad kb put-doc` tests: it records the forwarded
// method and DocWrite and answers with a scripted result or rpc error.
type kbCLIHub struct {
	method string
	params json.RawMessage
	result any
	rpcErr error
	calls  int
}

func (h *kbCLIHub) onRequest(_ context.Context, method string, params json.RawMessage) (any, error) {
	h.calls++
	h.method = method
	h.params = append(json.RawMessage(nil), params...)
	if h.rpcErr != nil {
		return nil, h.rpcErr
	}
	return h.result, nil
}

// newKBCLINode wires a Node whose peer talks to h over in-memory pipes, like newScriptHub does.
func newKBCLINode(t *testing.T, h *kbCLIHub) *Node {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	n, _ := testNode(t)
	n.logger = log.New(io.Discard, "", 0)
	n2hR, n2hW := io.Pipe()
	h2nR, h2nW := io.Pipe()
	n.peer = rpc.New("n", n2hW)
	hub := rpc.New("h", h2nW)
	hub.OnRequest = h.onRequest
	go func() { _ = hub.Serve(ctx, n2hR) }()
	go func() { _ = n.peer.Serve(ctx, h2nR) }()
	t.Cleanup(func() { _ = n2hW.Close(); _ = h2nW.Close() })
	return n
}

func TestHandleKBPutDocCLIForwardsOwnerWrite(t *testing.T) {
	doc := kbwire.DocWrite{
		ID:       "finance-monthly-2026-11",
		Title:    "Finance Monthly 2026-11",
		Body:     "Synthetic aggregated summary, no private records.",
		Category: "finance",
		Tags:     []string{"finance", "monthly"},
		Projects: []string{"bills"},
	}
	input, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	wantResult := kbwire.DocWriteResult{ID: doc.ID, Revision: 1, Created: true, Sensitive: true, Category: "finance"}
	h := &kbCLIHub{result: wantResult}
	n := newKBCLINode(t, h)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	rep := n.handleKBPutDocCLI(ctx, sockRequest{Kind: nodeclient.KBPutDocKind, Input: input})
	if !rep.OK {
		t.Fatalf("reply not ok: %+v", rep)
	}
	if h.calls != 1 || h.method != assistantwire.MethodKBCLIPutDoc {
		t.Fatalf("hub calls=%d method=%q, want one %s", h.calls, h.method, assistantwire.MethodKBCLIPutDoc)
	}
	var forwarded kbwire.DocWrite
	if err := json.Unmarshal(h.params, &forwarded); err != nil {
		t.Fatal(err)
	}
	if forwarded.ID != doc.ID || forwarded.Category != "finance" || len(forwarded.Projects) != 1 {
		t.Fatalf("forwarded params = %+v", forwarded)
	}
	var got kbwire.DocWriteResult
	if err := json.Unmarshal(rep.Result, &got); err != nil {
		t.Fatal(err)
	}
	if got != wantResult {
		t.Fatalf("result = %+v want %+v", got, wantResult)
	}
}

func TestHandleKBPutDocCLIMapsManagerError(t *testing.T) {
	h := &kbCLIHub{rpcErr: &rpc.Error{Code: assistantwire.CodeKBNotWriter, Message: "kb.cli_put_doc: this document is not the caller's own"}}
	n := newKBCLINode(t, h)
	rep := n.handleKBPutDocCLI(t.Context(), sockRequest{
		Kind:  nodeclient.KBPutDocKind,
		Input: json.RawMessage(`{"id":"owned-by-extension","title":"T","body":"B"}`),
	})
	if rep.OK {
		t.Fatalf("expected failure envelope, got %+v", rep)
	}
	if rep.Code != assistantwire.CodeKBNotWriter || !strings.Contains(rep.Error, "not the caller's own") {
		t.Fatalf("envelope = %+v", rep)
	}
}

func TestHandleKBPutDocCLIWithoutHub(t *testing.T) {
	n := &Node{} // no peer: the resident node is not connected to a hub
	rep := n.handleKBPutDocCLI(t.Context(), sockRequest{
		Kind:  nodeclient.KBPutDocKind,
		Input: json.RawMessage(`{"id":"d1","title":"T","body":"B"}`),
	})
	if rep.OK || rep.Code != "unavailable" || !strings.Contains(rep.Error, "not connected to a hub") {
		t.Fatalf("envelope = %+v", rep)
	}
}

// TestKBPutDocSocketKindRoundTrip drives the real node.sock dispatch (hooks.go case) from a nodeclient dialer,
// proving the CLI's request kind reaches handleKBPutDocCLI and the envelope comes back as one JSON line.
func TestKBPutDocSocketKindRoundTrip(t *testing.T) {
	h := &kbCLIHub{result: kbwire.DocWriteResult{ID: "health-weekly-w49", Revision: 1, Created: true, Sensitive: true, Category: "health"}}
	n := newKBCLINode(t, h)

	// A short socket path keeps within macOS sun_path limits (as scriptcli_test does).
	dir, err := os.MkdirTemp("/tmp", "kbcli-sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "node.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go n.serveSock(context.Background(), c)
		}
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	doc := json.RawMessage(`{"id":"health-weekly-w49","title":"Health Weekly W49","body":"synthetic","category":"health"}`)
	line, err := nodeclient.DialAt(ctx, sockPath, nodeclient.Request{Kind: nodeclient.KBPutDocKind, Input: doc})
	if err != nil {
		t.Fatal(err)
	}
	var rep kbPutDocSockReply
	if err := json.Unmarshal(line, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.OK {
		t.Fatalf("socket reply not ok: %+v", rep)
	}
	var res kbwire.DocWriteResult
	if err := json.Unmarshal(rep.Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.ID != "health-weekly-w49" || !res.Sensitive || res.Category != "health" {
		t.Fatalf("socket result = %+v", res)
	}
	if h.method != assistantwire.MethodKBCLIPutDoc {
		t.Fatalf("hub method = %q", h.method)
	}
}
