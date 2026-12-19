package rexhost

import (
	"context"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/extensions/engines-extra/rexcli"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

// applyProgramStatus overlays a live report on the process-based row. Rex keeps some records after the program
// exits, so a snapshot must match the record's owner to the foreground even when Rex still returns a status.
func (h *Host) applyProgramStatus(ctx context.Context, sessionID, blockID string, fg *rexcli.Proc, a *host.Agent) {
	if fg.Pid() <= 0 {
		return
	}
	for _, program := range []string{fg.Name(), fg.Argv0(), fg.Path(), fg.InvokedPath()} {
		name := host.ProgName(program)
		if host.ShellProgram(program) || name == "powershell" || name == "herdr" {
			return
		}
	}
	records, err := h.c.ProgramStatuses(ctx, sessionID, blockID)
	if err != nil {
		return // Older Rex servers or unavailable status reads leave process detection intact.
	}
	var selected rexcli.ProgramStatus
	agent := ""
	for _, record := range records {
		if !record.OwnedBy(fg) {
			continue
		}
		kind := rexReportedAgent(record.App(), a.Agent)
		if kind == "" || a.Agent != "" && kind != a.Agent {
			continue
		}
		// The first matching record names the agent. A child record for the same agent may need the user
		// even while the root reports working.
		if agent == "" || agent == kind && record.State().Blocked() {
			agent, selected = kind, record
			if selected.State().Blocked() {
				break
			}
		}
	}
	if agent == "" {
		return
	}
	state, status := rexProgramState(selected.State())
	kind := dialogwire.OSC7501Kind(selected.Kind().String())
	message := rexStatusMessage(selected.Message())
	a.Agent, a.AgentStatus = agent, status
	a.ForegroundPID = fg.Pid()
	a.OSC7501 = &dialogwire.OSC7501Status{
		App: selected.App(), State: state, Kind: kind, Message: message,
		Authoritative: (agent == "claude" || agent == "codex") && status != proto.StatusUnknown &&
			(state == dialogwire.OSC7501Blocked || kind == dialogwire.OSC7501KindUnknown),
	}
	if selected.State().Blocked() {
		a.Attention = message
		if a.Attention == "" {
			a.Attention = selected.Kind().String()
		}
	}
}

// rexReportedAgent projects OSC app IDs onto Persona agent names. The protocol also covers builds and other
// programs, so only agent IDs are eligible. TRAE can report as Codex.
func rexReportedAgent(app, foreground string) string {
	switch app = strings.ToLower(app); app {
	case "":
		return foreground
	case "claude", "claude-code":
		return "claude"
	case "codex":
		if foreground == "traex" {
			return foreground
		}
		return app
	case "trae":
		if foreground == "traex" {
			return foreground
		}
	case "traex", "traecli", "trae-cli", "trae_cli":
		return "traex"
	case "antigravity":
		return "agy"
	case "agy", "pi", "omp", "opencode", "amp", "droid":
		return app
	}
	return ""
}

func rexProgramState(state rexcli.ProgramState) (dialogwire.OSC7501State, string) {
	switch {
	case state.Idle():
		return dialogwire.OSC7501Idle, proto.StatusIdle
	case state.Working():
		return dialogwire.OSC7501Working, proto.StatusWorking
	case state.Blocked():
		return dialogwire.OSC7501Blocked, proto.StatusBlocked
	case state.Done():
		return dialogwire.OSC7501Done, proto.StatusDone
	case state.Failed():
		return dialogwire.OSC7501Error, proto.StatusUnknown
	default:
		return dialogwire.OSC7501Unknown, proto.StatusUnknown
	}
}

// rexStatusMessage keeps one plain-text line of program-supplied attention text.
func rexStatusMessage(message string) string {
	line, _, _ := strings.Cut(message, "\n")
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, line)
	runes := []rune(strings.TrimSpace(line))
	return string(runes[:min(len(runes), 256)])
}

type rexStatusPane struct{ session, block string }

// rexStatusChanges lives for one event subscription. Events set refresh priority, while snapshots check ownership
// and decide which record to show. A first change may follow a blocked record that predates the subscription.
type rexStatusChanges map[rexStatusPane]map[rexcli.StatusRecordID]bool

func (s rexStatusChanges) urgent(ev rexcli.Event) bool {
	if ev.Type() == "session_destroyed" {
		for pane := range s {
			if pane.session == ev.SessionID() {
				delete(s, pane)
			}
		}
		return false
	}
	if ev.BlockID() == "" || ev.SessionID() == "" {
		return false
	}
	pane := rexStatusPane{session: ev.SessionID(), block: ev.BlockID()}
	if ev.Kind() == "block_closed" {
		delete(s, pane)
		return false
	}
	records := s[pane]
	if id, state, ok := ev.ProgramStatusChange(); ok {
		if records == nil {
			records = make(map[rexcli.StatusRecordID]bool)
			s[pane] = records
		}
		was, known := records[id]
		blocked := state.Blocked()
		records[id] = blocked
		return !known || was != blocked
	}
	urgent := false
	for _, id := range ev.RemovedProgramStatuses() {
		was, known := records[id]
		urgent = urgent || !known || was
		delete(records, id)
	}
	if len(records) == 0 {
		delete(s, pane)
	}
	if ev.Name() == "process_changed" || ev.Name() == "child_exited" {
		for _, blocked := range records {
			urgent = urgent || blocked
		}
	}
	return urgent
}
