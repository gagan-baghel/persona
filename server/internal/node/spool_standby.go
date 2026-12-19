package node

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/hooks"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

// standbyAway is what standby says it cannot do.
const standbyAway = "the manager is not connected to this computer"

// standbyHold is how long after the manager went away hooks that wait on the phone are told to retry.
var standbyHold = 10 * time.Minute

// standby answers accepted node.sock requests while the manager is away.
type standby struct {
	sp     *hooks.Spool
	reload *ResidentReload
	logf   func(string, ...any)
	now    func() time.Time

	mu      sync.Mutex
	healthy time.Time // the manager was last there for a while (or the resident node started)
}

func newStandby(sp *hooks.Spool, logf func(string, ...any)) *standby {
	if sp != nil {
		sp.SetLogger(logf)
	}
	return &standby{sp: sp, logf: logf, now: time.Now, healthy: time.Now()}
}

// managerSeen: a manager connection was served for a while, until at; the hold counts from there.
func (s *standby) managerSeen(at time.Time) {
	s.mu.Lock()
	s.healthy = at
	s.mu.Unlock()
}

// A listener can accept connections into its backlog after it has stopped
// serving requests. A starting resident yields only to one answering the node ping.
func answersPing(c net.Conn) bool {
	_ = c.SetDeadline(time.Now().Add(time.Second))
	if _, err := c.Write([]byte(`{"kind":"ping"}` + "\n")); err != nil {
		return false
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	return err == nil && len(line) > 1
}

// holding: the manager was there less than standbyHold ago, so a hook that would wait on the phone is told to retry
// (each one for at most nodeclient.ResumeWait). A manager that only flaps (connections shorter than a minute) does not
// renew it.
func (s *standby) holding() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now().Sub(s.healthy) < standbyHold
}

func (s *standby) serve(ctx context.Context, c net.Conn) {
	defer c.Close()
	// A retained Windows socket can still admit a sandbox after its Node
	// disconnects. Standby has no Agent identity to authorize its requests.
	if restricted, err := readonlySocketRestricted(c); err != nil || restricted {
		return
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second)) // bound the drain of a caller that has yet to send its line
	r := bufio.NewReader(c)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	var req sockRequest
	if json.Unmarshal(line, &req) != nil {
		return
	}
	if strings.HasPrefix(req.Kind, "bundle_update.") {
		_ = c.SetDeadline(time.Time{})
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			_, _ = r.ReadByte()
			cancel()
		}()
		resp, postWrite, _ := handleBundleSockRequest(ctx, s.reload, req)
		b, _ := json.Marshal(resp)
		if written, err := c.Write(append(b, '\n')); err == nil && written == len(b)+1 && postWrite != nil {
			postWrite()
		}
		return
	}
	b, _ := json.Marshal(s.answer(req))
	_, _ = c.Write(append(b, '\n'))
}

// answer is standby's reply to req (one line on the socket, what a Node would answer when it could).
func (s *standby) answer(req sockRequest) any {
	if strings.HasPrefix(req.Kind, "net.") {
		return standbyNetAnswer(req.Kind)
	}
	switch req.Kind {
	case "hook":
		var in hookInput
		if json.Unmarshal(req.Input, &in) != nil {
			return map[string]any{"output": nil, "standby": true}
		}
		if hooks.Spooled(in, req) {
			s.keep("hook", req)
		}
		if hooks.HoldsForPhone(in, req) && s.holding() {
			return map[string]any{"retry": true} // the hook asks again; the manager is likely back soon
		}
		// The terminal decides, as with no manager at all. "standby" tells a client that enforces the main
		// conversation's write boundary that nothing checked the call, so it refuses a write as with no node.
		return map[string]any{"output": nil, "standby": true}
	case "hook.decided":
		return map[string]any{"ok": true, "standby": true}
	case "ping": // which program and build answer, as a Node's does: persona-link node switch waits for it
		return map[string]any{"ok": true, "standby": true, "program": residentProgram.Load(), "version": residentVersion.Load(), "pid": pidPayload()}
	case "ask":
		if req.Attempt != "" && s.holding() {
			return nodeclient.AskReply{Retry: true}
		}
		return nodeclient.AskReply{Status: nodeclient.AskUnavailable, Error: standbyAway}
	case "notify":
		var nr nodeclient.NotifyRequest
		if json.Unmarshal(req.Input, &nr) != nil {
			return nodeclient.NotifyReply{Error: "bad request"}
		}
		if strings.TrimSpace(nr.Title) == "" && strings.TrimSpace(nr.Body) == "" {
			return nodeclient.NotifyReply{Error: "the notification is empty"}
		}
		if err := s.keep("notify", req); err != nil {
			return nodeclient.NotifyReply{Error: "could not keep it for the manager: " + err.Error()}
		}
		return nodeclient.NotifyReply{Queued: true}
	case "mcp.tools": // an older `personad mcp` (no away_ok): what a node says when it cannot reach its manager
		if !req.AwayOK {
			return map[string]any{"tools": []proto.Tool{}, "error": standbyAway}
		}
	case "mcp.call":
		if !req.AwayOK {
			return proto.TextResult("Persona hub error: "+standbyAway+"; the call was not run", true)
		}
	}
	return map[string]any{"away": true} // the client takes it for no node (nodeclient.dial)
}

func (s *standby) keep(kind string, req sockRequest) error {
	dropped, err := s.sp.Add(hooks.NewEntry(newUUID(), s.now().UTC(), kind, req))
	if err != nil {
		s.logf("standby: keep %s: %v", kind, err)
	} else if dropped > 0 {
		s.logf("standby: spool full, dropped the %d oldest", dropped)
	}
	return err
}
