package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The accepted commit's answer signals the restart once the whole of it reached the transport, never when its write
// failed or fell short: a line on its own, or the last frame of a framed connection.
func TestUpdateRestartsOnlyAfterSuccessfulRPCResponseWrite(t *testing.T) {
	for _, framed := range []bool{false, true} {
		for _, tc := range []struct {
			name   string
			writer io.Writer
			want   int
		}{
			{"written", new(bytes.Buffer), 1},
			{"failed", updateFailWriter{}, 0},
			{"short", updateShortWriter{}, 0},
		} {
			if framed && tc.want == 0 {
				continue // a writer that fails cannot take the switch: framed, it is the line case again
			}
			t.Run(fmt.Sprintf("%s framed=%t", tc.name, framed), func(t *testing.T) {
				var calls atomic.Int32
				p := rpc.New("n", tc.writer)
				p.LineWritten = updateResponseWritten(func(id string) {
					calls.Add(1)
					if id != "upload-1" {
						t.Fatal("wrong transaction acknowledged")
					}
					if b, ok := tc.writer.(*bytes.Buffer); ok && !bytes.Contains(b.Bytes(), []byte(`"accepted":true,"id":"upload-1"`)) {
						t.Fatal("restart signaled before complete reply reached transport")
					}
				})
				p.TrackReplies = true
				replied := make(chan struct{})
				p.OnRequest = func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
					rpc.AfterReply(ctx, func() { close(replied) }) // once the answer's write returned, LineWritten told or not
					return proto.NodeUpdateCommitResult{Accepted: true, ID: "upload-1"}, nil
				}
				send, end := servePeer(t, p, framed)
				send(`{"id":"h1","method":"node.update.commit","params":{}}`)
				defer end()
				select {
				case <-replied:
				case <-time.After(5 * time.Second):
					t.Fatal("no answer")
				}
				if int(calls.Load()) != tc.want {
					t.Fatalf("restart calls=%d, want %d", calls.Load(), tc.want)
				}
			})
		}
	}
}
func TestUpdateResponseWrittenIgnoresEventsErrorsAndOrdinaryResults(t *testing.T) {
	for _, reply := range []string{
		`{"event":"event","params":{"accepted":true,"id":"upload-1"}}`,
		`{"id":"h1","error":{"message":"bad"},"result":{"accepted":true,"id":"upload-1"}}`,
		`{"id":"h1","result":{"accepted":false,"id":"upload-1"}}`,
		`{"id":"h1","result":{"ok":true}}`,
	} {
		updateResponseWritten(func(string) { t.Fatalf("nonacceptance signaled resident restart: %s", reply) })([]byte(reply + "\n"))
	}
}
func TestStdioNodeRefusesRemoteUpdateWithoutResidentManager(t *testing.T) {
	n := &Node{}
	for _, method := range []string{"node.update.begin", "node.update.chunk", "node.update.commit", "node.update.abort", "node.update.confirm"} {
		_, err := n.handle(context.Background(), method, json.RawMessage(`{}`))
		if err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Fatalf("%s: %v", method, err)
		}
	}
}

type updateFailWriter struct{}

func (updateFailWriter) Write([]byte) (int, error) { return 0, errors.New("disconnected") }

type updateShortWriter struct{}

func (updateShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

// sessions.list no longer carries the update_busy refusal signal — every session is hosted by a detached
// session host and handed over at the exit, so the node never reports that an update would cut busy work.
func TestSessionsListDoesNotReportUpdateBusy(t *testing.T) {
	n := assistantNode(t)
	p := &assistantProc{id: "chat", busy: true, exited: make(chan struct{})}
	liveAssistants.Store(p, struct{}{})
	defer liveAssistants.Delete(p)
	out, err := request(t, n, "sessions.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out["update_busy"]; ok {
		t.Fatalf("sessions.list still reports update_busy: %v", out["update_busy"])
	}
}

// servePeer serves p on a pipe the test feeds lines into (send); framed, it first asks p for lanes as a manager does
// (rpc.Peer.EnableLanes) and waits until p writes frames. end closes the input and waits for Serve.
func servePeer(t *testing.T, p *rpc.Peer, framed bool) (send func(line string), end func()) {
	t.Helper()
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() { _ = p.Serve(context.Background(), r); close(done) }()
	send = func(line string) {
		if _, err := w.Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	if framed {
		p.EnableLanes(nodeproto.ControlLane, nodeproto.BulkLane)
		send(`{"id":"h0","method":"rpc.lanes","params":{"versions":[1]}}`)
		waitFor(t, "the output framed", p.Framed)
	}
	return send, func() { w.Close(); <-done }
}
