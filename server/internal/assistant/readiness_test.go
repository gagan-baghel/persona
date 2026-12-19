//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/readiness"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func nextOf(r readiness.Readiness) string {
	if r.Next == nil {
		return ""
	}
	return *r.Next
}

// With no computer the first missing step is the computer, said in plain words with what to do; what comes after it
// cannot be told, and the suggestions are the local ones only (docs/assistant/onboarding.md 5.1).
func TestReadinessWithoutComputer(t *testing.T) {
	s := newStorelessService(t, newFakeHub())
	r := getReadiness(t, s, "", "")
	c := readinessStep(t, r, readiness.StepComputer)
	if r.Version != 1 || r.Mode != readiness.ReadinessSetup || r.Ready || nextOf(r) != readiness.StepComputer || r.Machine != nil || r.Launcher != "claude" ||
		c.State != readiness.StepTodo || c.Code != proto.CodeNoMachine || c.Action == nil || c.Action.ID != "add_computer" ||
		c.Title != "添加你的电脑" || c.Detail != "Persona 要在你的一台电脑上干活，现在还没接上电脑。" {
		t.Fatalf("readiness = %+v", r)
	}
	if len(r.Steps) != 4 || r.Steps[1].ID != readiness.StepClaude || r.Steps[2].ID != readiness.StepModel || r.Steps[3].ID != readiness.StepFirstMessage {
		t.Fatalf("steps = %+v", r.Steps)
	}
	for _, st := range r.Steps[1:] {
		if st.State != readiness.StepUnknown {
			t.Fatalf("after the computer: %+v", st)
		}
	}
	for _, sg := range r.Suggestions {
		if !sg.Local {
			t.Fatalf("setup suggests %+v", sg)
		}
	}
	if len(r.Suggestions) != 2 || r.Probe != nil || r.Dismissed || r.CheckedAt.IsZero() {
		t.Fatalf("readiness = %+v", r)
	}
	// In English when the request says so.
	if c := readinessStep(t, getReadiness(t, s, "", "en"), readiness.StepComputer); c.Title != "Add your computer" {
		t.Fatalf("en: %+v", c)
	}
	// warm carries the same.
	status, body := serveJSON(t, s, "POST", "/api/v1/assistant/warm", "", `{}`)
	rd, _ := body["readiness"].(map[string]any)
	if status != 200 || body["ok"] != true || rd == nil || rd["mode"] != readiness.ReadinessSetup || rd["next"] != readiness.StepComputer {
		t.Fatalf("warm: %d %v", status, body)
	}
}

// The node found Claude Code when it connected, and a later self-check finds none: Claude Code updating itself through
// npm removes and relinks its package, and a check caught then must not block the main conversation. A start refused
// because claude is missing still says so.
func TestReadinessClaudeMissingWhileUpdating(t *testing.T) {
	f, s, _ := readyMachine(t)
	f.devices = []Device{{ID: "server", Name: "server", Online: true, Reachable: true, ClaudeVersion: "2.1.308"}}
	f.doctor["server"] = "读不到 claude 的版本"
	r := getReadiness(t, s, "", "")
	if cl := readinessStep(t, r, readiness.StepClaude); cl.State != readiness.StepUnknown || cl.Code == proto.CodeClaudeMissing || r.Mode != readiness.ReadinessFull {
		t.Fatalf("claude = %+v (%s)", cl, r.Mode)
	}
	data, _ := json.Marshal(map[string]string{"delivered": "none", "launcher": "claude"})
	f.mu.Lock()
	f.failAssistant = &rpc.Error{Code: proto.CodeClaudeMissing, Message: "zsh:1: command not found: claude", Data: data}
	f.mu.Unlock()
	if status, _ := serveJSON(t, s, "POST", "/api/v1/assistant/conversations", "", `{"prompt":"你好","main":true}`); status != 409 {
		t.Fatalf("start: %d", status)
	}
	if cl := readinessStep(t, getReadiness(t, s, "", ""), readiness.StepClaude); cl.Code != proto.CodeClaudeMissing || cl.Action.ID != "install_claude" {
		t.Fatalf("after a refused start: %+v", cl)
	}
}

// A start refused because Claude Code is not there is the claude step's, until a start goes or a self-check made
// after it reads a version (installed since: in setup mode no start comes to clear it).
func TestReadinessStartRefusal(t *testing.T) {
	f, s, st := readyMachine(t)
	f.doctor["server"] = "读不到 claude 的版本"
	refuse := func() {
		t.Helper()
		data, _ := json.Marshal(map[string]string{"delivered": "none", "launcher": "claude"})
		f.mu.Lock()
		f.failAssistant = &rpc.Error{Code: proto.CodeClaudeMissing, Message: "zsh:1: command not found: claude", Data: data}
		f.mu.Unlock()
		if status, _ := serveJSON(t, s, "POST", "/api/v1/assistant/conversations", "", `{"prompt":"你好","main":true}`); status != 409 {
			t.Fatalf("start: %d", status)
		}
		f.mu.Lock()
		f.failAssistant = nil
		f.mu.Unlock()
	}
	refuse()
	if cl := readinessStep(t, getReadiness(t, s, "", ""), readiness.StepClaude); cl.Code != proto.CodeClaudeMissing || cl.Action.ID != "install_claude" {
		t.Fatalf("claude = %+v", cl)
	}
	// Claude Code installed: the next self-check reads a version and the refusal is forgotten.
	old := *readiness.ClaudeRetryWait()
	*readiness.ClaudeRetryWait() = 0
	t.Cleanup(func() { *readiness.ClaudeRetryWait() = old })
	f.mu.Lock()
	f.doctor["server"] = "2.1.308，支持 --plugin-dir"
	f.mu.Unlock()
	if cl := readinessStep(t, getReadiness(t, s, "", ""), readiness.StepClaude); cl.State != readiness.StepOK || cl.Version != "2.1.308" {
		t.Fatalf("after installing: %+v", cl)
	}
	var rec readiness.Record
	if _, err := st.Setting(context.Background(), readiness.RecordKey, &rec); err != nil || rec.Start != nil {
		t.Fatalf("record = %+v (%v)", rec, err)
	}
	// Refused again, and the self-check after it reads no version (the version read before does not count): the
	// refusal holds until a start goes.
	*readiness.ClaudeRetryWait() = time.Hour
	f.mu.Lock()
	f.doctor["server"] = "读不到 claude 的版本"
	f.mu.Unlock()
	refuse()
	if cl := readinessStep(t, getReadiness(t, s, "", ""), readiness.StepClaude); cl.Code != proto.CodeClaudeMissing {
		t.Fatalf("refused again: %+v", cl)
	}
	if status, body := serveJSON(t, s, "POST", "/api/v1/assistant/conversations", "", `{"prompt":"你好","main":true}`); status != 200 {
		t.Fatalf("start: %d %v", status, body)
	}
	if _, err := st.Setting(context.Background(), readiness.RecordKey, &rec); err != nil || rec.Start != nil {
		t.Fatalf("after a start: %+v (%v)", rec, err)
	}
}

// Once first_message is complete, a later key or model failure still needs a way to verify a repair in this chat.
func TestReadinessRetryAfterAnswered(t *testing.T) {
	for _, tc := range []struct {
		code, text, action string
	}{
		{proto.TurnErrorAuthFailed, "Invalid API key · Please run /login", "edit_provider"},
		{proto.TurnErrorModelRoute, "There's an issue with the selected model (example-model). It may not exist or you may not have access to it.", "connect_model"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			f, s, st := readyMachine(t, proto.Session{SessionID: "m1", State: proto.StateIdle, LastText: "Hello.", UpdatedAt: time.Now().Add(-time.Minute)})
			if r := getReadiness(t, s, "", "en"); !r.Ready || readinessStep(t, r, readiness.StepFirstMessage).State != readiness.StepOK {
				t.Fatalf("initial answer: %+v", r)
			}
			f.setSessions("server", proto.Session{SessionID: "m1", State: proto.StateIdle, LastText: tc.text, UpdatedAt: time.Now().Add(-time.Second)})
			// Reload the persisted first answer, as when the assistant restarts before the repair.
			s = newServiceOn(t, f, st)
			assertBlocked := func(r readiness.Readiness) {
				t.Helper()
				m, first := readinessStep(t, r, readiness.StepModel), readinessStep(t, r, readiness.StepFirstMessage)
				if r.Ready || r.Mode != readiness.ReadinessSetup || nextOf(r) != readiness.StepModel || m.State != readiness.StepProblem || m.Code != tc.code ||
					m.Action == nil || m.Action.ID != tc.action || len(m.AltActions) != 1 || m.AltActions[0].ID != "test_assistant" ||
					first.State != readiness.StepOK || first.Action != nil {
					t.Fatalf("model repair must remain testable after the first answer: %+v", r)
				}
			}
			assertBlocked(getReadiness(t, s, "", "en"))
			f.mu.Lock()
			if len(f.checked) != 0 {
				t.Error("readiness spent tokens without an explicit probe")
			}
			f.checks = map[string]proto.LauncherCheck{"server/claude": {Error: tc.text}}
			f.mu.Unlock()
			failed := getReadiness(t, s, "probe=1", "en")
			assertBlocked(failed)
			if failed.Probe == nil || failed.Probe.OK || failed.Probe.Error != tc.text {
				t.Fatalf("failed probe: %+v", failed.Probe)
			}
			// Let the previous probe expire without a wall-clock sleep.
			if err := s.readiness().Update(context.Background(), func(r *readiness.Record) { r.Probe.At = time.Now().Add(-time.Minute) }); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			f.checks = nil
			f.mu.Unlock()
			recovered := getReadiness(t, s, "probe=1", "en")
			if recovered.Probe == nil || !recovered.Probe.OK || !recovered.Ready || recovered.Mode != readiness.ReadinessFull || recovered.Next != nil ||
				readinessStep(t, recovered, readiness.StepModel).State != readiness.StepOK || readinessStep(t, recovered, readiness.StepFirstMessage).State != readiness.StepOK {
				t.Fatalf("successful retry: %+v", recovered)
			}
			if r := getReadiness(t, newServiceOn(t, f, st), "", "en"); !r.Ready || readinessStep(t, r, readiness.StepFirstMessage).State != readiness.StepOK {
				t.Fatalf("recovered record after restart: %+v", r)
			}
			if v := s.settings(context.Background()); v.Main != "m1" || len(v.Former) != 0 {
				t.Fatalf("retry replaced or archived the main conversation: %+v", v)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.checked) != 2 || f.checked[0] != "server/claude" || f.checked[1] != "server/claude" || f.made != 0 || len(f.sends) != 0 || len(f.retired) != 0 ||
				len(f.sessions["server"]) != 1 || f.sessions["server"][0].SessionID != "m1" || f.sessions["server"][0].LastText != tc.text {
				t.Fatalf("retry must only check the current launcher: checks=%v made=%d sends=%v retired=%v sessions=%+v", f.checked, f.made, f.sends, f.retired, f.sessions)
			}
		})
	}
}

// ?probe=1 runs the one-word check once; asked again within 30 seconds it answers the same result. A key that does
// not work is the model step's problem, with editing the provider to do.
func TestReadinessProbe(t *testing.T) {
	f, s, _ := readyMachine(t)
	f.checks = map[string]proto.LauncherCheck{"server/claude": {Error: "Invalid API key · Please run /login", Millis: 900}}
	r := getReadiness(t, s, "probe=1", "")
	m := readinessStep(t, r, readiness.StepModel)
	if r.Probe == nil || r.Probe.OK || r.Probe.Error == "" || m.Code != proto.TurnErrorAuthFailed || m.Action.ID != "edit_provider" ||
		r.Mode != readiness.ReadinessSetup {
		t.Fatalf("readiness = %+v probe %+v", r, r.Probe)
	}
	if r2 := getReadiness(t, s, "probe=1", ""); r2.Probe == nil || r2.Probe.Millis != 900 || len(f.checked) != 1 {
		t.Fatalf("again: %+v, checked %v", r2.Probe, f.checked)
	}
	if r3 := getReadiness(t, s, "", ""); r3.Probe != nil || readinessStep(t, r3, readiness.StepModel).Code != proto.TurnErrorAuthFailed {
		t.Fatalf("without probe: %+v", r3)
	}
	// Past the reuse window it runs again; this time it answers.
	old := *readiness.ProbeReuseWindow()
	*readiness.ProbeReuseWindow() = 0
	t.Cleanup(func() { *readiness.ProbeReuseWindow() = old })
	f.mu.Lock()
	f.checks = nil
	f.mu.Unlock()
	r4 := getReadiness(t, s, "probe=1", "")
	if r4.Probe == nil || !r4.Probe.OK || readinessStep(t, r4, readiness.StepModel).State != readiness.StepOK ||
		len(f.checked) != 2 || r4.Mode != readiness.ReadinessFull {
		t.Fatalf("again later: %+v, checked %v", r4, f.checked)
	}
	if first := readinessStep(t, r4, readiness.StepFirstMessage); first.State != readiness.StepOK || r4.Next != nil {
		t.Fatalf("probe ok should complete first_message: first = %+v, next = %v", first, r4.Next)
	}
	// Stays ok on later reads without probe and persists AnsweredAt.
	r5 := getReadiness(t, s, "", "")
	if first := readinessStep(t, r5, readiness.StepFirstMessage); first.State != readiness.StepOK || r5.Next != nil {
		t.Fatalf("persisted first_message: %+v", first)
	}
}

// A client that stops waiting for its probe (its own time ran out, the page closed) does not cut the check off: the
// result is kept, and the next try within the reuse window answers it instead of starting the check again (#1892).
func TestReadinessProbeOutlivesTheClient(t *testing.T) {
	f, s, _ := readyMachine(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	var asked atomic.Int32 // the checks the node was asked for, the one cut off too
	f.mu.Lock()
	f.checkWait = func(ctx context.Context) error {
		asked.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return ctx.Err() // a check cut off with the client fails, however the select woke
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = serveHTTP(ctx, s, assistantwire.HTTPRequest{Method: "GET", Path: "/api/v1/assistant/readiness", Query: "probe=1"}, s.lang)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the check never started")
	}
	cancel() // the client hangs up while the check runs
	close(release)
	<-done
	r := getReadiness(t, s, "probe=1", "")
	if r.Probe == nil || !r.Probe.OK || asked.Load() != 1 {
		t.Fatalf("the try after: %+v, checks asked for %d (want the first one's result, 1)", r.Probe, asked.Load())
	}
}

// Signed in with a key (or a gateway's token) says nothing of whether the key works: the model stays unverified, and
// says what it runs on.
func TestReadinessKeyStatusUnverified(t *testing.T) {
	f, s, _ := readyMachine(t)
	f.auth = map[string]proto.ClaudeAuthStatus{"server/claude": {State: proto.ClaudeLoggedIn, AuthMethod: "api_key", KeySource: "ANTHROPIC_API_KEY"}}
	r := getReadiness(t, s, "", "")
	m := readinessStep(t, r, readiness.StepModel)
	if r.Mode != readiness.ReadinessFull || m.State != readiness.StepUnknown || m.Code != "model_unverified" ||
		m.Detail != "server 上的 Claude Code 用的是配好的账号或 Key，还没试过。发一句试试它能不能用。" {
		t.Fatalf("readiness = %+v", r)
	}
	// One button for the try, on the first message's step, where clients show how it went (#6317).
	if first := readinessStep(t, r, readiness.StepFirstMessage); m.Action != nil || first.State != readiness.StepTodo || first.Action == nil || first.Action.ID != "test_assistant" {
		t.Fatalf("the try's button: model %+v, first message %+v", m.Action, first)
	}
	// A main conversation replaced since counts as answered: the model step keeps the try then.
	f3 := newFakeHub().withMachine()
	f3.doctor = map[string]string{"server": "2.1.308，支持 --plugin-dir"}
	f3.settings = &Settings{Main: "m1", Former: []FormerMain{{MachineID: "server", SessionID: "m0"}}}
	f3.auth = f.auth
	r3 := getReadiness(t, newServiceOn(t, f3, &memStore{}), "", "")
	if m3, first3 := readinessStep(t, r3, readiness.StepModel), readinessStep(t, r3, readiness.StepFirstMessage); first3.State != readiness.StepOK || m3.Action == nil || m3.Action.ID != "test_assistant" {
		t.Fatalf("first message ok: model %+v, first message %+v", m3, first3)
	}
	// An unknown status (an old Claude Code, a launcher that drops the arguments) is no evidence either way.
	f2, s2, _ := readyMachine(t)
	f2.auth = map[string]proto.ClaudeAuthStatus{"server/claude": {State: proto.ClaudeAuthUnknown, Reason: proto.ClaudeAuthOld}}
	if m := readinessStep(t, getReadiness(t, s2, "", ""), readiness.StepModel); m.State != readiness.StepUnknown || m.Detail != "发一句试试，确认模型能回答。" {
		t.Fatalf("unknown status: %+v", m)
	}
}
