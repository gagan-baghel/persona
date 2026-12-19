//go:build unix

package hubedge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/nwverse/persona/server/internal/proto"
)

func slotScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	requireNoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700))
	return path
}

func TestRunKeepsFencedCandidateUntilExitOrShutdown(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		te, o := edgeFixture(t, "v1")
		o.Binary = slotScript(t, te.dir, "fenced", `
echo "$$" > "$0.pid"
printf '%s\n' '{"t":"hello","proto":1,"build":42}' '{"t":"failed","reason":"commit unresolved"}' >&4
exec 4>&-
if IFS= read -r frame <&3; then printf '%s\n' "$frame" > "$0.receipt"; fi
`)
		o.ReleaseWait = 100 * time.Millisecond
		o.AdmitStart = func(string) (bool, error) { return true, nil }
		claimed := make(chan struct{})
		fence := errors.New("rollback refused")
		o.ClaimActivationRollback = func(build int64, controlled bool) error {
			if build != 42 || !controlled {
				t.Errorf("unexpected rollback claim: %d, %t", build, controlled)
			}
			close(claimed)
			return fence
		}
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() { done <- Run(ctx, o) }()
		receiveWithin(t, claimed, 5*time.Second, "journal did not see the candidate")
		select {
		case err := <-done:
			t.Fatalf("Run stopped with the fenced process still waiting: %v", err)
		case <-time.After(2 * o.ReleaseWait):
		}
		if shutdown {
			cancel()
		} else {
			id, err := os.ReadFile(o.Binary + ".pid")
			requireNoError(t, err)
			pid, err := strconv.Atoi(strings.TrimSpace(string(id)))
			requireNoError(t, err)
			requireNoError(t, syscall.Kill(pid, syscall.SIGTERM))
		}
		err := receiveWithin(t, done, 5*time.Second, "Run did not finish candidate cleanup")
		receipt, readErr := os.ReadFile(o.Binary + ".receipt")
		if shutdown {
			var frame Msg
			requireNoError(t, readErr)
			requireNoError(t, json.Unmarshal(receipt, &frame))
			if frame.T != MsgRelease || !errors.Is(err, context.Canceled) {
				t.Fatalf("shutdown: receipt %+v, Run %v", frame, err)
			}
		} else if !errors.Is(readErr, os.ErrNotExist) || !errors.Is(err, fence) || !strings.Contains(err.Error(), "commit unresolved") {
			t.Fatalf("external exit: receipt %q (%v), Run %v", receipt, readErr, err)
		}
		cancel()
	}
}

func TestRunDrainsRestartEventAndClose(t *testing.T) {
	te := startEdge(t, "v1", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(te.url, "http")+"/restart-events", nil)
	requireNoError(t, err)
	defer c.CloseNow()
	te.cancel()
	var event proto.HubRestartingEvent
	if err := wsjson.Read(ctx, c, &event); err != nil || event != proto.NewHubRestartingEvent(3*time.Second) {
		t.Fatalf("restart event %+v, %v", event, err)
	}
	_, _, err = c.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("restart close: %v", err)
	}
	receiveWithin(t, te.done, 5*time.Second, "edge did not join drained relays")
	requireNoError(t, te.err)
}

func TestSwitchClosesOldSocketAndReapsSlotBeforeServing(t *testing.T) {
	edge := startEdge(t, "v1", nil)
	old, err := Status(edge.control)
	requireNoError(t, err)
	if old.PID <= 0 {
		t.Fatal("no running slot")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, edge.url+"/restart-events", nil)
	requireNoError(t, err)
	defer conn.CloseNow()
	result := make(chan error, 1)
	go func() {
		var event proto.HubRestartingEvent
		if err := wsjson.Read(ctx, conn, &event); err != nil {
			result <- err
			return
		}
		_, _, err := conn.Read(ctx)
		result <- err
	}()
	next, err := Switch(edge.control, edge.binary("v2"), edge.binary("v1"), 10*time.Second, nil)
	requireNoError(t, err)
	if next.Build != 2 || !errors.Is(syscall.Kill(old.PID, 0), syscall.ESRCH) {
		t.Fatal("new slot served before the old process exited")
	}
	if err := <-result; websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("old connection did not close on handover: %v", err)
	}
	edge.waitFor("v2")
}

func TestRunRestartsOnlySlotWithBrokenControl(t *testing.T) {
	for _, mode := range []string{"reply", "eof"} {
		t.Run(mode, func(t *testing.T) {
			te := startEdge(t, "v1", func(o *Options) {
				fault := `exec 4>&-
IFS= read -r frame <&3 && printf '%s\n' "$frame" > "$0.receipt"
exit 0`
				if mode == "reply" {
					fault = "exec 3<&-\nprintf '%s\\n' '{\"t\":\"switch\",\"binary\":\"relative\"}' >&4"
				}
				o.Binary = slotScript(t, filepath.Dir(o.Binary), "broken-control", `
if [ -e "$0.once" ]; then exec "${0%/*}/v1"; fi
: > "$0.once"
printf '%s\n' '{"t":"hello","proto":1}' '{"t":"ready"}' >&4
`+fault+"\nexec sleep 30\n")
				o.ReleaseWait = 250 * time.Millisecond
			})
			te.mu.Lock()
			logs := te.logs.String()
			te.mu.Unlock()
			if !strings.Contains(logs, "lost its control pipe") || mode == "reply" && !strings.Contains(logs, "reply to slot switch") {
				t.Fatalf("missing slot recovery diagnostic: %s", logs)
			}
			if mode == "eof" {
				receipt, err := os.ReadFile(filepath.Join(te.dir, "broken-control.receipt"))
				requireNoError(t, err)
				var frame Msg
				requireNoError(t, json.Unmarshal(receipt, &frame))
				if frame.T != MsgRelease {
					t.Fatalf("slot received %+v before restart", frame)
				}
			}
		})
	}
}

func TestColdRetryAndForcedStopDiagnostics(t *testing.T) {
	te, o := edgeFixture(t, "v1")
	o.ReleaseWait = 100 * time.Millisecond
	e := &edge{o: o, ctx: t.Context()}
	for n := 1; n <= maxFailedStarts; n++ {
		err := e.restart(filepath.Join(te.dir, "missing"))
		if n < maxFailedStarts {
			requireNoError(t, err)
		} else if err == nil || !strings.Contains(err.Error(), "the hub did not start 5 times in a row") {
			t.Fatal("lost consecutive start diagnostic", err)
		}
	}
	binary := slotScript(t, te.dir, "stuck", "printf '%s\\n' '{\"t\":\"ready\"}' >&4\nexec sleep 30\n")
	p, err := e.spawn(binary, false)
	requireNoError(t, err)
	t.Cleanup(func() { requireNoError(t, e.kill(p)) })
	requireNoError(t, e.await(p, MsgReady, time.Second))
	requireNoError(t, e.release(p))
	requireReaped(t, p)
	logs := te.logs.String()
	if strings.Count(logs, "hub edge: the hub did not start:") != maxFailedStarts || !strings.Contains(logs, "did not stop within 100ms: killed\n") {
		t.Fatal(logs)
	}
}

type acceptNotifyListener struct {
	net.Listener
	notify chan struct{}
}

func (l *acceptNotifyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		select {
		case l.notify <- struct{}{}:
		default:
		}
	}
	return c, err
}

func TestRunFatalExitCancelsInternalContextAndUnblocksWaiters(t *testing.T) {
	te, o := edgeFixture(t, "v1")
	control, v1Bin, badActBin := o.Control, o.Binary, te.binary("bad-activate")
	accepted := make(chan struct{}, 8)
	rawLn := o.Listeners[0]
	o.Listeners[0] = &acceptNotifyListener{Listener: rawLn, notify: accepted}
	inRestore, releaseRestore := make(chan struct{}), make(chan struct{})
	restoreErr := errors.New("fatal restoration error")
	o.HoldMax = 30 * time.Second
	o.RestoreUpdate = func(int64, error) (string, bool, error) {
		close(inRestore)
		<-releaseRestore
		return "", true, restoreErr
	}

	// Keep the caller's context live after Run returns a fatal error.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	runDone := make(chan error, 1)
	go func() { runDone <- Run(ctx, o) }()

	// Wait for the control socket to confirm v1 is serving.
	readyDeadline := time.NewTimer(15 * time.Second)
	defer readyDeadline.Stop()
	readyTick := time.NewTicker(25 * time.Millisecond)
	defer readyTick.Stop()
	for {
		if st, err := Status(control); err == nil && st.Build == 1 {
			break
		}
		select {
		case err := <-runDone:
			t.Fatalf("Run exited before v1 became ready: %v", err)
		case <-readyDeadline.C:
			t.Fatal("timed out waiting for v1 on control socket")
		case <-readyTick.C:
		}
	}

	// Trigger a KindUpdate switch to bad-activate that enters RestoreUpdate (with gate held and active nil).
	firstSwitchDone := make(chan struct{})
	go func() {
		defer close(firstSwitchDone)
		_, _ = call(control, Msg{T: MsgSwitch, Binary: badActBin, Kind: KindUpdate}, 15*time.Second, nil)
	}()

	select {
	case <-inRestore:
	case err := <-runDone:
		t.Fatalf("Run exited before RestoreUpdate: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for RestoreUpdate to be invoked")
	}

	// The earlier control requests never used the TCP listener. Discard unrelated accepts.
	for len(accepted) > 0 {
		<-accepted
	}
	clientConn, err := net.Dial("tcp", rawLn.Addr().String())
	if err != nil {
		t.Fatalf("dial held client: %v", err)
	}
	t.Cleanup(func() { _ = clientConn.Close() })
	receiveWithin(t, accepted, 5*time.Second, "listener did not accept held client connection")
	clientClosed := make(chan error, 1)
	go func() {
		var buf [1]byte
		_, rerr := clientConn.Read(buf[:])
		clientClosed <- rerr
	}()

	// 2) Open a second control connection sending MsgSwitch so serveControl parks on e.reqs <- r.
	ctlConn, err := net.DialTimeout("unix", control, 2*time.Second)
	if err != nil {
		t.Fatalf("dial control for blocked switch: %v", err)
	}
	t.Cleanup(func() { _ = ctlConn.Close() })
	reqLine, _ := json.Marshal(Msg{T: MsgSwitch, Binary: v1Bin, Kind: KindDeploy})
	if _, err := ctlConn.Write(append(reqLine, '\n')); err != nil {
		t.Fatalf("write control switch: %v", err)
	}
	ctlReply := make(chan Msg, 1)
	ctlErr := make(chan error, 1)
	go func() {
		var reply Msg
		if err := json.NewDecoder(ctlConn).Decode(&reply); err != nil {
			ctlErr <- err
			return
		}
		ctlReply <- reply
	}()

	// Allow both goroutines to enter their blocking selects (dialActive and serveControl).
	park := time.NewTimer(150 * time.Millisecond)
	<-park.C

	// Unblock RestoreUpdate so supervise() and Run() exit with restoreErr while ctx remains live.
	close(releaseRestore)

	if err := receiveWithin(t, runDone, 10*time.Second, "Run did not exit after fatal restoration failure"); !errors.Is(err, restoreErr) {
		t.Fatalf("Run() error = %v, want %v", err, restoreErr)
	}

	// Both waits must end before the caller cancels or the hold budget expires.
	select {
	case reply := <-ctlReply:
		if reply.T != MsgDone || reply.OK || !strings.Contains(reply.Reason, "stopping") {
			t.Fatalf("blocked control switch reply = %+v, want MsgDone with stopping reason", reply)
		}
	case err := <-ctlErr:
		t.Fatalf("blocked control switch closed with decode error %v instead of stopping reply", err)
	case <-time.After(2 * time.Second):
		t.Fatal("serveControl deadlocked after Run exited with fatal error while caller ctx remained live")
	}

	receiveWithin(t, clientClosed, 2*time.Second, "held client connection remained blocked in dialActive after Run exited with fatal error")

	receiveWithin(t, firstSwitchDone, 2*time.Second, "first switch caller did not finish")
}
