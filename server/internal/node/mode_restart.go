package node

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/screen"
)

// Allow All for a running Claude Code Agent that cannot reach it with shift+tab (#6476).
//
// Claude Code puts bypassPermissions in its shift+tab cycle only when it was started with a bypass flag (argsCanBypass,
// #1379): for any other process no key reaches it. Picking Allow All for such an agent (session.modes with
// permission_mode bypassPermissions while bypass_available is false) is not refused any more. The node queues a
// restart instead: once the agent's turn is over (it neither works nor waits for the user, nothing runs in the
// background a quit would end: switchBusy, the launcher switch's rule) the agent is quit with Ctrl+C and the same
// conversation resumed in the same terminal, on the launcher and model it runs on, with
// `--resume <id> --permission-mode bypassPermissions`, as a launcher switch restarts it (launcher_switch.go). Nothing
// running is interrupted: a busy agent keeps its turn, and the restart waits.
//
//   - The row says it waits (Session.bypass_pending) and keeps the mode it still runs in; the apps say the session will
//     restart to apply it.
//   - The session list starts it once the row is idle (modeRestartRow), as it runs a queued ultracode switch: it takes
//     its turn at the input as a message does (inputTurn), so a message sent meanwhile goes to the restarted agent, and
//     while it restarts the row is listed as starting (switchShare.begin): messages and the user's Resume wait for it.
//   - A draft in the box or a dialog in front puts it off (retried after modeRestartRetry, doubling); nothing is typed
//     over what someone types at the computer.
//   - Picking any other mode before it ran drops it (picking the mode it still runs in calls it off: cancelled, not
//     replaced, #11089); so does a restart that failed (the agent is resumed in the mode it had when the new start did
//     not come up), and a pick older than modeRestartMaxAge.
//   - It belongs to the claude process it was picked for (#10296): the pick keeps that process' pid and start (the
//     hooks', else its sessions/<pid>.json), and goes once that process has exited or the session runs in another one.
//     A claude that resumes the conversation later, at the computer or by Persona's Resume, was never chosen for Allow
//     All and is never restarted into it by an old pick. Where Persona cannot tell the process, the pick is refused.
//   - It lives in the node's memory, shared by a resident node's Nodes (switch_share.go): a node restart forgets it, and
//     nothing restarts the agent behind the user's back after that.
//   - What became of it (done, failed, dropped and why) goes to the manager as a session.mode_restart event, kept
//     with the session's mode changes (#10297, devices/mode_changes.go); session.modes answers applied "restart"
//     when a pick waits for one, "now" when it took effect at once.

const (
	modeRestartRetry    = 3 * time.Second
	modeRestartMaxRetry = time.Minute
	// modeRestartMaxAge: how long a pick waits for the turn to end. Long enough for a long turn, short enough that a pick
	// the owner has forgotten does not run hours later (#10296; a launcher switch's switchMaxAge is a day).
	modeRestartMaxAge = 2 * time.Hour
)

// errRestartProcessUnknown: Allow All by a restart is refused where Persona cannot tell which claude process the pick
// is for, so it could not tell when that process is gone (#10296). Coded so the hub returns 409 instead of 502.
var errRestartProcessUnknown = refusal(
	proto.CodeModesProcessUnknown,
	"Persona cannot tell which Claude Code process runs this session, so it cannot restart it in Full access; check the terminal or stop and resume the session, then try again",
	map[string]any{"delivered": "none", "retryable": true},
)

// listUserProcessArgv is the machine-wide process argv scan used when locating an unmapped live Claude process;
// tests override it to avoid scanning the host's live process table.
var listUserProcessArgv = userProcessArgv

// paneForegroundProcesser is an optional host capability (herdr) that returns raw foreground process entries
// including full argv and how the host's Linux PID namespace relates to this node's.
type paneForegroundProcesser interface {
	PaneForegroundProcesses(ctx context.Context, pane host.PaneRef) ([]herdr.Process, pidNSState, string, error)
}

// liveClaudeProc identifies a running Claude Code process for a session.
// Normally pid is the process's PID in this node's PID namespace (including after translating a container PID
// via Linux NSpid). When the terminal host runs in a sibling PID namespace whose processes are not visible in
// this node's /proc, pid is 0 and pane + panePID identify the live process through the terminal host's own
// pane.process_info, with argv from the host.
type liveClaudeProc struct {
	pid     int
	start   string
	pane    string
	panePID int
	argv    []string
}

func (p liveClaudeProc) known() bool {
	return p.pid > 0 || (p.pane != "" && p.panePID > 0)
}

func (p liveClaudeProc) canBypass() bool {
	if p.pid > 0 && claudeCanBypass(p.pid) {
		return true
	}
	return argsCanBypass(p.argv)
}

// modeRestart is a restart of a session in mode that waits for its turn to end, for the claude process pid (started
// at start) it was picked for, or for panePID inside pane when the host runs in a host-invisible PID namespace.
type modeRestart struct {
	mode     string
	at       time.Time
	pid      int
	start    string
	pane     string
	panePID  int
	applying bool
	retryAt  time.Time
	delay    time.Duration
}

// errRestartLater: the restart cannot go now (busy, a draft, a dialog) and waits for a later look.
var errRestartLater = errors.New("the agent is busy: the restart waits for its turn to end")

// setRestart queues a restart of session id in mode for the claude process pid / start ("" drops one).
func (s *switchShare) setRestart(id, mode string, now time.Time, pid int, start string) {
	s.setRestartFor(id, mode, now, liveClaudeProc{pid: pid, start: start})
}

// setRestartFor queues a restart of session id in mode for the identified live claude process ("" drops one).
func (s *switchShare) setRestartFor(id, mode string, now time.Time, proc liveClaudeProc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mode == "" {
		delete(s.restarts, id)
		return
	}
	if s.restarts == nil {
		s.restarts = map[string]*modeRestart{}
	}
	if r := s.restarts[id]; r != nil && r.mode == mode && r.pid == proc.pid && r.start == proc.start && r.pane == proc.pane && r.panePID == proc.panePID {
		return // already waiting: keep its place and its backoff
	}
	s.restarts[id] = &modeRestart{mode: mode, at: now, pid: proc.pid, start: proc.start, pane: proc.pane, panePID: proc.panePID}
}

// restartProcess is the claude process session id's waiting restart was picked for, 0 when none waits.
func (s *switchShare) restartProcess(id string) (pid int, start string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.restarts[id]; r != nil {
		return r.pid, r.start
	}
	return 0, ""
}

// restartTarget returns the full process identity (host pid/start or foreign-namespace pane/panePID) for session id's waiting restart.
func (s *switchShare) restartTarget(id string) (pid int, start, pane string, panePID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.restarts[id]; r != nil {
		return r.pid, r.start, r.pane, r.panePID
	}
	return 0, "", "", 0
}

// expireRestart drops session id's restart when it was picked over modeRestartMaxAge ago and is not being carried
// out, and returns its mode ("" when nothing went).
func (s *switchShare) expireRestart(id string, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.restarts[id]
	if r == nil || r.applying || now.Sub(r.at) <= modeRestartMaxAge {
		return ""
	}
	delete(s.restarts, id)
	return r.mode
}

// restartApplying: session id's restart is being carried out now (taken by takeRestart, not settled yet).
func (s *switchShare) restartApplying(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.restarts[id]
	return r != nil && r.applying
}

// restartMode is the mode session id waits to be restarted in, "" when none.
func (s *switchShare) restartMode(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.restarts[id]; r != nil {
		return r.mode
	}
	return ""
}

// takeRestart marks session id's restart as being tried and returns its mode, "" when none is due now.
func (s *switchShare) takeRestart(id string, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.restarts[id]
	if r == nil || r.applying || now.Before(r.retryAt) {
		return ""
	}
	if now.Sub(r.at) > modeRestartMaxAge {
		delete(s.restarts, id)
		return ""
	}
	r.applying = true
	return r.mode
}

// settleRestart ends a try of session id's restart in mode: done or failed drops it, errRestartLater puts it off.
// False means the user dropped or replaced this try meanwhile; its outcome must not be reported as a completion.
func (s *switchShare) settleRestart(id, mode string, err error, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.restarts[id]
	if r == nil || r.mode != mode {
		return false // dropped or replaced meanwhile
	}
	r.applying = false
	if !errors.Is(err, errRestartLater) {
		delete(s.restarts, id)
		return true
	}
	r.delay = min(max(r.delay*2, modeRestartRetry), modeRestartMaxRetry)
	r.retryAt = now.Add(r.delay)
	return true
}

// needsModeRestart: mode can reach session id's running agent only by starting it again (Allow All for a claude whose
// process has no bypass flag).
func (n *Node) needsModeRestart(id, mode string) bool {
	if mode != proto.ModeBypass {
		return false
	}
	canBypass, _ := n.canBypassKnown(nil, id)
	return !canBypass
}

// canBypassKnown reports whether session id's running claude process was started with a bypass flag (so shift+tab can
// reach Allow All), and whether Persona identified that live process at all. When hooks have not yet reported the
// process (for example after a node restart or before the first hook), liveClaudeProcess checks sessions/<pid>.json,
// the process scan and, when ctx is non-nil, the terminal pane's foreground processes, caching the result on n.hooks
// so /proc/<pid>/cmdline is read once per process.
func (n *Node) canBypassKnown(ctx context.Context, id string) (canBypass, known bool) {
	return n.canBypassKnownIn(ctx, id, nil)
}

func (n *Node) canBypassKnownIn(ctx context.Context, id string, pass *codexListPass) (canBypass, known bool) {
	if n.hooks.CanBypass(id) {
		return true, true
	}
	if hp, hs := n.hooks.Process(id); hp > 0 && processAlive(hp, hs) {
		return false, true
	}
	var proc liveClaudeProc
	if ctx != nil {
		proc = n.liveClaudeProcessInfo(ctx, id)
	} else {
		proc.pid, proc.start = n.agentProcessIn(id, pass)
	}
	if !proc.known() {
		return false, false
	}
	if proc.pid > 0 {
		if n.hooks != nil {
			n.hooks.Agent(id, proc.pid, proc.start, time.Now())
			if n.hooks.CanBypass(id) {
				return true, true
			}
		}
		return proc.canBypass(), true
	}
	return proc.canBypass(), true
}

// restartable says why session id cannot be restarted in its terminal by the node, nil when it can: a Claude Code
// Agent in a pane of a terminal host that can start one there, on a launcher Persona can tell, in a folder Persona can
// tell (what a launcher switch needs to come back).
func (n *Node) restartable(ctx context.Context, id string) error {
	a, _, _, err := n.switchSession(ctx, id, false)
	if err != nil {
		return err
	}
	if _, known := n.ownLauncher(id); !known {
		return fmt.Errorf("Persona cannot tell which launcher session %s runs on, so it could not resume it", id)
	}
	if n.switchCwd(id, a) == "" {
		return fmt.Errorf("Persona cannot tell which folder session %s's conversation belongs to", id)
	}
	return nil
}

// queueModeRestart queues session id's restart in mode for the claude process it runs in now, and has it tried at once
// (it waits when the agent is busy). Where that process cannot be told, nothing is queued (errRestartProcessUnknown).
func (n *Node) queueModeRestart(ctx context.Context, id, mode string) error {
	proc := n.liveClaudeProcessInfo(ctx, id)
	if !proc.known() {
		n.logf("session %s: restart in permission mode %s refused: its claude process is not known", id, mode)
		return errRestartProcessUnknown
	}
	// The Allow All pick queues a restart that later quits this process and resumes the same launcher/profile.
	// Run the same pre-start sign-in gate synchronously here, before the restart is queued and before anything
	// is quit, so an authoritative signed-out profile answers session.modes with the structured 409 and its
	// sign-in guidance instead of queueing a restart whose asynchronous failure would carry an empty reason.
	own, known := n.ownLauncher(id)
	if !known {
		n.logf("session %s: restart in permission mode %s refused: its launcher is not known", id, mode)
		return errRestartProcessUnknown
	}
	prev, _ := n.state.get(id)
	execution := n.ranExecution(id, prev)
	if err := n.claudeStartSignInRefusal(ctx, own, execution); err != nil {
		return err
	}
	n.switches().setRestartFor(id, mode, time.Now(), proc)
	if proc.pid > 0 {
		n.logf("session %s: restart in permission mode %s waits for the agent's turn to end (claude %d)", id, mode, proc.pid)
	} else {
		n.logf("session %s: restart in permission mode %s waits for the agent's turn to end (pane %s pid %d)", id, mode, proc.pane, proc.panePID)
	}
	n.notifySessions()
	go n.tryModeRestart(id)
	return nil
}

// dropModeRestart drops a restart session id waits for, as a pick of another mode, picked, does, and reports whether
// a waiting restart was dropped. A pick of the mode the session runs in now calls it off and changes nothing else
// (cancelled, #11089); any other replaces it.
func (n *Node) dropModeRestart(id, picked string) bool {
	mode := n.switches().restartMode(id)
	if mode == "" {
		return false
	}
	reason := proto.ModeRestartReasonReplaced
	if now, _ := n.modesOf(id); now == picked {
		reason = proto.ModeRestartReasonCancelled
	}
	n.switches().setRestart(id, "", time.Time{}, 0, "")
	n.logf("session %s: waiting restart in permission mode %s dropped: %s picked (%s)", id, mode, picked, reason)
	n.reportModeRestart(id, mode, proto.ModeRestartDropped, reason)
	n.notifySessions()
	return true
}

// reportModeRestart tells the manager what became of session id's restart in mode and why (a ModeRestartReason… code,
// #10297): kept with the session's mode changes.
func (n *Node) reportModeRestart(id, mode, outcome, reason string) {
	if n.peer == nil {
		return
	}
	_ = n.peer.Notify(proto.EventModeRestart, proto.ModeRestartEvent{SessionID: id, Mode: mode, Outcome: outcome, Reason: reason})
}

// restartGoneError: the claude a restart was picked for is gone (restartGone), so it is dropped, not failed: why in
// words for the log, and as a ModeRestartReason… code.
type restartGoneError struct{ why, code string }

func (e restartGoneError) Error() string { return e.why }

// agentProcess is the claude process session id runs in: as its hooks last reported it, else as the sessions/<pid>.json
// of a running claude with that session open says, else the process scan's record or cached pane pid; 0 when none can tell.
func (n *Node) agentProcess(id string) (pid int, start string) {
	return n.agentProcessIn(id, nil)
}

func (n *Node) agentProcessIn(id string, pass *codexListPass) (pid int, start string) {
	if pid, start := n.hooks.Process(id); pid > 0 && processAlive(pid, start) {
		return pid, start
	}
	if c, ok := n.liveClaudeByIDIn(id, pass); ok {
		return c.pid, claudeFileStart(c.ProcStart)
	}
	if r, ok := n.sessionRun(id); ok && r.PID > 0 && processAlive(r.PID, r.Start) {
		return r.PID, r.Start
	}
	n.mu.Lock()
	a, ok := n.agents[id]
	var cached int
	if ok && a.PaneID != "" {
		cached = n.panePIDs[a.PaneID].pid
	}
	n.mu.Unlock()
	if cached > 0 && n.claudePIDMatchesSession(cached, id) {
		return cached, procStartMark(cached)
	}
	return 0, ""
}

// liveClaudeProcess is agentProcess, falling back to the terminal host's live foreground processes,
// Linux PID-namespace translation (NSpid), pane metadata/descendants, and machine-wide session-ID scan
// (--session-id / --resume / open transcript fd) when hooks and session files do not identify the running
// claude process yet.
func (n *Node) liveClaudeProcess(ctx context.Context, id string) (pid int, start string) {
	proc := n.liveClaudeProcessInfo(ctx, id)
	return proc.pid, proc.start
}

var listProcessTable = listProcs

// argsHasPrintFlag reports whether a Claude CLI command line runs in non-interactive print mode (-p / --print)
// before "--" (for example `personad runner` running `claude -p`).
func argsHasPrintFlag(argv []string) bool {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "--" {
			return false
		}
		if argv[i] == "-p" || argv[i] == "--print" {
			return true
		}
	}
	return false
}

// argvSessionID extracts the explicit session UUID from --session-id / --resume / -r arguments before "--".
// Returns "" when none is present, the value is not a valid session ID, or --fork-session is set (a forked
// process runs a new session rather than the original ID).
func argvSessionID(argv []string) string {
	if len(argv) < 2 {
		return ""
	}
	var sessionID, resumeID string
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			break
		}
		if a == "--fork-session" || strings.HasPrefix(a, "--fork-session=") {
			return ""
		}
		switch {
		case a == "--session-id" && i+1 < len(argv):
			i++
			if validID(argv[i]) {
				sessionID = argv[i]
			}
		case strings.HasPrefix(a, "--session-id="):
			if v := strings.TrimPrefix(a, "--session-id="); validID(v) {
				sessionID = v
			}
		case (a == "--resume" || a == "-r") && i+1 < len(argv):
			i++
			if validID(argv[i]) {
				resumeID = argv[i]
			}
		case strings.HasPrefix(a, "--resume="):
			if v := strings.TrimPrefix(a, "--resume="); validID(v) {
				resumeID = v
			}
		case strings.HasPrefix(a, "-r="):
			if v := strings.TrimPrefix(a, "-r="); validID(v) {
				resumeID = v
			}
		}
	}
	return cmp.Or(resumeID, sessionID)
}

func rawHerdrProcessIsClaude(p herdr.Process) bool {
	if len(p.Argv) > 0 {
		if isClaudeCmd(p.Argv) {
			return true
		}
	}
	if host.ClaudeVersionName(p.Name) {
		return true
	}
	started := p.Argv0
	if started == "" && len(p.Argv) > 0 {
		started = p.Argv[0]
	}
	return strings.Contains(strings.ToLower(p.Name), "claude") || strings.Contains(strings.ToLower(filepath.Base(started)), "claude")
}

func (n *Node) paneForegroundProcesses(ctx context.Context, pane string) ([]herdr.Process, pidNSState, string, error) {
	h, ref, err := n.paneHost(pane)
	if err != nil {
		return nil, pidNSUnknown, "", err
	}
	fp, ok := h.(paneForegroundProcesser)
	if !ok {
		return nil, pidNSUnknown, "", host.ErrUnsupported
	}
	return fp.PaneForegroundProcesses(ctx, ref)
}

// paneFromMetadata looks up a pane belonging to session id across cached terminal layouts, pane bindings,
// and persisted state when n.agents[id] has not mapped it yet.
func (n *Node) paneFromMetadata(id string) string {
	if !validID(id) {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, layout := range n.layouts {
		for _, p := range layout.panes {
			if p.PaneID != "" && (p.SessionID() == id || p.Tokens[personaTabToken] == id || n.panes[p.PaneID] == id) {
				return p.PaneID
			}
		}
	}
	for pane, sid := range n.panes {
		if sid == id && pane != "" {
			return pane
		}
	}
	if n.state != nil {
		if st, ok := n.state.get(id); ok && st.Pane != "" {
			for _, layout := range n.layouts {
				for _, p := range layout.panes {
					if p.PaneID == st.Pane {
						return st.Pane
					}
				}
			}
		}
	}
	return ""
}

func (n *Node) procDescendants(ctx context.Context, roots []int) []int {
	if len(roots) == 0 || listProcessTable == nil {
		return nil
	}
	table, err := listProcessTable(ctx)
	if err != nil || len(table) == 0 {
		return nil
	}
	children := make(map[int][]int, len(table))
	for pid, pr := range table {
		if pr.ppid > 0 && pr.ppid != pid {
			children[pr.ppid] = append(children[pr.ppid], pid)
		}
	}
	seen := make(map[int]bool, len(roots))
	queue := make([]int, 0, len(roots))
	for _, r := range roots {
		if r > 0 && !seen[r] {
			seen[r] = true
			queue = append(queue, r)
		}
	}
	var out []int
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, kid := range children[cur] {
			if kid > 0 && !seen[kid] {
				seen[kid] = true
				out = append(out, kid)
				queue = append(queue, kid)
			}
		}
	}
	return out
}

func (n *Node) liveClaudeProcessInfo(ctx context.Context, id string) liveClaudeProc {
	if pid, start := n.agentProcess(id); pid > 0 {
		return liveClaudeProc{pid: pid, start: start}
	}
	if ctx == nil {
		return liveClaudeProc{}
	}
	pane, paneLive := "", false
	if a, ok := n.agent(id); ok && a.PaneID != "" {
		pane, paneLive = a.PaneID, true
	} else if p := n.paneFromMetadata(id); p != "" {
		pane = p
	} else if p, err := n.paneFor(ctx, id); err == nil {
		pane = p
	}
	transcriptPath := n.transcriptPath(id)
	nsState := pidNSUnknown
	var herdrNS string
	var rawCandidate herdr.Process
	var rawExact bool
	if pane != "" {
		var hostPIDs []int
		rawByHost := map[int]herdr.Process{}
		if rawProcs, state, ns, err := n.paneForegroundProcesses(ctx, pane); err == nil {
			nsState, herdrNS = state, ns
			for _, rp := range rawProcs {
				if rp.PID <= 0 {
					continue
				}
				if rawHerdrProcessIsClaude(rp) && !argsHasPrintFlag(rp.Argv) {
					argID := argvSessionID(rp.Argv)
					if argID == "" || argID == id {
						// Only inspect host sessions/<pid>.json when herdr is confirmed in this node's PID namespace.
						contradicts := false
						if state == pidNSSame {
							if c, ok := n.liveClaudeForPID(rp.PID); ok && c.SessionID != id {
								contradicts = true
							}
						}
						if !contradicts {
							if argID == id && !rawExact {
								rawCandidate, rawExact = rp, true
							} else if rawCandidate.PID == 0 {
								rawCandidate = rp
							}
						}
					}
				}
				switch state {
				case pidNSForeign:
					if hp := translateNSPID(rp.PID, ns); hp > 0 {
						hostPIDs = append(hostPIDs, hp)
						rawByHost[hp] = rp
					}
				case pidNSSame:
					if processAlive(rp.PID, "") {
						hostPIDs = append(hostPIDs, rp.PID)
						rawByHost[rp.PID] = rp
					}
				case pidNSUnknown:
					// Unknown PID namespace (for example a sibling container): never look herdr's PID up
					// in this machine's process table as if it were a host PID.
				}
			}
		} else if pids, err := n.paneProcesses(ctx, pane); err == nil {
			hostPIDs = pids
		}
		if desc := n.procDescendants(ctx, hostPIDs); len(desc) > 0 {
			hostPIDs = append(hostPIDs, desc...)
		}
		// Pass 1: exact session match (verified sessions/<pid>.json, --session-id/--resume argv, or open transcript fd).
		for _, p := range hostPIDs {
			if p <= 0 || !processAlive(p, "") {
				continue
			}
			if c, ok := n.liveClaudeForPID(p); ok {
				if c.SessionID == id {
					rp := rawByHost[p]
					return liveClaudeProc{pid: p, start: procStartMark(p), pane: pane, panePID: rp.PID, argv: rp.Argv}
				}
				continue
			}
			if argv, err := processArgv(p); err == nil && isClaudeCmd(argv) && !argsHasPrintFlag(argv) {
				if argID := argvSessionID(argv); argID == id {
					rp := rawByHost[p]
					return liveClaudeProc{pid: p, start: procStartMark(p), pane: pane, panePID: rp.PID, argv: argv}
				} else if argID != "" {
					continue
				}
				if transcriptPath != "" && procHasOpenFile(p, transcriptPath) {
					rp := rawByHost[p]
					return liveClaudeProc{pid: p, start: procStartMark(p), pane: pane, panePID: rp.PID, argv: argv}
				}
			}
		}
		// Pass 2: live Claude running in this session's pane without contradicting session id.
		for _, p := range hostPIDs {
			if p > 0 && n.claudePIDMatchesSession(p, id) {
				rp := rawByHost[p]
				return liveClaudeProc{pid: p, start: procStartMark(p), pane: pane, panePID: rp.PID, argv: rp.Argv}
			}
		}
	}
	// Pass 3: machine-wide live Claude scan matching session id by verified sessions/<pid>.json, --session-id/--resume, or open transcript fd.
	if found := n.findLiveClaudeBySessionID(id, pane, herdrNS); found.known() {
		return found
	}
	// Pass 4: host-invisible foreign PID namespace fallback when herdr itself confirmed a live Claude process in the pane.
	// When the PID namespace is unknown, require herdr's own argv to name id so an unverified process is never adopted.
	if rawCandidate.PID > 0 && pane != "" && nsState != pidNSSame && (rawExact || (paneLive && nsState == pidNSForeign)) {
		return liveClaudeProc{pane: pane, panePID: rawCandidate.PID, argv: rawCandidate.Argv}
	}
	return liveClaudeProc{}
}

// findLiveClaudeBySessionID scans this user's live processes for a Claude Code process matching session id
// via start-time-verified sessions/<pid>.json (including container inner NSpid via liveClaudeForPID),
// --session-id / --resume argv, or an open transcript fd.
func (n *Node) findLiveClaudeBySessionID(id, wantPane, wantNS string) liveClaudeProc {
	if !validID(id) || listUserProcessArgv == nil {
		return liveClaudeProc{}
	}
	procs, _, ok := listUserProcessArgv(true)
	if !ok || len(procs) == 0 {
		return liveClaudeProc{}
	}
	transcriptPath := n.transcriptPath(id)
	type candidate struct {
		pid  int
		argv []string
		rank int // lower is stronger: 0 verified session file, 1 argv flag, 2 open fd
	}
	var matches []candidate
	for pid, argv := range procs {
		if pid <= 0 || !isClaudeCmd(argv) || argsHasPrintFlag(argv) || !processAlive(pid, "") {
			continue
		}
		if c, verified := n.liveClaudeForPID(pid); verified {
			if c.SessionID == id && c.Kind != "bg" {
				matches = append(matches, candidate{pid: pid, argv: argv, rank: 0})
			}
			continue // start-time-verified sessions/<pid>.json is authoritative (e.g. after /clear)
		}
		if argID := argvSessionID(argv); argID != "" {
			if argID == id {
				matches = append(matches, candidate{pid: pid, argv: argv, rank: 1})
			}
			continue
		}
		if transcriptPath != "" && procHasOpenFile(pid, transcriptPath) {
			matches = append(matches, candidate{pid: pid, argv: argv, rank: 2})
		}
	}
	if len(matches) == 0 {
		return liveClaudeProc{}
	}
	// Label a matched process with the pane its own environment actually names (never blindly wantPane).
	matchedPane := func(pid int) string {
		if paneEnvOfPID == nil {
			return ""
		}
		refs := n.enginePaneRefs(paneEnvOfPID(pid))
		if len(refs) == 0 {
			return ""
		}
		if wantPane != "" && slices.Contains(refs, wantPane) {
			return wantPane
		}
		return refs[0]
	}
	build := func(m candidate) liveClaudeProc {
		return liveClaudeProc{pid: m.pid, start: procStartMark(m.pid), pane: matchedPane(m.pid), argv: m.argv}
	}
	if len(matches) == 1 {
		return build(matches[0])
	}
	// Disambiguate multiple matches by strongest signal, target pane env, or target PID namespace.
	bestRank := matches[0].rank
	for _, m := range matches[1:] {
		if m.rank < bestRank {
			bestRank = m.rank
		}
	}
	filtered := make([]candidate, 0, len(matches))
	for _, m := range matches {
		if m.rank == bestRank {
			filtered = append(filtered, m)
		}
	}
	if len(filtered) == 1 {
		return build(filtered[0])
	}
	if wantPane != "" && paneEnvOfPID != nil {
		var inPane []candidate
		for _, m := range filtered {
			if slices.Contains(n.enginePaneRefs(paneEnvOfPID(m.pid)), wantPane) {
				inPane = append(inPane, m)
			}
		}
		if len(inPane) == 1 {
			return build(inPane[0])
		}
	}
	if wantNS != "" {
		var inNS []candidate
		for _, m := range filtered {
			if procPIDNSOf(m.pid) == wantNS {
				inNS = append(inNS, m)
			}
		}
		if len(inNS) == 1 {
			return build(inNS[0])
		}
	}
	return liveClaudeProc{}
}

// claudePIDMatchesSession reports whether pid is a live Claude Code process that does not belong to another session.
func (n *Node) claudePIDMatchesSession(pid int, id string) bool {
	if pid <= 0 || !processAlive(pid, "") {
		return false
	}
	if c, verified := n.liveClaudeForPID(pid); verified {
		return c.SessionID == id
	}
	argv, err := processArgv(pid)
	if err != nil || !isClaudeCmd(argv) || argsHasPrintFlag(argv) {
		return false
	}
	if argID := argvSessionID(argv); argID != "" {
		return argID == id
	}
	return true
}

// paneProcessStopped reports whether session id's recorded terminal pane no longer hosts a live Claude Code
// process (for example a stale herdr pane left in status "unknown" after Claude exited back to its shell,
// or a pane the host reports gone/finished). Live panes in idle/working/blocked/done states return false so
// modes_process_unknown and modes_no_composer still apply to unmapped live processes.
func (n *Node) paneProcessStopped(ctx context.Context, id, pane string) bool {
	if pane == "" {
		return true
	}
	a, live := n.agent(id)
	if live {
		switch a.AgentStatus {
		case proto.StatusUnknown, proto.StatusOffline, proto.StatusInterrupted:
		default:
			return false
		}
	}
	if n.liveClaudeProcessInfo(ctx, id).known() {
		return false
	}
	h, ref, err := n.paneHost(pane)
	if err != nil {
		return true
	}
	f, ok := h.(host.ForegroundNamer)
	if !ok {
		return false
	}
	names, err := f.PaneForeground(ctx, ref)
	if err != nil {
		return herdr.IsPaneNotFound(err) || errors.Is(err, host.ErrNotRunning) || errors.Is(err, errTerminalFinished)
	}
	if !live {
		return len(names) > 0 && allShells(names)
	}
	if len(names) == 0 || !allShells(names) {
		return false
	}
	text, readErr := n.readPane(ctx, pane, "visible", 60)
	if readErr != nil {
		return herdr.IsPaneNotFound(readErr) || errors.Is(readErr, host.ErrNotRunning) || errors.Is(readErr, errTerminalFinished)
	}
	return !tuiComposerVisible(text) && screen.ParseDialog(text) == nil && !screen.Choosing(text)
}

// restartGone says why session id's waiting restart no longer belongs to a running agent, "" while it does: the claude
// process it was picked for has exited, or the hooks report the session in another process (a resume) since. code is
// the same as a ModeRestartReason….
func (n *Node) restartGone(id string) (why, code string) {
	pid, start, pane, panePID := n.switches().restartTarget(id)
	if pid <= 0 {
		if pane == "" || panePID <= 0 {
			return "it was not picked for a known claude process", proto.ModeRestartReasonProcessUnknown
		}
		if a, ok := n.agent(id); !ok || a.PaneID != pane {
			return fmt.Sprintf("claude %d in %s, the process it was picked for, has exited", panePID, pane), proto.ModeRestartReasonProcessExited
		}
		if hp, hs := n.hooks.Process(id); hp > 0 && processAlive(hp, hs) {
			return fmt.Sprintf("the session runs in claude %d now, not in pane %s pid %d it was picked for", hp, pane, panePID), proto.ModeRestartReasonProcessReplaced
		}
		return "", ""
	}
	if !processAlive(pid, start) {
		return fmt.Sprintf("claude %d, the process it was picked for, has exited", pid), proto.ModeRestartReasonProcessExited
	}
	if hp, hs := n.hooks.Process(id); hp > 0 && (hp != pid || hs != "" && start != "" && hs != start) {
		return fmt.Sprintf("the session runs in claude %d now, not in claude %d it was picked for", hp, pid), proto.ModeRestartReasonProcessReplaced
	}
	return "", ""
}

// restartGoneCtx checks restartGone and, for a host-invisible foreign-namespace process tracked by pane+panePID,
// confirms through the terminal host that panePID is still running in pane.
func (n *Node) restartGoneCtx(ctx context.Context, id string) (why, code string) {
	if why, code := n.restartGone(id); why != "" {
		return why, code
	}
	pid, _, pane, panePID := n.switches().restartTarget(id)
	if pid > 0 || pane == "" || panePID <= 0 {
		return "", ""
	}
	procs, _, _, err := n.paneForegroundProcesses(ctx, pane)
	if err != nil {
		if herdr.IsPaneNotFound(err) || errors.Is(err, host.ErrNotRunning) || errors.Is(err, errTerminalFinished) {
			return fmt.Sprintf("claude %d in %s, the process it was picked for, has exited", panePID, pane), proto.ModeRestartReasonProcessExited
		}
		return "", ""
	}
	for _, p := range procs {
		if p.PID == panePID && rawHerdrProcessIsClaude(p) {
			return "", ""
		}
	}
	return fmt.Sprintf("claude %d in %s, the process it was picked for, has exited", panePID, pane), proto.ModeRestartReasonProcessExited
}

// dropGoneRestart drops session id's waiting restart when its process is gone (restartGone), and says whether it did.
// One being carried out is left alone: quitting that process is the restart's own first step (runModeRestart checks
// before it).
func (n *Node) dropGoneRestart(id string) bool {
	if n.switches().restartApplying(id) {
		return false
	}
	why, code := n.restartGone(id)
	if why == "" {
		return false
	}
	mode := n.switches().restartMode(id)
	n.switches().setRestart(id, "", time.Time{}, 0, "")
	n.reportModeRestart(id, mode, proto.ModeRestartDropped, code)
	n.logf("session %s: waiting restart in another permission mode dropped: %s", id, why)
	return true
}

// modeRestartRow marks a row whose agent waits for a restart in Allow All, and starts it once the row is idle.
func (n *Node) modeRestartRow(s *proto.Session) {
	mode := n.switches().restartMode(s.SessionID)
	if mode == "" {
		return
	}
	if s.PermissionMode == mode && s.BypassAvailable {
		n.switches().setRestart(s.SessionID, "", time.Time{}, 0, "") // in it already (set at the computer)
		n.reportModeRestart(s.SessionID, mode, proto.ModeRestartDone, proto.ModeRestartReasonAlreadyIn)
		return
	}
	if n.dropGoneRestart(s.SessionID) { // the claude it was picked for is gone (#10296)
		go n.notifySessions()
		return
	}
	s.BypassPending = mode == proto.ModeBypass
	if s.PaneID != "" && !s.Starting && (s.Status == proto.StatusIdle || s.Status == proto.StatusDone) {
		go n.tryModeRestart(s.SessionID)
	}
}

// tryModeRestart tries session id's queued restart, when one is due (takeRestart), and settles it.
func (n *Node) tryModeRestart(id string) {
	if mode := n.switches().expireRestart(id, time.Now()); mode != "" {
		why := fmt.Sprintf("picked over %v ago", modeRestartMaxAge)
		n.logf("session %s: restart in permission mode %s dropped: %s", id, mode, why)
		n.reportModeRestart(id, mode, proto.ModeRestartDropped, proto.ModeRestartReasonExpired)
		n.notifySessions()
		return
	}
	mode := n.switches().takeRestart(id, time.Now())
	if mode == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), switchProbeWait)
	defer cancel()
	err := n.runModeRestart(ctx, id, mode)
	if !n.switches().settleRestart(id, mode, err, time.Now()) {
		return
	}
	var gone restartGoneError
	switch {
	case err == nil:
		n.logf("session %s: restarted in permission mode %s", id, mode)
		n.reportModeRestart(id, mode, proto.ModeRestartDone, "")
	case errors.Is(err, errRestartLater):
	case errors.As(err, &gone):
		n.logf("session %s: restart in permission mode %s dropped: %v", id, mode, err)
		n.reportModeRestart(id, mode, proto.ModeRestartDropped, gone.code)
	default:
		n.logf("session %s: restart in permission mode %s dropped: %v", id, mode, err)
		n.reportModeRestart(id, mode, proto.ModeRestartFailed, restartFailure(err))
	}
	n.notifySessions()
}

// runModeRestart restarts session id in mode when its turn is over, holding the input as a message does.
func (n *Node) runModeRestart(ctx context.Context, id, mode string) error {
	unlock, err := n.inputTurn(ctx, id)
	if err != nil {
		return errRestartLater
	}
	defer unlock()
	if n.switches().restartMode(id) != mode {
		return nil // dropped while it waited for the input
	}
	if why, code := n.restartGoneCtx(ctx, id); why != "" {
		return restartGoneError{why, code} // the claude it was picked for is gone: a later one is never restarted by it (#10296)
	}
	if why := n.switchBusy(ctx, id); why != "" {
		return errRestartLater
	}
	pane, err := n.paneFor(ctx, id)
	if err != nil {
		return err
	}
	if err := n.checkPaneFor(ctx, pane, "claude", sendOpts{}); err != nil {
		return errRestartLater // a draft or a dialog: nothing typed over it
	}
	return n.restartInMode(ctx, id, mode)
}

// restartInMode quits session id's agent and resumes it in the same terminal, on its own launcher and model, in mode.
// A start that does not come up is followed by one in the mode it had, as a failed launcher switch comes back.
func (n *Node) restartInMode(ctx context.Context, id, mode string) error {
	defer n.markSwitching(id)()
	a, h, ref, err := n.switchSession(ctx, id, false)
	if err != nil {
		return err
	}
	own, known := n.ownLauncher(id)
	cwd := n.switchCwd(id, a)
	if !known || cwd == "" {
		return switchUnsupported("Persona cannot tell the launcher or the folder to resume it with")
	}
	prev, had := n.state.get(id)
	r := n.resumeWith(id, sendOpts{})
	execution := n.ranExecution(id, prev)
	// The last look before the first Ctrl+C.
	if why := n.switchBusy(ctx, id); why != "" {
		return errRestartLater
	}
	// The Allow All restart resumes the same profile after quitting this process. Run the same
	// pre-start sign-in gate here, before the quit, so an authoritative signed-out profile leaves
	// the running session untouched instead of destroying it and then refusing the resume.
	if err := n.claudeStartSignInRefusal(ctx, own, execution); err != nil {
		return err
	}
	row := proto.Session{SessionID: id, Cwd: cwd, Launcher: own, Agent: "claude", Status: proto.StatusIdle, Starting: true,
		StartedByPersona: had, UpdatedAt: time.Now().UTC(), WorkspaceID: a.WorkspaceID, PermissionMode: r.mode, BypassPending: true}
	if !n.switches().begin(id, row) {
		return switchUnderWay()
	}
	defer func() {
		if serving := n.switches().end(id); serving != nil && serving != n {
			serving.notifySessions()
		}
		n.notifySessions()
	}()
	// From the first Ctrl+C on, on its own clock: the agent is never left half restarted.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), switchBudget)
	defer cancel()
	n.logf("session %s: restarting in %s on launcher %s in %s", id, mode, own, a.PaneID)
	if quit, err := n.quitAgent(wctx, id, a.PaneID); err != nil || !quit {
		return refusal(proto.CodeSwitchNotStopped, fmt.Sprintf("the agent did not quit (%v); it runs on as before", err), nil)
	}
	shells, dir, err := n.shellAfterQuit(wctx, id, "claude", a, h, ref)
	if err != nil {
		return refusal(proto.CodeSwitchFailedStopped, fmt.Sprintf("the agent quit, but its terminal did not come back to a shell prompt: %v", err), nil)
	}
	start := func(mode string, shells []string, dir string) error {
		sctx, cancel := switchStartCtx(wctx, a, h, ref, shells, dir, cwd)
		defer cancel()
		_, err := n.start(sctx, cwd, own, "", id, a.WorkspaceID, mode, r.effort, "", "", "claude", execution)
		return err
	}
	startErr := start(mode, shells, dir)
	if startErr == nil {
		n.noteModes(id, mode, "")
		return nil
	}
	n.logf("session %s: the agent did not come up in %s: %v", id, mode, startErr)
	n.state.restoreLaunch(id, prev, had, own)
	if shells, dir, err = n.clearPane(wctx, id, a, h, ref); err == nil {
		err = start(r.mode, shells, dir)
		n.state.restoreLaunch(id, prev, had, own)
	}
	if err != nil {
		return refusal(proto.CodeSwitchFailedStopped, fmt.Sprintf("the agent did not come up in %s (%v), nor again as before (%v); it has stopped", mode, startErr, err), nil)
	}
	return refusal(proto.CodeSwitchFailed, fmt.Sprintf("the agent did not come up in %s (%v); it runs as before", mode, startErr), nil)
}

// modesAnswer is session.modes' answer once it took a pick (#10297): applied "restart" when a restart into it
// waits for the turn to end, "resume" when recorded on a stopped session for its next Resume, "now" otherwise.
func (n *Node) modesAnswer(id, mode, applied string) map[string]any {
	out := map[string]any{"ok": true}
	if applied != "" {
		out["applied"] = applied
		return out
	}
	if mode == "" {
		return out
	}
	out["applied"] = "now"
	if n.switches().restartMode(id) == mode {
		out["applied"] = "restart"
	}
	return out
}

// restartFailure is the ModeRestartReason… of a restart that did not work, "" for one the node cannot name.
func restartFailure(err error) string {
	var re *rpc.Error
	if !errors.As(err, &re) {
		return ""
	}
	switch re.Code {
	case proto.CodeSwitchNotStopped:
		return proto.ModeRestartReasonNotStopped
	case proto.CodeSwitchFailed:
		return proto.ModeRestartReasonStartFailed
	case proto.CodeSwitchFailedStopped:
		return proto.ModeRestartReasonStopped
	case proto.CodeClaudeNotLoggedIn:
		// The synchronous pick gate normally answers this before the restart is queued; this covers the narrow race
		// where the probe failed open at pick time or the profile signed out while the restart waited for the turn.
		return proto.ModeRestartReasonClaudeNotLoggedIn
	}
	return ""
}
