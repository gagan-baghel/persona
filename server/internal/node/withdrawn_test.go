package node

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// #24231: Esc before Claude answers makes Claude Code take the turn back: the message stays in the transcript with
// nothing under it, and its words go back into the input box. The node judges it only when the transcript and the
// terminal say so together (withdrawn.go). withdrawSim is the terminal: a herdr pane with Claude at rest or working,
// its input box, its title, and every key pressed in it.

const withdrawID = "0d000000-0000-4000-8000-000000024231"

type withdrawSim struct {
	mu       sync.Mutex
	agent    string // "claude", "codex"
	status   string // the host's agent_status
	title    string // the terminal title, with Claude's mark (✳ resting, ◐ working)
	workLine bool   // Claude's work line above the box ("✻ Thinking… (…)")
	escHint  bool   // "esc to interrupt" under the box
	box      string // the input box
	keys     []string
}

func newWithdrawSim(box string) *withdrawSim {
	return &withdrawSim{agent: "claude", status: proto.StatusIdle, title: "✳ Weather app", box: box}
}

func (s *withdrawSim) screen(ansi bool) string {
	rule := simLine
	if ansi {
		rule = "\x1b[38;2;136;136;136m" + simLine + "\x1b[0m"
	}
	rows := []string{"❯ 一", "● 答一", ""}
	if s.workLine {
		rows = append(rows, "✻ Thinking… (3s · ↓ 120 tokens)", "")
	}
	box := strings.Split(s.box, "\n")
	rows = append(rows, rule, "❯ "+box[0])
	for _, l := range box[1:] {
		rows = append(rows, "  "+l)
	}
	foot := "  ⏵⏵ auto mode on (shift+tab to cycle)"
	if s.escHint {
		foot += " · esc to interrupt"
	}
	return strings.Join(append(rows, rule, foot), "\n")
}

func (s *withdrawSim) key(k string) {
	s.keys = append(s.keys, k)
	switch k {
	case "ctrl+c":
		s.box = ""
	case "ctrl+u":
		if !strings.Contains(s.box, "\n") {
			s.box = ""
		}
	}
}

func (s *withdrawSim) pressed() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.keys, " ")
}

func (s *withdrawSim) set(f func(s *withdrawSim)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

func (s *withdrawSim) serve(t *testing.T) *herdr.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "hw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := herdr.Listen(filepath.Join(dir, "h.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadBytes('\n')
			var req struct {
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			_ = json.Unmarshal(line, &req)
			s.mu.Lock()
			agent := map[string]any{"agent": s.agent, "agent_status": s.status, "pane_id": "p1", "terminal_title": s.title,
				"terminal_title_stripped": strings.TrimLeft(s.title, "✳◐◑◒◓ ")}
			var result any = map[string]any{}
			switch req.Method {
			case "agent.get":
				result = map[string]any{"agent": agent}
			case "pane.get":
				result = map[string]any{"pane": agent}
			case "pane.read":
				result = map[string]any{"read": map[string]any{"text": s.screen(req.Params["format"] == "ansi")}}
			case "pane.send_keys":
				for _, k := range req.Params["keys"].([]any) {
					s.key(k.(string))
				}
			}
			s.mu.Unlock()
			b, _ := json.Marshal(map[string]any{"id": req.ID, "result": result})
			_, _ = conn.Write(append(b, '\n'))
			conn.Close()
		}
	}()
	return &herdr.Client{Socket: filepath.Join(dir, "h.sock")}
}

// withdrawLines: an answered message, then "按这个做" sent at `at` with its attachments under it and nothing else
// (what a withdrawn turn and a just-started one both leave), then `more`.
func withdrawLines(at time.Time, more ...string) []string {
	ts := func(d time.Duration) string { return at.Add(d).UTC().Format(time.RFC3339Nano) }
	return append([]string{
		`{"type":"user","uuid":"u1","parentUuid":null,"timestamp":"` + ts(-time.Minute) + `","message":{"role":"user","content":"一"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"` + ts(-50*time.Second) + `","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"答一"}]}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"t1","parentUuid":"a1","timestamp":"` + ts(-49*time.Second) + `","durationMs":1000}`,
		`{"type":"user","uuid":"u2","parentUuid":"t1","timestamp":"` + ts(0) + `","message":{"role":"user","content":"按这个做"}}`,
		`{"type":"attachment","uuid":"x2","parentUuid":"u2","timestamp":"` + ts(0) + `","attachment":{"type":"environment"}}`,
	}, more...)
}

// withdrawNode is a node with one Claude in a herdr pane (sim) and its transcript.
func withdrawNode(t *testing.T, sim *withdrawSim, lines []string) (*Node, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), withdrawID+".jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := &Node{hosts: herdrHosts(sim.serve(t)), state: newState()}
	n.agents = map[string]host.Agent{withdrawID: {Agent: sim.agent, PaneID: "w1:p1", Cwd: "/work/repo", AgentStatus: sim.status, RawTitle: sim.title}}
	n.paths, n.metas, n.bgScans = map[string]string{withdrawID: p}, map[string]quickMeta{}, map[string]*bgScan{}
	n.files, n.watches = map[string]*transcript.File{}, map[string]*watch{}
	return n, p
}

func (n *Node) isWithdrawn(t *testing.T, line string) bool {
	t.Helper()
	f, err := n.file(withdrawID)
	if err != nil {
		t.Fatal(err)
	}
	return f.IsWithdrawn(line)
}

func TestWithdrawnWhenTranscriptAndTerminalSaySo(t *testing.T) {
	at := time.Now().Add(-2 * time.Second)
	sim := newWithdrawSim("按这个做")
	n, _ := withdrawNode(t, sim, withdrawLines(at))
	n.echoes.expect(echoRecord{SessionID: withdrawID, ClientMsgID: "cid-1", Text: "按这个做", SentAt: at, Line: "u2", In: echoInTranscript})
	if !n.lookOnce(withdrawID, "w1:p1") {
		t.Fatal("the look found nothing to decide")
	}
	if !n.isWithdrawn(t, "u2") {
		t.Fatal("not marked withdrawn")
	}
	if r, _ := n.echoes.record(withdrawID, "cid-1"); r.Withdrawn.IsZero() {
		t.Fatal("the send's record does not say withdrawn: the hub would keep it as delivered")
	}
	if !n.withdraws.covers(withdrawID, at) {
		t.Fatal("the open turn is not covered by the verdict")
	}
	if got := sim.pressed(); got != "" {
		t.Fatalf("the node pressed %q in the terminal while judging", got)
	}
}

// The status: a Claude its host calls idle with a fresh open turn is working until the terminal is looked at; the look
// starts from the status itself, and once it decides, the turn is over (no "Thinking" for a turn Claude took back).
func TestWithdrawnTurnIsOverForTheStatus(t *testing.T) {
	at := time.Now().Add(-2 * time.Second)
	sim := newWithdrawSim("按这个做")
	n, _ := withdrawNode(t, sim, withdrawLines(at))
	a := n.agents[withdrawID]
	if got := n.claudeStatus(withdrawID, a, time.Now()); got != proto.StatusWorking {
		t.Fatalf("before the look: %q", got)
	}
	eventually(t, "the status starts the look and it decides", func() bool { return n.isWithdrawn(t, "u2") })
	if got := n.claudeStatus(withdrawID, a, time.Now()); got != proto.StatusIdle {
		t.Fatalf("after the verdict: %q, want the host's idle", got)
	}
}

// One fact alone, or anything that says Claude went on or works, is no verdict: the message stays sent.
func TestNotWithdrawn(t *testing.T) {
	at := time.Now().Add(-2 * time.Second)
	reply := `{"type":"assistant","uuid":"a2","parentUuid":"x2","timestamp":"` + at.Add(time.Second).UTC().Format(time.RFC3339Nano) + `","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"1 2 3"}]}}`
	interrupt := func(parent string) string {
		return `{"type":"user","uuid":"i2","parentUuid":"` + parent + `","timestamp":"` + at.Add(2*time.Second).UTC().Format(time.RFC3339Nano) + `","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`
	}
	queued := `{"type":"user","uuid":"u3","parentUuid":"i2","timestamp":"` + at.Add(3*time.Second).UTC().Format(time.RFC3339Nano) + `","message":{"role":"user","content":"也看看测试"}}`
	cases := []struct {
		name  string
		lines []string
		sim   func(s *withdrawSim)
		hold  bool // a send holds the session's input lock
		again bool // the look ends undecided: later looks may still decide
	}{
		{name: "the box is empty (only the transcript says so)", lines: withdrawLines(at), sim: func(s *withdrawSim) { s.box = "" }, again: true},
		{name: "the reply began (only the box says so)", lines: withdrawLines(at, reply)},
		{name: "interrupted after the reply began", lines: withdrawLines(at, reply, interrupt("a2")), sim: func(s *withdrawSim) { s.box = "" }},
		// The queued message is the newest and unanswered now (Claude runs it next): looked at again, never u2.
		{name: "a message queued behind it", lines: withdrawLines(at, interrupt("x2"), queued), sim: func(s *withdrawSim) { s.box = "" }, again: true},
		{name: "words edited in the terminal", lines: withdrawLines(at), sim: func(s *withdrawSim) { s.box = "按这个做，先跑测试" }, again: true},
		{name: "the host says working", lines: withdrawLines(at), sim: func(s *withdrawSim) { s.status = proto.StatusWorking }, again: true},
		{name: "the title shows the spinner", lines: withdrawLines(at), sim: func(s *withdrawSim) { s.title = "◐ Weather app" }, again: true},
		{name: "a work line above the box", lines: withdrawLines(at), sim: func(s *withdrawSim) { s.workLine = true }, again: true},
		{name: "esc to interrupt under the box", lines: withdrawLines(at), sim: func(s *withdrawSim) { s.escHint = true }, again: true},
		{name: "a send is typing into the session", lines: withdrawLines(at), hold: true, again: true},
		{name: "not Claude in the pane", lines: withdrawLines(at), sim: func(s *withdrawSim) { s.agent = "codex" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sim := newWithdrawSim("按这个做")
			if c.sim != nil {
				sim.set(c.sim)
			}
			n, _ := withdrawNode(t, sim, c.lines)
			if c.hold {
				unlock := n.execution().Writes().Take(withdrawID)
				defer unlock()
			}
			if decided := n.lookOnce(withdrawID, "w1:p1"); decided == c.again {
				t.Fatalf("look decided %v, want %v", decided, !c.again)
			}
			for _, line := range []string{"u2", "u3"} {
				if f := n.files[withdrawID]; f != nil && f.IsWithdrawn(line) {
					t.Fatalf("%s marked withdrawn", line)
				}
			}
			if n.withdraws.covers(withdrawID, at) {
				t.Fatal("a verdict was kept")
			}
			if got := sim.pressed(); got != "" {
				t.Fatalf("pressed %q", got)
			}
		})
	}
}

// Codex and the other runtimes keep their own behaviour: claudeStatus is not theirs, and the look never starts.
func TestWithdrawnOnlyForClaude(t *testing.T) {
	at := time.Now().Add(-2 * time.Second)
	sim := newWithdrawSim("按这个做")
	sim.agent = "codex"
	n, _ := withdrawNode(t, sim, withdrawLines(at))
	a := n.agents[withdrawID]
	if got := n.claudeStatus(withdrawID, a, time.Now()); got != a.AgentStatus {
		t.Fatalf("codex status %q", got)
	}
	// claudeStatus returned before it could start a look (no goroutine to wait for): none was ever noted.
	n.withdraws.mu.Lock()
	looked := len(n.withdraws.looked)
	n.withdraws.mu.Unlock()
	if looked != 0 || n.withdraws.covers(withdrawID, at) {
		t.Fatal("a Codex session was looked at")
	}
	if got := sim.pressed(); got != "" {
		t.Fatalf("pressed %q", got)
	}
}

// A node that started again gets the send's record back from the hub (session.echoes) with its verdict: the message is
// marked again from it, without looking at a box someone may have emptied since.
func TestWithdrawnRecordAfterRestart(t *testing.T) {
	at := time.Now().Add(-2 * time.Second)
	sim := newWithdrawSim("")
	n, _ := withdrawNode(t, sim, withdrawLines(at))
	n.echoes.expect(echoRecord{SessionID: withdrawID, ClientMsgID: "cid-1", Text: "按这个做", SentAt: at, Line: "u2", In: echoInTranscript, Withdrawn: at.Add(time.Second)})
	if !n.lookOnce(withdrawID, "w1:p1") || !n.isWithdrawn(t, "u2") {
		t.Fatal("the recorded verdict was not applied")
	}
	if _, w, ok := n.withdraws.inPane("w1:p1"); ok {
		t.Fatalf("a recorded verdict claims words in the box: %+v", w)
	}
}

// Sending again (#24231 edge case): the withdrawn words are still in Claude's box. The node empties it before typing
// when it holds exactly them, so the new message is neither glued to them nor sent with them; edited words are the
// person's draft and refuse the send as before.
func TestSendAfterWithdrawnEmptiesTheBox(t *testing.T) {
	judged := func(t *testing.T, box string) (*Node, *withdrawSim) {
		t.Helper()
		at := time.Now().Add(-2 * time.Second)
		sim := newWithdrawSim(box)
		n, _ := withdrawNode(t, sim, withdrawLines(at))
		if !n.lookOnce(withdrawID, "w1:p1") || !n.isWithdrawn(t, "u2") {
			t.Fatal("no verdict")
		}
		return n, sim
	}
	t.Run("one row", func(t *testing.T) {
		n, sim := judged(t, "按这个做")
		if err := n.checkPaneReady(context.Background(), "w1:p1", "claude", sendOpts{}); err != nil {
			t.Fatalf("refused: %v", err)
		}
		if got := sim.pressed(); got != "ctrl+k ctrl+u" {
			t.Fatalf("keys %q", got)
		}
		if sim.box != "" {
			t.Fatalf("box %q: the next message would be glued to it", sim.box)
		}
		// Once emptied, nothing more is pressed on the next send.
		if err := n.checkPaneReady(context.Background(), "w1:p1", "claude", sendOpts{}); err != nil || sim.pressed() != "ctrl+k ctrl+u" {
			t.Fatalf("second send: %v, keys %q", err, sim.pressed())
		}
	})
	t.Run("wrapped across rows", func(t *testing.T) {
		at := time.Now().Add(-2 * time.Second)
		long := "按这个做，先把天气小组件的网络请求换成新的接口，然后跑一遍单元测试，再把截图发我看看"
		lines := withdrawLines(at)
		lines[3] = strings.Replace(lines[3], `"content":"按这个做"`, `"content":"`+long+`"`, 1)
		sim := newWithdrawSim(long[:len(long)/2] + "\n" + long[len(long)/2:])
		n, _ := withdrawNode(t, sim, lines)
		if !n.lookOnce(withdrawID, "w1:p1") {
			t.Fatal("no verdict")
		}
		if err := n.checkPaneReady(context.Background(), "w1:p1", "claude", sendOpts{}); err != nil {
			t.Fatalf("refused: %v", err)
		}
		if got := sim.pressed(); got != "ctrl+c" {
			t.Fatalf("keys %q", got)
		}
	})
	t.Run("edited in the terminal", func(t *testing.T) {
		n, sim := judged(t, "按这个做")
		sim.set(func(s *withdrawSim) { s.box = "按这个做，先跑测试" })
		err := n.checkPaneReady(context.Background(), "w1:p1", "claude", sendOpts{})
		if code := rewindCode(t, err); code != "input_draft" {
			t.Fatalf("code %q", code)
		}
		if got := sim.pressed(); got != "" {
			t.Fatalf("pressed %q on a draft of the user's", got)
		}
	})
	t.Run("Claude working again", func(t *testing.T) {
		n, sim := judged(t, "按这个做")
		sim.set(func(s *withdrawSim) { s.workLine, s.escHint = true, true })
		err := n.checkPaneReady(context.Background(), "w1:p1", "claude", sendOpts{})
		if code := rewindCode(t, err); code != "input_draft" {
			t.Fatalf("code %q", code)
		}
		if got := sim.pressed(); got != "" {
			t.Fatalf("pressed %q while Claude works (ctrl+c would stop it)", got)
		}
	})
	t.Run("no verdict", func(t *testing.T) {
		at := time.Now().Add(-2 * time.Second)
		sim := newWithdrawSim("按这个做")
		n, _ := withdrawNode(t, sim, withdrawLines(at))
		err := n.checkPaneReady(context.Background(), "w1:p1", "claude", sendOpts{})
		if code := rewindCode(t, err); code != "input_draft" {
			t.Fatalf("code %q", code)
		}
		if got := sim.pressed(); got != "" {
			t.Fatalf("pressed %q", got)
		}
	})
}

// withdrawnWords reads the line's own text: a long paste stays wrapped (the box shows its placeholder), a message
// with pictures pasted in the terminal is not words alone.
func TestWithdrawnWords(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"message":{"role":"user","content":"\n\n<pasted_content id=\"677f\">\na\nb\n</pasted_content id=\"677f\">\n"}}`,
		`{"type":"user","uuid":"u2","parentUuid":null,"message":{"role":"user","content":[{"type":"text","text":"一块"}]}}`,
		`{"type":"user","uuid":"u3","parentUuid":null,"message":{"role":"user","content":[{"type":"image","source":{}},{"type":"text","text":"看图"}]}}`,
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := withdrawnWords(p, "u1"); !ok || !strings.Contains(got, "<pasted_content") {
		t.Fatalf("u1: %q %v", got, ok)
	}
	if got, ok := withdrawnWords(p, "u2"); !ok || got != "一块" {
		t.Fatalf("u2: %q %v", got, ok)
	}
	if _, ok := withdrawnWords(p, "u3"); ok {
		t.Fatal("u3: a message with a picture")
	}
	if _, ok := withdrawnWords(p, "nope"); ok {
		t.Fatal("a line that is not there")
	}
}
