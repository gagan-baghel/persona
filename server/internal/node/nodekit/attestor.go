package nodekit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Attestor verifies the nearest process that owns a socket call. An empty
// result is final, even if a more privileged ancestor could supply evidence.
type Attestor interface {
	Attest(pid int, session string) (class, generation string)
}

type Owners map[int]Attestor

// Bind records even an unqualified owner. Two independent owners of a PID
// make that part of the lineage ambiguous.
func (o Owners) Bind(pid int, a Attestor) {
	if _, exists := o[pid]; exists {
		a = nil
	}
	o[pid] = a
}

func SourceTool(name string) bool {
	switch name {
	case "agent_send", "a2a_send", "report_to_supervisor", "task_review", "task_plan", "task_retry", "task_spawn", "agent_start", "dispatch_start", "conversation_send":
		return true
	}
	return false
}

func (o Owners) Proof(line []int, session, name string, args json.RawMessage) proto.SourcePermission {
	for _, pid := range line {
		a, found := o[pid]
		if !found {
			continue
		}
		if a != nil && pid > 0 && session != "" && SourceTool(name) {
			class, gen := a.Attest(pid, session)
			p := proto.SourcePermission{At: time.Now().UTC(), Session: session, Class: class, Generation: gen, Digest: proto.SourceCallDigest(name, args)}
			if p.Valid() {
				return p
			}
		}
		break
	}
	return proto.SourcePermission{}
}

func PermissionClass(mode string) string {
	switch mode {
	case proto.ModeBypass:
		return "bypass"
	case proto.ModeDefault, "acceptEdits", "auto", "dontAsk":
		return "prompting"
	}
	return ""
}

// Claude reads the acknowledged mode under the process settings lock, or
// brackets an external session's transcript read with generation checks.
func Claude(session string, thread, mode, generation func() string, registered func(string) bool) Attestor {
	return claude{session, thread, mode, generation, registered}
}

type claude struct {
	session    string
	thread     func() string
	mode       func() string
	generation func() string
	registered func(string) bool
}

func (c claude) Attest(pid int, session string) (string, string) {
	if c.generation == nil || c.mode == nil || c.session == "" || c.session != session && (c.thread == nil || c.thread() != session) {
		return "", ""
	}
	mark := c.generation()
	if mark == "" || c.registered != nil && !c.registered(mark) {
		return "", ""
	}
	class := PermissionClass(c.mode())
	if class == "" || c.generation() != mark {
		return "", ""
	}
	return class, fmt.Sprintf("%d/%s", pid, mark)
}

// On macOS the registry lacks a comparable start mark. Its file must
// have been written after the kernel creation time.
func RegistryMatches(pid int, dir, start, mark string) bool {
	if mark == "" {
		return false
	}
	if !strings.HasPrefix(mark, "darwin:") {
		return start == mark
	}
	var sec, usec int64
	if _, err := fmt.Sscanf(mark, "darwin:%d:%d", &sec, &usec); err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, strconv.Itoa(pid)+".json"))
	return err == nil && !st.ModTime().Before(time.Unix(sec, usec*1000))
}

func Antigravity(session, start string, runtimePID int, verify func() (string, string, bool, bool)) Attestor {
	return antigravity{session, start, runtimePID, verify}
}

type antigravity struct {
	session, start string
	runtimePID     int
	// verify rechecks worker identity, runtime connection and session binding.
	verify func() (ack, row string, inbox, ok bool)
}

func (a antigravity) Attest(pid int, session string) (string, string) {
	if a.session != session || a.verify == nil {
		return "", ""
	}
	ack, row, inbox, ok := a.verify()
	class := PermissionClass(ack)
	if !ok || class == "" || inbox && class == "bypass" || row != "" && PermissionClass(row) != class {
		return "", ""
	}
	mark := a.start
	if mark == "" && a.runtimePID > 0 {
		mark = "runtime-" + strconv.Itoa(a.runtimePID)
	}
	if mark == "" {
		return "", ""
	}
	return class, fmt.Sprintf("%d/%s", pid, mark)
}

// CodexPolicy exists only on the app-server connection that returned the
// effective policy. Nothing persisted for resume can create this evidence.
type CodexPolicy struct {
	session, thread, turn, mode, approval, sandbox, class string
}

func ConfirmThread(session, thread, mode, approval, sandbox string, reply json.RawMessage, actual string) CodexPolicy {
	var got string
	if session == "" || thread == "" || mode == "" || json.Unmarshal(reply, &got) != nil || got != approval || actual != sandbox {
		return CodexPolicy{}
	}
	var class string
	switch {
	case sandbox == "dangerFullAccess" && approval == "never" && (mode == proto.ModeBypass || mode == "full"):
		class = "bypass"
	case sandbox == "workspaceWrite" && (approval == "on-request" || approval == "untrusted") && (mode == proto.ModeDefault || mode == "acceptEdits" || mode == "auto" || mode == "workspace"):
		class = "prompting"
	default:
		return CodexPolicy{}
	}
	return CodexPolicy{session: session, thread: thread, mode: mode, approval: approval, sandbox: sandbox, class: class}
}

// A turn can override thread policy. Bind only after a successful start with
// an explicit, matching policy. An unsolicited turn has no matching turn id.
func (p *CodexPolicy) StartTurn(thread, turn, status, mode string, params map[string]any) {
	p.turn = ""
	sandbox, _ := params["sandboxPolicy"].(map[string]any)
	if status == "inProgress" && thread == p.thread && mode == p.mode && params["approvalPolicy"] == p.approval && sandbox["type"] == p.sandbox {
		p.turn = turn
	}
}

func (p *CodexPolicy) EndTurn() { p.turn = "" }

func Codex(start string, mark func(int) string, current func() (CodexPolicy, string, string, string, bool)) Attestor {
	return codex{start, mark, current}
}

type codex struct {
	start string
	mark  func(int) string
	// current reads the connection, active thread and turn, and selected mode together.
	current func() (policy CodexPolicy, thread, turn, mode string, ok bool)
}

func (c codex) Attest(pid int, session string) (string, string) {
	if c.start == "" || c.mark == nil || c.mark(pid) != c.start || c.current == nil {
		return "", ""
	}
	p, thread, turn, mode, ok := c.current()
	if !ok || p.session != session || thread == "" || thread != p.thread || turn == "" || turn != p.turn || mode != p.mode || p.class == "" || c.mark(pid) != c.start {
		return "", ""
	}
	return p.class, fmt.Sprintf("%d/%s", pid, c.start)
}
