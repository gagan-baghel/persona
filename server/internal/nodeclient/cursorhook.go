package nodeclient

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// CursorFlag marks the entries Persona puts in the Cursor CLI's user hooks file (node/cursorhooks.go):
// `<binary> hook --cursor <event>`. The hook only reports which conversation a pane runs and where its turn is; it
// answers `{}` at once, so Cursor's own approvals and allowlist decide as before.
const CursorFlag = "--cursor"

// CursorHookKind is the node socket request that carries one report (node/cursor_pane.go).
const CursorHookKind = "cursor.hook"

// CursorEvents are the Cursor hook events Persona listens to: the conversation a pane runs (sessionStart,
// beforeSubmitPrompt), the turn (beforeSubmitPrompt, stop, sessionEnd) and the exact command an approval asks about
// (beforeShellExecution, beforeMCPExecution; postToolUse says the tool call is over).
var CursorEvents = []string{"sessionStart", "beforeSubmitPrompt", "beforeShellExecution", "beforeMCPExecution",
	"postToolUse", "stop", "sessionEnd"}

// cursorReport is what one Cursor hook tells the node about the pane it runs in (its wire shape, read by
// node/cursor_pane.go).
type cursorReport struct {
	Event          string `json:"event"`
	Conversation   string `json:"conversation"`
	TranscriptPath string `json:"transcript_path,omitempty"`
	// Command is the shell command (or MCP tool) a beforeShellExecution (beforeMCPExecution) is about, clipped.
	Command   string `json:"command,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	// Status is a stop's status (completed, aborted, error).
	Status string `json:"status,omitempty"`
}

// cursorInputLimit bounds what the hook reads from Cursor: the fields it needs are a few kilobytes at most.
const cursorInputLimit = 1 << 20

// cursorCommandMax bounds the command a report carries; a card shows a few lines of it.
const cursorCommandMax = 4 << 10

// cursorHookWait bounds the whole hook: Cursor waits for it before the event goes on.
const cursorHookWait = 2 * time.Second

// CursorReportJSON is the report the hook sends the node for Cursor's hook input of event. False when the event is not
// one Persona listens to or the input names no conversation id in UUID form (a session_id that disagrees with it is
// not Cursor's input either).
func CursorReportJSON(event string, input []byte) (json.RawMessage, bool) {
	rep, ok := parseCursorReport(event, input)
	if !ok {
		return nil, false
	}
	body, err := json.Marshal(rep)
	return body, err == nil
}

func parseCursorReport(event string, input []byte) (cursorReport, bool) {
	known := false
	for _, e := range CursorEvents {
		known = known || e == event
	}
	var in struct {
		Conversation string `json:"conversation_id"`
		Session      string `json:"session_id"`
		Event        string `json:"hook_event_name"`
		Transcript   string `json:"transcript_path"`
		Command      string `json:"command"`
		Cwd          string `json:"cwd"`
		ToolUseID    string `json:"tool_use_id"`
		Status       string `json:"status"`
		ToolName     string `json:"tool_name"`
		Server       string `json:"server"`
	}
	if !known || json.Unmarshal(input, &in) != nil || !agyUUID.MatchString(in.Conversation) ||
		in.Session != "" && !strings.EqualFold(in.Session, in.Conversation) || in.Event != "" && in.Event != event {
		return cursorReport{}, false
	}
	rep := cursorReport{Event: event, Conversation: strings.ToLower(in.Conversation), TranscriptPath: in.Transcript,
		Cwd: in.Cwd, ToolUseID: clipUTF8(in.ToolUseID, 128)}
	switch event {
	case "beforeShellExecution":
		rep.Command = clipUTF8(in.Command, cursorCommandMax)
	case "beforeMCPExecution":
		rep.Command = clipUTF8(strings.TrimSpace(in.Server+" "+in.ToolName), cursorCommandMax)
	case "stop":
		rep.Status = clipUTF8(in.Status, 32)
	}
	return rep, true
}

// clipUTF8 cuts s to at most n bytes on a character boundary.
func clipUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// RunCursorHook is `<binary> hook --cursor <event>`: Cursor's hook input on stdin, `{}` on stdout whatever happens, so
// Cursor goes on at once. No pane in the environment (the Cursor editor runs the same user hooks), no node, input
// that is not Cursor's: nothing is reported and nothing is dialed.
func RunCursorHook(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, getenv func(string) string) {
	defer func() { _, _ = io.WriteString(stdout, "{}\n") }()
	if len(args) == 0 {
		return
	}
	pane := HookPane(getenv)
	if pane == "" {
		return
	}
	if !hasNodeSocket() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, cursorHookWait)
	defer cancel()
	read := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(stdin, cursorInputLimit))
		read <- b
	}()
	var input []byte
	select {
	case input = <-read:
	case <-ctx.Done():
		return
	}
	body, ok := CursorReportJSON(args[0], input)
	if !ok {
		return
	}
	_, _ = Dial(ctx, Request{Kind: CursorHookKind, Input: body, Pane: pane})
}
