// Package rexhost adapts Rex, a multiplexing terminal, to the node's host.Host contract
// (docs/integrations/engines.md "Rex").
//
//persona:layer application
package rexhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/extensions/engines-extra/rexcli"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// PaneEnv is the environment variable Rex sets in every terminal block's processes: the block's full ID ("block:<uuid>").
const PaneEnv = "REX_BLOCK"

// Open creates a fresh Rex host with its own CLI client.
func Open(logf func(string, ...any)) *Host {
	client := rexcli.New()
	client.SetLog(logf)
	return New(client)
}

// Host is Rex driven through its `rex` command line and control API. A pane is a terminal block
// (`com.superlogical.terminal`), its id the block's full ID ("block:<uuid>" — what Rex puts in the block's processes as
// REX_BLOCK). Spaces are Rex sessions and slots their windows (tabs).
//
// Listing, colored reads, typing, keys, prompts, process → session, events, starting, splitting, renaming and closing.
// No live terminal stream and no native worktrees (Persona falls back to git). Rex exposes OSC 7501 reports through
// `block call program_status`. Panes without a usable report fall back to foreground detection and the node's existing
// session, transcript and hook checks.
type Host struct {
	c *rexcli.Client

	mu         sync.Mutex
	gen        uint64    // bumped by remember so an older in-flight look cannot overwrite newer mappings or cache a stale view
	failedAt   time.Time // when the last look failed (failErr), for Agents right after a failed Snapshot
	failErr    error
	view       *rexView // the last look (immutable once published), reused for a moment (rexViewReuse) and for resolving session ids
	viewAt     time.Time
	remembered map[string]string // newly created window/block -> session mappings, guarded by mu
}

var (
	_ host.Host            = (*Host)(nil)
	_ host.Watcher         = (*Host)(nil)
	_ host.Launcher        = (*Host)(nil)
	_ host.Organizer       = (*Host)(nil)
	_ host.SlotCloser      = (*Host)(nil)
	_ host.Splitter        = (*Host)(nil)
	_ host.ForegroundNamer = (*Host)(nil)
)

// New creates a Rex host backed by c.
func New(c *rexcli.Client) *Host { return &Host{c: c} }

// Probe reports Rex's availability and version for node.info: available when its binary is there and its server answers
// (`server.status` with --autostart=false); the version is the binary's, also while Rex is not running.
func Probe(ctx context.Context) (available bool, version string) {
	return probe(ctx, rexcli.New())
}

func probe(ctx context.Context, c *rexcli.Client) (available bool, version string) {
	if c == nil || c.Bin() == "" {
		return false, ""
	}
	version = c.Version(ctx)
	return c.Status(ctx) == nil, version
}

const (
	// rexViewReuse: Agents right after a Snapshot, and session lookups, reuse the last look this long.
	rexViewReuse = 500 * time.Millisecond
	// rexProcsParallel: how many `rex block call` requests a look runs concurrently.
	rexProcsParallel = 4
)

// readRexProcArgv reads a process's full argv when Rex reports only argv0 ("node"/"bun") for a wrapper process;
// tests replace it for deterministic unit tests.
var readRexProcArgv = rexProcArgv

func rexProcArgv(pid int) []string {
	if pid <= 0 {
		return nil
	}
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil || len(b) == 0 {
			return nil
		}
		var out []string
		for _, part := range strings.Split(string(b), "\x00") {
			if part != "" {
				out = append(out, part)
			}
		}
		return out
	case "windows":
		return nil
	default:
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "ps", "-ww", "-p", strconv.Itoa(pid), "-o", "args=").Output()
		if err != nil {
			return nil
		}
		return strings.Fields(string(out))
	}
}

func (h *Host) Kind() string    { return host.Rex }
func (h *Host) PaneEnv() string { return PaneEnv }

func (h *Host) Version(ctx context.Context) string { return h.c.Version(ctx) }

// rexErr marks Rex not installed or not running as host.ErrNotRunning: it then has no blocks.
func rexErr(err error) error {
	if errors.Is(err, rexcli.ErrNotRunning) || errors.Is(err, rexcli.ErrNotInstalled) {
		return host.Mark(err, host.ErrNotRunning)
	}
	return err
}

// rexInputErr marks the input refusals that typed nothing (host.ErrNotDelivered): Rex gone, or the block gone.
func rexInputErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, rexcli.ErrNotFound):
		return host.Mark(err, host.ErrNotDelivered)
	case errors.Is(err, rexcli.ErrNotRunning), errors.Is(err, rexcli.ErrNotInstalled):
		return host.Mark(rexErr(err), host.ErrNotDelivered)
	}
	return err
}

// rexView is one snapshot of Rex: every session's layout and terminal agent rows.
type rexView struct {
	layout *host.Layout
	// session maps each window id and block id to its owning session id.
	session map[string]string
	// views keeps each session's SessionView by session id.
	views map[string]*rexcli.SessionView
}

// look lists all sessions, reads each session's view, and inspects its terminal blocks.
func (h *Host) look(ctx context.Context, fresh bool) (*rexView, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.failErr != nil && time.Since(h.failedAt) < time.Second {
		err := h.failErr
		h.mu.Unlock()
		return nil, err
	}
	if !fresh && h.view != nil && !h.viewAt.IsZero() && time.Since(h.viewAt) < rexViewReuse {
		v := h.view
		h.mu.Unlock()
		return v, nil
	}
	gen := h.gen
	h.mu.Unlock()

	refs, err := h.c.Sessions(ctx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		err = rexErr(err)
		h.mu.Lock()
		if h.gen == gen {
			h.failedAt, h.failErr = time.Now(), err
		}
		h.mu.Unlock()
		return nil, err
	}
	var views []*rexcli.SessionView
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ref.SessionID() == "" {
			continue
		}
		sv, err := h.c.SessionView(ctx, ref.SessionID())
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, rexcli.ErrNotFound) {
				continue // session closed meanwhile
			}
			if errors.Is(err, rexcli.ErrNotRunning) || errors.Is(err, rexcli.ErrNotInstalled) {
				err = rexErr(err)
				h.mu.Lock()
				if h.gen == gen {
					h.failedAt, h.failErr = time.Now(), err
				}
				h.mu.Unlock()
				return nil, err
			}
			continue
		}
		if sv.Label() == "" {
			sv.SetLabel(ref.Label())
		}
		views = append(views, sv)
	}
	v, err := h.build(ctx, views)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	if err := ctx.Err(); err != nil {
		h.mu.Unlock()
		return nil, err
	}
	if h.gen == gen {
		h.failErr = nil
		h.view, h.viewAt = v, time.Now()
		h.remembered = nil
	} else if h.view == nil {
		h.view = v
	}
	h.mu.Unlock()
	return v, nil
}

func (h *Host) build(ctx context.Context, views []*rexcli.SessionView) (*rexView, error) {
	v := &rexView{
		layout:  &host.Layout{},
		session: map[string]string{},
		views:   map[string]*rexcli.SessionView{},
	}
	type place struct {
		s *rexcli.SessionView
		w rexcli.Window
		b rexcli.Block
	}
	var blocks []place
	seenBlock := map[string]bool{}
	for _, sv := range views {
		if sv == nil || sv.SessionID() == "" {
			continue
		}
		if _, dup := v.views[sv.SessionID()]; dup {
			continue
		}
		v.views[sv.SessionID()] = sv
		spaceLabel := sv.Label()
		if spaceLabel == "" {
			spaceLabel = sv.SessionID()
		}
		v.layout.Spaces = append(v.layout.Spaces, host.Space{
			ID:     sv.SessionID(),
			Label:  spaceLabel,
			Number: len(v.layout.Spaces) + 1,
		})
		for j, w := range sv.Windows() {
			v.session[w.WindowID()] = sv.SessionID()
			num := j + 1
			wLabel := w.Label()
			if wLabel == "" {
				wLabel = strconv.Itoa(num)
			}
			v.layout.Slots = append(v.layout.Slots, host.Slot{
				ID:      w.WindowID(),
				SpaceID: sv.SessionID(),
				Label:   wLabel,
				Number:  num,
			})
			for _, layer := range w.Layers() {
				for _, b := range layer.Blocks() {
					if b.BlockID() == "" || seenBlock[b.BlockID()] {
						continue
					}
					seenBlock[b.BlockID()] = true
					v.session[b.BlockID()] = sv.SessionID()
					if b.Terminal() {
						blocks = append(blocks, place{s: sv, w: w, b: b})
					}
				}
			}
		}
	}

	panes := make([]host.Agent, len(blocks))
	var (
		wg  sync.WaitGroup
		sem = make(chan struct{}, rexProcsParallel)
	)
loop:
	for i, p := range blocks {
		select {
		case <-ctx.Done():
			break loop
		case sem <- struct{}{}:
		}
		if ctx.Err() != nil {
			<-sem
			break
		}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			sid, bid := p.s.SessionID(), p.b.BlockID()
			pr, err := h.c.Process(ctx, sid, bid)
			if err != nil {
				pr = nil
			}
			if ctx.Err() != nil {
				return
			}
			panes[i] = h.readAgent(ctx, sid, p.w.WindowID(), bid, p.b.Label(), pr)
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	v.layout.Panes = panes
	for _, a := range panes {
		if a.Agent != "" {
			v.layout.Agents = append(v.layout.Agents, a)
		}
	}
	host.FillSpaceDirectories(v.layout.Spaces, v.layout.Panes)
	return v, nil
}

// rexCwd picks the best working directory reported for a block: foreground's cwd, else the nearest ancestor with a cwd.
func rexCwd(p *rexcli.Process) string {
	if p == nil {
		return ""
	}
	if p.Foreground() != nil && p.Foreground().Cwd() != "" {
		return p.Foreground().Cwd()
	}
	for _, anc := range p.Ancestors() {
		if anc.Cwd() != "" {
			return anc.Cwd()
		}
	}
	if p.Child() != nil && p.Child().Cwd() != "" {
		return p.Child().Cwd()
	}
	return ""
}

// rexShellOrHerdr reports whether the foreground process is a shell or classic herdr's client.
func rexShellOrHerdr(fg *rexcli.Proc) bool {
	if fg == nil {
		return true
	}
	return host.ShellProgram(fg.Name()) || host.ShellProgram(fg.Argv0()) ||
		fg.Name() == "herdr" || filepath.Base(fg.Argv0()) == "herdr" || filepath.Base(fg.Path()) == "herdr"
}

// rexAgentKind identifies the agent running in front of a Rex block (claude, codex, traex), "" when none.
func rexAgentKind(fg *rexcli.Proc) string {
	if fg == nil || rexShellOrHerdr(fg) {
		return ""
	}
	for _, cand := range []string{fg.Argv0(), fg.Path(), fg.Name()} {
		if cand == "" {
			continue
		}
		if k := host.AgentOfCmd([]string{cand}); k != "" {
			return k
		}
	}
	for _, cand := range []string{fg.Argv0(), fg.Path(), fg.Name()} {
		if cand == "" {
			continue
		}
		switch host.ProgName(cand) {
		case "node", "bun":
			if fg.Pid() > 0 {
				if k := host.AgentOfCmd(readRexProcArgv(fg.Pid())); k != "" {
					return k
				}
			}
			return ""
		}
	}
	return ""
}

// readAgent builds a host.Agent row for one Rex terminal block.
func (h *Host) readAgent(ctx context.Context, sessionID, windowID, blockID, fallbackTitle string, p *rexcli.Process) host.Agent {
	rawTitle, err := h.c.Title(ctx, sessionID, blockID)
	if err != nil || rawTitle == "" {
		rawTitle = fallbackTitle
	}
	cwd := rexCwd(p)
	a := host.Agent{
		Cwd:         cwd,
		PaneID:      host.PaneRef{Kind: host.Rex, ID: blockID}.String(),
		WorkspaceID: sessionID,
		TabID:       windowID,
		Title:       host.StripSpinner(rawTitle),
		RawTitle:    rawTitle,
	}
	if ctx.Err() != nil || p == nil || p.Foreground() == nil {
		return a
	}
	fg := p.Foreground()
	a.ForegroundCwd = fg.Cwd()
	if rexShellOrHerdr(fg) {
		return a
	}
	if k := rexAgentKind(fg); k != "" {
		a.Agent, a.AgentStatus = k, proto.StatusUnknown
	}
	if ctx.Err() != nil {
		return a
	}
	h.applyProgramStatus(ctx, sessionID, blockID, fg, &a)
	return a
}

// sessionOf returns the session ID owning a window or block ID, refreshing the view once if unknown.
func (h *Host) sessionOf(ctx context.Context, id string) (string, error) {
	h.mu.Lock()
	if sid := h.remembered[id]; sid != "" {
		h.mu.Unlock()
		return sid, nil
	}
	if h.view != nil {
		if sid := h.view.session[id]; sid != "" {
			h.mu.Unlock()
			return sid, nil
		}
	}
	h.mu.Unlock()
	v, err := h.look(ctx, true)
	if err != nil {
		return "", err
	}
	if sid := v.session[id]; sid != "" {
		return sid, nil
	}
	h.mu.Lock()
	sid := h.remembered[id]
	h.mu.Unlock()
	if sid != "" {
		return sid, nil
	}
	return "", host.Mark(fmt.Errorf("rex: no session for %s", id), rexcli.ErrNotFound)
}

// retrySession refreshes the layout once after a session-scoped call returned ErrNotFound and returns the updated
// session ID for id when it differs from tried. Context cancellation and Rex-not-running errors are returned so
// Close/CloseSlot do not misclassify them as an already-closed target.
func (h *Host) retrySession(ctx context.Context, id, tried string) (string, bool, error) {
	v, err := h.look(ctx, true)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", false, ctxErr
		}
		if errors.Is(err, host.ErrNotRunning) {
			return "", false, err
		}
		return "", false, nil
	}
	if sid := v.session[id]; sid != "" && sid != tried {
		return sid, true, nil
	}
	h.mu.Lock()
	sid := h.remembered[id]
	h.mu.Unlock()
	if sid != "" && sid != tried {
		return sid, true, nil
	}
	return "", false, nil
}

// doWithSession runs a session-scoped Rex call using the cached session ID for id, refreshing and retrying once if
// Rex returns ErrNotFound and the refreshed layout places id in a different session.
func doWithSession[T any](ctx context.Context, h *Host, id string, call func(sid string) (T, error)) (T, string, error) {
	sid, err := h.sessionOf(ctx, id)
	if err != nil {
		var zero T
		return zero, "", err
	}
	out, err := call(sid)
	if !errors.Is(err, rexcli.ErrNotFound) {
		return out, sid, err
	}
	sid2, ok, lookErr := h.retrySession(ctx, id, sid)
	if lookErr != nil {
		var zero T
		return zero, sid, lookErr
	}
	if !ok {
		return out, sid, err
	}
	out, err = call(sid2)
	return out, sid2, err
}

func (h *Host) Snapshot(ctx context.Context) (*host.Layout, error) {
	v, err := h.look(ctx, true)
	if err != nil {
		return nil, err
	}
	return v.layout, nil
}

func (h *Host) Spaces(ctx context.Context) ([]host.Space, error) {
	v, err := h.look(ctx, true)
	if err != nil {
		return nil, err
	}
	return v.layout.Spaces, nil
}

func (h *Host) Agents(ctx context.Context) ([]host.Agent, error) {
	v, err := h.look(ctx, false)
	if err != nil {
		return nil, err
	}
	return v.layout.Agents, nil
}

// Agent reads one block's current process and title afresh.
func (h *Host) Agent(ctx context.Context, pane host.PaneRef) (*host.Agent, error) {
	v, err := h.look(ctx, false)
	if err != nil {
		return nil, err
	}
	find := func(v *rexView) (host.Agent, bool) {
		target := pane.String()
		for _, a := range v.layout.Panes {
			if a.PaneID == target {
				return a, true
			}
		}
		return host.Agent{}, false
	}
	refreshed := false
	a, ok := find(v)
	if !ok {
		refreshed = true
		v, err = h.look(ctx, true)
		if err != nil {
			return nil, err
		}
		if a, ok = find(v); !ok {
			return nil, fmt.Errorf("rex: no terminal block %s", pane.ID)
		}
	}
	p, err := h.c.Process(ctx, a.WorkspaceID, pane.ID)
	if errors.Is(err, rexcli.ErrNotFound) && !refreshed {
		if v2, lookErr := h.look(ctx, true); lookErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(lookErr, host.ErrNotRunning) {
				return nil, lookErr
			}
		} else if a2, ok := find(v2); ok && a2.WorkspaceID != a.WorkspaceID {
			a = a2
			p, err = h.c.Process(ctx, a.WorkspaceID, pane.ID)
		}
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, rexErr(err)
	}
	out := h.readAgent(ctx, a.WorkspaceID, a.TabID, pane.ID, a.RawTitle, p)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &out, nil
}

// rexSGR matches SGR escapes, to tell a row that only resets colors from one with text.
var rexSGR = lazyre.New(`\x1b\[[0-9;:]*m`)

// Read captures a block's screen (with VT escapes when o.ANSI is set), drops trailing blank rows, slices to o.Lines,
// and joins with \r\n when ANSI is requested.
func (h *Host) Read(ctx context.Context, pane host.PaneRef, o host.ReadOpts) (string, error) {
	text, _, err := doWithSession(ctx, h, pane.ID, func(sid string) (string, error) {
		return h.c.Capture(ctx, sid, pane.ID, o.ANSI, o.Source == "recent-unwrapped")
	})
	if err != nil {
		return "", rexErr(err)
	}
	rows := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for len(rows) > 0 && strings.TrimSpace(rexSGR.ReplaceAllString(rows[len(rows)-1], "")) == "" {
		rows = rows[:len(rows)-1]
	}
	if o.Lines > 0 && len(rows) > o.Lines {
		rows = rows[len(rows)-o.Lines:]
	}
	if len(rows) == 0 {
		return "", nil
	}
	eol := "\n"
	if o.ANSI {
		eol = "\r\n"
	}
	return strings.Join(rows, eol) + eol, nil
}

// SendText types text directly into a block without pressing enter.
func (h *Host) SendText(ctx context.Context, pane host.PaneRef, text string) error {
	_, _, err := doWithSession(ctx, h, pane.ID, func(sid string) (struct{}, error) {
		return struct{}{}, h.c.SendText(ctx, sid, pane.ID, text)
	})
	return rexInputErr(err)
}

// SendKeys presses keys in a block using Persona's key names.
func (h *Host) SendKeys(ctx context.Context, pane host.PaneRef, keys ...string) error {
	_, _, err := doWithSession(ctx, h, pane.ID, func(sid string) (struct{}, error) {
		return struct{}{}, h.c.SendKeys(ctx, sid, pane.ID, keys...)
	})
	return rexInputErr(err)
}

// front verifies an agent is running in front of pane before pasting or pressing enter, returning the resolved session.
func (h *Host) front(ctx context.Context, pane host.PaneRef) (string, error) {
	p, sid, err := doWithSession(ctx, h, pane.ID, func(sid string) (*rexcli.Process, error) {
		return h.c.Process(ctx, sid, pane.ID)
	})
	if err != nil {
		return "", rexInputErr(err)
	}
	fg := p.Foreground()
	if fg == nil || rexShellOrHerdr(fg) {
		return "", host.Mark(fmt.Errorf("rex: no agent runs in front of block %s", pane.ID), host.ErrNotDelivered)
	}
	if rexAgentKind(fg) != "" {
		return sid, nil
	}
	var a host.Agent
	h.applyProgramStatus(ctx, sid, pane.ID, fg, &a)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if a.Agent == "" {
		return "", host.Mark(fmt.Errorf("rex: no agent runs in front of block %s", pane.ID), host.ErrNotDelivered)
	}
	return sid, nil
}

// Prompt pastes text into the block and submits with enter after a short pause, verifying an agent is in front before
// each step.
func (h *Host) Prompt(ctx context.Context, pane host.PaneRef, text string) error {
	sid, err := h.front(ctx, pane)
	if err != nil {
		return err
	}
	if err := h.c.Paste(ctx, sid, pane.ID, strings.ReplaceAll(text, "\x1b", host.InertEscape)); err != nil {
		return rexInputErr(err)
	}
	afterPaste := func(err error) error {
		return fmt.Errorf("rex: the text was pasted into block %s but not submitted: %v", pane.ID, err)
	}
	select {
	case <-ctx.Done():
		return afterPaste(ctx.Err())
	case <-time.After(host.PasteGap(text, host.DefaultSubmitGap)):
	}
	sid, err = h.front(ctx, pane)
	if err != nil {
		return afterPaste(err)
	}
	if err := h.c.SendKeys(ctx, sid, pane.ID, "enter"); err != nil {
		return afterPaste(err)
	}
	return nil
}

// PaneProcesses returns the foreground PID first (Claude's sessions/<pid>.json), followed by ancestors and child PIDs.
func (h *Host) PaneProcesses(ctx context.Context, pane host.PaneRef) ([]int, error) {
	p, _, err := doWithSession(ctx, h, pane.ID, func(sid string) (*rexcli.Process, error) {
		return h.c.Process(ctx, sid, pane.ID)
	})
	if err != nil {
		return nil, rexErr(err)
	}
	var pids []int
	add := func(pid int) {
		if pid <= 0 {
			return
		}
		for _, existing := range pids {
			if existing == pid {
				return
			}
		}
		pids = append(pids, pid)
	}
	if p.Foreground() != nil {
		add(p.Foreground().Pid())
	}
	for _, anc := range p.Ancestors() {
		add(anc.Pid())
	}
	if p.Child() != nil {
		add(p.Child().Pid())
	}
	return pids, nil
}

// PaneForeground names the program in front of a block.
func (h *Host) PaneForeground(ctx context.Context, pane host.PaneRef) ([]string, error) {
	p, _, err := doWithSession(ctx, h, pane.ID, func(sid string) (*rexcli.Process, error) {
		return h.c.Process(ctx, sid, pane.ID)
	})
	if err != nil {
		return nil, rexErr(err)
	}
	fg := p.Foreground()
	if fg == nil {
		return nil, nil
	}
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	add(fg.Name())
	add(fg.Argv0())
	return out, nil
}

// Watch streams server events from `rex events --all --json` (block events come only with --all) and reports those
// that can change what the node lists (rexEventChange).
func (h *Host) Watch(ctx context.Context, _ []host.PaneRef, changed func(urgent bool)) error {
	status := make(rexStatusChanges)
	return rexErr(h.c.Events(ctx, func() { changed(false) }, func(ev rexcli.Event) {
		if refresh, urgent := rexEventChange(ev); refresh {
			statusUrgent := status.urgent(ev)
			changed(urgent || statusUrgent)
		}
	}))
}

// rexBlockEvents are the terminal block events that can change what the node lists: the program in front starting or
// exiting, the title an agent sets, its directory, and a bell or desktop notification (urgent: the agent may be asking
// for the user). Size, selection, clipboard, port and progress events change nothing listed.
var rexBlockEvents = map[string]bool{
	"process_changed": true, "child_exited": true, "title_changed": true, "pwd_changed": true,
	"bell": true, "desktop_notification": true,
	rexcli.ProgramStatusChanged: true, rexcli.ProgramStatusRemoved: true,
}

// rexEventChange tells whether a Rex event calls for a new look, and whether it is urgent. Every rex command is a
// client of its own, so the host's own calls raise "client_*" server events and "client_connected" /
// "client_disconnected" session events; those, and block ownership following a client, are left out, or each look
// would set off the next one.
func rexEventChange(ev rexcli.Event) (refresh, urgent bool) {
	switch {
	case strings.HasPrefix(ev.Type(), "client_"), ev.Type() == "tailscale_status_changed":
		return false, false
	case ev.Type() != "session_event":
		return true, false // sessions created, destroyed, moved
	case strings.HasPrefix(ev.Kind(), "client_"), ev.Kind() == "block_owner_changed":
		return false, false
	case ev.Kind() == "block_event":
		if !rexBlockEvents[ev.Name()] {
			return false, false
		}
		return true, ev.Name() == "bell" || ev.Name() == "desktop_notification"
	}
	return true, false // windows, blocks, layouts and labels
}

// CreateSpace opens a Rex session named label (the directory's basename when empty) with one shell window in cwd.
func (h *Host) CreateSpace(ctx context.Context, cwd, label string) (*host.Created, error) {
	if label == "" && cwd != "" {
		label = filepath.Base(cwd)
	}
	cr, err := h.c.CreateSession(ctx, label, cwd)
	if err != nil {
		return nil, rexErr(err)
	}
	h.remember(cr.SessionID(), cr.WindowID(), cr.BlockID())
	return &host.Created{
		SpaceID: cr.SessionID(),
		SlotID:  cr.WindowID(),
		Pane:    host.PaneRef{Kind: host.Rex, ID: cr.BlockID()},
	}, nil
}

// CreateSlot opens a new window in space (session) running a shell in cwd, without stealing focus.
func (h *Host) CreateSlot(ctx context.Context, space, cwd, label string) (*host.Created, error) {
	cr, err := h.c.NewWindow(ctx, space, label, cwd, false)
	if err != nil {
		return nil, rexErr(err)
	}
	h.remember(space, cr.WindowID(), cr.BlockID())
	return &host.Created{
		SpaceID: space,
		SlotID:  cr.WindowID(),
		Pane:    host.PaneRef{Kind: host.Rex, ID: cr.BlockID()},
	}, nil
}

// remember records a newly created window/block in the cached session map so immediate follow-up calls (Run, Read)
// do not need an extra Snapshot round-trip.
func (h *Host) remember(sessionID, windowID, blockID string) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.remembered == nil {
		h.remembered = map[string]string{}
	}
	if windowID != "" {
		h.remembered[windowID] = sessionID
	}
	if blockID != "" {
		h.remembered[blockID] = sessionID
	}
	h.gen++
	h.viewAt = time.Time{}
	h.failErr = nil
}

// Run types command into a block and presses enter.
func (h *Host) Run(ctx context.Context, pane host.PaneRef, command string) error {
	if command == "" {
		return h.SendKeys(ctx, pane, "enter")
	}
	_, sid, err := doWithSession(ctx, h, pane.ID, func(sid string) (struct{}, error) {
		return struct{}{}, h.c.SendText(ctx, sid, pane.ID, command)
	})
	if err != nil {
		return rexInputErr(err)
	}
	return rexInputErr(h.c.SendKeys(ctx, sid, pane.ID, "enter"))
}

// NameAgent: Rex shows the title the agent sets itself; the window keeps the label it was opened with.
func (h *Host) NameAgent(context.Context, host.PaneRef, string) error { return nil }

// RenameSpace renames a Rex session.
func (h *Host) RenameSpace(ctx context.Context, space, name string) error {
	return rexErr(h.c.SetSessionLabel(ctx, space, name))
}

// RenameSlot renames a Rex window (tab).
func (h *Host) RenameSlot(ctx context.Context, slot, name string) error {
	_, _, err := doWithSession(ctx, h, slot, func(sid string) (struct{}, error) {
		return struct{}{}, h.c.SetWindowLabel(ctx, sid, slot, name)
	})
	return rexErr(err)
}

// Close closes a block. If the session is left empty and has no clients attached, it is destroyed so Persona does not
// leave orphaned empty sessions behind. A block already gone counts as closed.
func (h *Host) Close(ctx context.Context, pane host.PaneRef, space, _ string) error {
	sid := space
	var err error
	if sid == "" {
		_, sid, err = doWithSession(ctx, h, pane.ID, func(sid string) (struct{}, error) {
			return struct{}{}, h.c.CloseBlock(ctx, sid, pane.ID)
		})
	} else {
		err = h.c.CloseBlock(ctx, sid, pane.ID)
		if errors.Is(err, rexcli.ErrNotFound) {
			sid2, ok, lookErr := h.retrySession(ctx, pane.ID, sid)
			if lookErr != nil {
				return rexErr(lookErr)
			}
			if ok {
				sid = sid2
				err = h.c.CloseBlock(ctx, sid, pane.ID)
			}
		}
	}
	if err != nil && !errors.Is(err, rexcli.ErrNotFound) {
		return rexErr(err)
	}
	if sid == "" {
		return nil
	}
	sv, err := h.c.SessionView(ctx, sid)
	if err != nil || !rexSessionEmpty(sv) {
		return nil
	}
	clients, err := h.c.ListClients(ctx, sid)
	if err == nil && clients == 0 {
		if err := h.c.DestroySession(ctx, sid); err != nil && !errors.Is(err, rexcli.ErrNotFound) {
			h.c.Logf("rex: destroying empty session %s: %v", sid, err)
		}
	}
	return nil
}

// CloseSlot closes a whole window (tab) and every block in it.
func (h *Host) CloseSlot(ctx context.Context, slot string) error {
	_, _, err := doWithSession(ctx, h, slot, func(sid string) (struct{}, error) {
		return struct{}{}, h.c.CloseWindow(ctx, sid, slot)
	})
	if err != nil && !errors.Is(err, rexcli.ErrNotFound) {
		return rexErr(err)
	}
	return nil
}

// Split splits pane side by side ("right") or stacked ("down"), keeping focus unchanged.
func (h *Host) Split(ctx context.Context, pane host.PaneRef, direction, cwd string) (host.PaneRef, error) {
	dir := "horizontal"
	if direction == "down" {
		dir = "vertical"
	}
	bid, sid, err := doWithSession(ctx, h, pane.ID, func(sid string) (string, error) {
		return h.c.NewSplit(ctx, sid, pane.ID, dir, cwd, false)
	})
	if err != nil {
		return host.PaneRef{}, rexErr(err)
	}
	h.remember(sid, "", bid)
	return host.PaneRef{Kind: host.Rex, ID: bid}, nil
}

func rexSessionEmpty(sv *rexcli.SessionView) bool {
	if sv == nil {
		return true
	}
	for _, w := range sv.Windows() {
		for _, l := range w.Layers() {
			if len(l.Blocks()) > 0 {
				return false
			}
		}
	}
	return true
}
