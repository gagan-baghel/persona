// Package ternhost adapts Tern, Stencil's multiplexing terminal, to the node's host.Host contract
// (docs/integrations/engines.md "Tern").
//
//persona:layer application
package ternhost

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/extensions/engines-extra/terncli"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// PaneEnv is the environment variable Tern sets in every block's processes: the block's number.
const PaneEnv = "TERN_PANE"

// Open creates a fresh Tern host with its own CLI client.
func Open(logf func(string, ...any)) *Host {
	client := terncli.New()
	client.SetLog(logf)
	return New(client)
}

// Host is Tern through its `tern` command line. A pane is a terminal block, its id the block's number — what Tern puts
// in the block's processes as TERN_PANE. Spaces are Tern sessions and slots their tabs, from every open window (each
// command names its window).
//
// Listing, colored reads, typing, keys, prompts, process → session, events, starting, renaming and closing. No live
// stream and no worktrees. Tern does not know which agent runs in a block: the node finds it from the block's
// foreground process (`tern process`), and its state from the transcript and hooks, as on the other hosts.
type Host struct {
	c *terncli.Client

	mu         sync.Mutex
	gen        uint64    // bumped by remember so an older in-flight look cannot overwrite newer mappings or cache a stale view
	failedAt   time.Time // when the last look failed (failErr), for Agents right after a failed Snapshot
	failErr    error
	view       *ternView // the last look (immutable once published), reused for a moment (ternViewReuse) and for the windows of ids
	viewAt     time.Time
	remembered map[string]string // newly created session/tab/block -> window mappings, guarded by mu
}

var (
	_ host.Host            = (*Host)(nil)
	_ host.Watcher         = (*Host)(nil)
	_ host.Launcher        = (*Host)(nil)
	_ host.Organizer       = (*Host)(nil)
	_ host.ForegroundNamer = (*Host)(nil)
)

// New creates a Tern host backed by c.
func New(c *terncli.Client) *Host { return &Host{c: c} }

// Probe reports Tern's availability and version for node.info: available when its binary is there and its session
// daemon answers (`tern inspect`); the version is the binary's, also while Tern is not running.
func Probe(ctx context.Context) (available bool, version string) {
	return probe(ctx, terncli.New())
}

func probe(ctx context.Context, c *terncli.Client) (available bool, version string) {
	if c == nil || c.Bin() == "" {
		return false, ""
	}
	version = c.Version(ctx)
	_, err := c.Inspect(ctx, "")
	return err == nil, version
}

const (
	// ternViewReuse: Agents right after a Snapshot, and the panes' windows, reuse the last look this long.
	ternViewReuse = 500 * time.Millisecond
	// ternProcsParallel: how many `tern process` calls a look runs at once (each is a short-lived tern, ~30 ms).
	ternProcsParallel = 4
)

// ternEvents are the events that can change what the node lists: blocks coming and going, layouts, titles (an agent
// starting in a shell sets one), working directories and bells. Each tern command is a client of its own, so the
// "client_*" events the host's own calls cause are left out.
var ternEvents = []string{"pane_spawned", "pane_exited", "pane_closed", "layout_changed", "title_changed", "cwd_changed", "bell"}

func (h *Host) Kind() string    { return host.Tern }
func (h *Host) PaneEnv() string { return PaneEnv }

func (h *Host) Version(ctx context.Context) string { return h.c.Version(ctx) }

// ternErr marks Tern not installed or not running as host.ErrNotRunning: it then has no blocks.
func ternErr(err error) error {
	if errors.Is(err, terncli.ErrNotRunning) || errors.Is(err, terncli.ErrNotInstalled) {
		return host.Mark(err, host.ErrNotRunning)
	}
	return err
}

// ternInputErr marks the input refusals that typed nothing (host.ErrNotDelivered): Tern gone, or the block gone.
func ternInputErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, terncli.ErrNotFound):
		return host.Mark(err, host.ErrNotDelivered)
	case errors.Is(err, terncli.ErrNotRunning), errors.Is(err, terncli.ErrNotInstalled):
		return host.Mark(ternErr(err), host.ErrNotDelivered)
	}
	return err
}

// ternView is one look at Tern: the layout of every open window, with each terminal block's processes.
type ternView struct {
	layout *host.Layout
	// window is the window each session, tab and block id is in.
	window map[string]string
	// tabBlock is a block of each tab: Tern renames a tab through one of its blocks.
	tabBlock map[string]string
	// procs are the terminal blocks' processes (nil when reading them failed).
	procs map[string]*terncli.Process
	// sessions are Tern's sessions by id, for what Close leaves behind.
	sessions map[string]terncli.Session
}

// look reads every open window (the first one, then the others its clients name) and the terminal blocks'
// processes. A look that failed a moment ago fails again at once (the node asks for Agents right after a failed
// Snapshot, and a wedged Tern must not cost it twice); one a moment old is reused unless fresh.
func (h *Host) look(ctx context.Context, fresh bool) (*ternView, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.failErr != nil && time.Since(h.failedAt) < time.Second {
		err := h.failErr
		h.mu.Unlock()
		return nil, err
	}
	if !fresh && h.view != nil && !h.viewAt.IsZero() && time.Since(h.viewAt) < ternViewReuse {
		v := h.view
		h.mu.Unlock()
		return v, nil
	}
	gen := h.gen
	h.mu.Unlock()

	first, err := h.c.Inspect(ctx, "")
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		err = ternErr(err)
		h.mu.Lock()
		if h.gen == gen {
			h.failedAt, h.failErr = time.Now(), err
		}
		h.mu.Unlock()
		return nil, err
	}
	ins := []windowInspect{{"", first}}
	for _, w := range first.Windows()[1:] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		in, err := h.c.Inspect(ctx, w)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			continue // a window closed meanwhile is left out
		}
		ins = append(ins, windowInspect{w, in})
	}
	v, err := h.build(ctx, ins)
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

type windowInspect struct {
	window string
	in     *terncli.Inspect
}

// build turns windows' layouts into one view: sessions as spaces (a session two windows show counts once, in the
// first), tabs as slots, terminal blocks as panes with their agents.
func (h *Host) build(ctx context.Context, ins []windowInspect) (*ternView, error) {
	v := &ternView{layout: &host.Layout{}, window: map[string]string{}, tabBlock: map[string]string{},
		sessions: map[string]terncli.Session{}}
	type place struct {
		window string
		s      terncli.Session
		t      terncli.Tab
		b      terncli.Block
	}
	var blocks []place
	for _, wi := range ins {
		for _, s := range wi.in.Sessions() {
			sid := s.ID()
			if _, dup := v.sessions[sid]; dup || sid == "" {
				continue
			}
			v.sessions[sid] = s
			v.window[sid] = wi.window
			v.layout.Spaces = append(v.layout.Spaces, host.Space{ID: sid, Label: s.Name(), Number: len(v.layout.Spaces) + 1})
			for j, t := range s.Tabs() {
				tid := t.ID()
				v.window[tid] = wi.window
				label := ""
				if t.Name() != nil {
					label = *t.Name()
				}
				num := t.Number()
				if num <= 0 {
					num = j + 1
				}
				if label == "" {
					label = strconv.Itoa(num)
				}
				v.layout.Slots = append(v.layout.Slots, host.Slot{ID: tid, SpaceID: sid, Label: label, Number: num})
				for _, b := range t.Blocks() {
					bid := b.ID()
					v.window[bid] = wi.window
					if _, ok := v.tabBlock[tid]; !ok {
						v.tabBlock[tid] = bid
					}
					if b.Terminal() {
						blocks = append(blocks, place{wi.window, s, t, b})
					}
				}
			}
		}
	}
	v.procs = make(map[string]*terncli.Process, len(blocks))
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, ternProcsParallel)
	)
loop:
	for _, p := range blocks {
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
		go func(window, id string) {
			defer func() { <-sem; wg.Done() }()
			pr, err := h.c.Process(ctx, window, id)
			if err != nil {
				pr = nil // a block that closed meanwhile, or a process tern could not read: no agent known there
			}
			mu.Lock()
			v.procs[id] = pr
			mu.Unlock()
		}(p.window, p.b.ID())
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, p := range blocks {
		a := ternAgent(p.s, p.t, p.b, v.procs[p.b.ID()])
		v.layout.Panes = append(v.layout.Panes, a)
		if a.Agent != "" {
			v.layout.Agents = append(v.layout.Agents, a)
		}
	}
	host.FillSpaceDirectories(v.layout.Spaces, v.layout.Panes)
	return v, nil
}

// ternAgent is a terminal block as an agent pane. Its agent is what runs in its foreground (claude, codex, also
// behind node or bun); none when a shell, classic herdr's client (whatever runs inside belongs to herdr) or nothing is
// in front. Tern does not report an agent's state: the node takes a Claude's from Claude Code's own sessions file,
// else judges it from the transcript and hooks.
func ternAgent(s terncli.Session, t terncli.Tab, b terncli.Block, p *terncli.Process) host.Agent {
	a := host.Agent{
		Cwd: b.Cwd(), PaneID: host.PaneRef{Kind: host.Tern, ID: b.ID()}.String(),
		WorkspaceID: s.ID(), TabID: t.ID(),
		Title: host.StripSpinner(b.Title()), RawTitle: b.Title(),
	}
	if p == nil || p.Foreground() == nil {
		return a
	}
	fg := p.Foreground()
	a.ForegroundCwd = fg.Cwd()
	if ternShellOrHerdr(fg) {
		return a
	}
	if k := host.AgentOfCmd(fg.Argv()); k != "" {
		a.Agent, a.AgentStatus = k, proto.StatusUnknown
	}
	return a
}

// ternShellOrHerdr: the program in front is a shell (the agent has exited) or classic herdr's client.
func ternShellOrHerdr(fg *terncli.Proc) bool {
	argv0 := ""
	if argv := fg.Argv(); len(argv) > 0 {
		argv0 = argv[0]
	}
	return host.ShellProgram(fg.Name()) || host.ShellProgram(argv0) || fg.Name() == "herdr" || filepath.Base(argv0) == "herdr"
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

// Agent is one block as an agent pane, read afresh (its tab and session from the last look).
func (h *Host) Agent(ctx context.Context, pane host.PaneRef) (*host.Agent, error) {
	v, err := h.look(ctx, false)
	if err != nil {
		return nil, err
	}
	find := func(v *ternView) (host.Agent, bool) {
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
			return nil, fmt.Errorf("tern: no terminal block %s", pane.ID)
		}
	}
	w := v.window[pane.ID]
	p, err := h.c.Process(ctx, w, pane.ID)
	if errors.Is(err, terncli.ErrNotFound) && !refreshed {
		if v2, lookErr := h.look(ctx, true); lookErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(lookErr, host.ErrNotRunning) {
				return nil, lookErr
			}
		} else if a2, ok := find(v2); ok && v2.window[pane.ID] != w {
			v, a, w = v2, a2, v2.window[pane.ID]
			p, err = h.c.Process(ctx, w, pane.ID)
		}
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, ternErr(err)
	}
	s, t, b := v.sessions[a.WorkspaceID], terncli.NewTabRef(a.TabID), terncli.NewBlockRef(pane.ID, a.Cwd, a.RawTitle)
	out := ternAgent(s, t, b, p)
	return &out, nil
}

// windowOf is the window a session, tab or block is in, preferring newly created ids over the last look
// ("", the first window, when unknown).
func (h *Host) windowOf(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if w, ok := h.remembered[id]; ok {
		return w
	}
	if h.view == nil {
		return ""
	}
	return h.view.window[id]
}

// retryWindow refreshes the layout once after a window-scoped call returned ErrNotFound and returns the updated window
// for id when it differs from tried. Context cancellation and Tern-not-running errors are returned to the caller so
// Close does not misclassify them as an already-closed block.
func (h *Host) retryWindow(ctx context.Context, id, tried string) (string, bool, error) {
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
	if w, ok := v.window[id]; ok && w != tried {
		return w, true, nil
	}
	h.mu.Lock()
	w, ok := h.remembered[id]
	h.mu.Unlock()
	if ok && w != tried {
		return w, true, nil
	}
	return "", false, nil
}

// doWithWindow runs a window-scoped Tern call using the cached window for id, refreshing and retrying once if Tern
// returns ErrNotFound and the refreshed layout places id in a different window.
func doWithWindow[T any](ctx context.Context, h *Host, id string, call func(window string) (T, error)) (T, string, error) {
	w := h.windowOf(id)
	out, err := call(w)
	if !errors.Is(err, terncli.ErrNotFound) {
		return out, w, err
	}
	w2, ok, lookErr := h.retryWindow(ctx, id, w)
	if lookErr != nil {
		var zero T
		return zero, w, lookErr
	}
	if !ok {
		return out, w, err
	}
	out, err = call(w2)
	return out, w2, err
}

// ternSGR matches SGR escapes, to tell a row that only resets colors from one with text.
var ternSGR = lazyre.New(`\x1b\[[0-9;:]*m`)

// Read is `tern capture`: the screen, or back into the scrollback for "recent", with colors as SGR escapes when asked
// (rows then end in \r\n, as the node expects; tern ends them in \n). Blank rows at the bottom (a shell's empty screen)
// are dropped before Lines cuts it to its last rows.
func (h *Host) Read(ctx context.Context, pane host.PaneRef, o host.ReadOpts) (string, error) {
	scrollback := o.Source == "recent" || o.Source == "recent-unwrapped"
	text, _, err := doWithWindow(ctx, h, pane.ID, func(w string) (string, error) {
		return h.c.Capture(ctx, w, pane.ID, o.ANSI, scrollback)
	})
	if err != nil {
		return "", ternErr(err)
	}
	rows := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for len(rows) > 0 && strings.TrimSpace(ternSGR.ReplaceAllString(rows[len(rows)-1], "")) == "" {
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

// SendText types text as keystrokes, without enter.
func (h *Host) SendText(ctx context.Context, pane host.PaneRef, text string) error {
	_, _, err := doWithWindow(ctx, h, pane.ID, func(w string) (struct{}, error) {
		return struct{}{}, h.c.Text(ctx, w, pane.ID, text)
	})
	return ternInputErr(err)
}

// SendKeys passes Persona's key names through: tern takes the same spelling ("enter", "esc", "shift+tab", "ctrl+u",
// "up", "backspace"…).
func (h *Host) SendKeys(ctx context.Context, pane host.PaneRef, keys ...string) error {
	_, _, err := doWithWindow(ctx, h, pane.ID, func(w string) (struct{}, error) {
		return struct{}{}, h.c.Keys(ctx, w, pane.ID, keys...)
	})
	return ternInputErr(err)
}

// front checks that an agent is what runs in front of a block and returns the block's resolved window: once the agent
// has exited, the shell under it would run the text as a command, so a prompt is refused with nothing typed.
func (h *Host) front(ctx context.Context, pane host.PaneRef) (string, error) {
	p, w, err := doWithWindow(ctx, h, pane.ID, func(w string) (*terncli.Process, error) {
		return h.c.Process(ctx, w, pane.ID)
	})
	if err != nil {
		return "", ternInputErr(err)
	}
	if p.Foreground() == nil || ternShellOrHerdr(p.Foreground()) || host.AgentOfCmd(p.Foreground().Argv()) == "" {
		return "", host.Mark(fmt.Errorf("tern: no agent runs in front of block %s", pane.ID), host.ErrNotDelivered)
	}
	return w, nil
}

// Prompt pastes the text (Tern brackets it when the agent asked for bracketed pastes) and presses enter after a gap
// that grows with its lines, as for Orca: an agent may take a pasted line break for a submit if enter comes with it.
// Escapes in the text are made inert so it cannot end the paste early. The block is checked before each step.
func (h *Host) Prompt(ctx context.Context, pane host.PaneRef, text string) error {
	w, err := h.front(ctx, pane)
	if err != nil {
		return err
	}
	id := pane.ID
	if err := h.c.Paste(ctx, w, id, strings.ReplaceAll(text, "\x1b", host.InertEscape)); err != nil {
		return ternInputErr(err)
	}
	afterPaste := func(err error) error {
		return fmt.Errorf("tern: the text was pasted into block %s but not submitted: %v", pane.ID, err) // not marked: unknown
	}
	select {
	case <-ctx.Done():
		return afterPaste(ctx.Err())
	case <-time.After(host.PasteGap(text, host.DefaultSubmitGap)):
	}
	w, err = h.front(ctx, pane)
	if err != nil {
		return afterPaste(err)
	}
	if err := h.c.Keys(ctx, w, id, "enter"); err != nil {
		return afterPaste(err)
	}
	return nil
}

// PaneProcesses: the block's foreground process (claude's own pid, which names its sessions/<pid>.json), then the
// block's own program (its shell).
func (h *Host) PaneProcesses(ctx context.Context, pane host.PaneRef) ([]int, error) {
	p, _, err := doWithWindow(ctx, h, pane.ID, func(w string) (*terncli.Process, error) {
		return h.c.Process(ctx, w, pane.ID)
	})
	if err != nil {
		return nil, ternErr(err)
	}
	var pids []int
	if p.Foreground() != nil && p.Foreground().Pid() > 0 {
		pids = append(pids, p.Foreground().Pid())
	}
	if p.Child() != nil && p.Child().Pid() > 0 && (len(pids) == 0 || pids[0] != p.Child().Pid()) {
		pids = append(pids, p.Child().Pid())
	}
	return pids, nil
}

// PaneForeground names the program in front of a block (its name, and its argv[0] when that differs).
func (h *Host) PaneForeground(ctx context.Context, pane host.PaneRef) ([]string, error) {
	p, _, err := doWithWindow(ctx, h, pane.ID, func(w string) (*terncli.Process, error) {
		return h.c.Process(ctx, w, pane.ID)
	})
	if err != nil {
		return nil, ternErr(err)
	}
	fg := p.Foreground()
	if fg == nil {
		return nil, nil
	}
	out := []string{fg.Name()}
	if argv := fg.Argv(); len(argv) > 0 && argv[0] != fg.Name() {
		out = append(out, argv[0])
	}
	return out, nil
}

// Watch is one `tern events` for the first window (the node still snapshots every host now and then, which covers
// the other windows). A bell is urgent: an agent may be asking for the user.
func (h *Host) Watch(ctx context.Context, _ []host.PaneRef, changed func(urgent bool)) error {
	return ternErr(h.c.Events(ctx, ternEvents, func() { changed(false) }, func(ev terncli.Event) {
		changed(ev.Name() == "bell")
	}))
}

// CreateSpace opens a Tern session named label (the directory's name when empty) in cwd, with one tab running the
// user's shell. Tern does not show it in a window: nothing switches under the user.
func (h *Host) CreateSpace(ctx context.Context, cwd, label string) (*host.Created, error) {
	if label == "" {
		label = filepath.Base(cwd)
	}
	cr, err := h.c.NewSession(ctx, "", label, cwd)
	if err != nil {
		return nil, ternErr(err)
	}
	h.remember("", cr.Session(), cr.Tab(), cr.Block())
	return &host.Created{SpaceID: cr.Session(), SlotID: cr.Tab(), Pane: host.PaneRef{Kind: host.Tern, ID: cr.Block()}}, nil
}

// CreateSlot opens a tab in a session, in cwd, running the user's shell; a label names the tab.
func (h *Host) CreateSlot(ctx context.Context, space, cwd, label string) (*host.Created, error) {
	cr, w, err := doWithWindow(ctx, h, space, func(w string) (*terncli.Created, error) {
		return h.c.NewTab(ctx, w, space, cwd)
	})
	if err != nil {
		return nil, ternErr(err)
	}
	h.remember(w, space, cr.Tab(), cr.Block())
	if label != "" {
		if err := h.c.Rename(ctx, w, cr.Block(), label); err != nil {
			h.c.Logf("tern: naming tab %s %q: %v", cr.Tab(), label, err)
		}
	}
	return &host.Created{SpaceID: space, SlotID: cr.Tab(), Pane: host.PaneRef{Kind: host.Tern, ID: cr.Block()}}, nil
}

// remember records newly created session, tab and block ids in window so immediate follow-up calls (Run, Read,
// SendKeys, Agent) address the right window and do not reuse a stale cached view.
func (h *Host) remember(window string, ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.remembered == nil {
		h.remembered = map[string]string{}
	}
	for _, id := range ids {
		if id != "" {
			h.remembered[id] = window
		}
	}
	h.gen++
	h.viewAt = time.Time{}
	h.failErr = nil
}

// Run types command into a block and presses enter.
func (h *Host) Run(ctx context.Context, pane host.PaneRef, command string) error {
	_, _, err := doWithWindow(ctx, h, pane.ID, func(w string) (struct{}, error) {
		return struct{}{}, h.c.RunCommand(ctx, w, pane.ID, command)
	})
	return ternInputErr(err)
}

// NameAgent: Tern shows the title the agent sets itself; the tab keeps the name it was opened with.
func (h *Host) NameAgent(context.Context, host.PaneRef, string) error { return nil }

// RenameSpace names a Tern session.
func (h *Host) RenameSpace(ctx context.Context, space, name string) error {
	_, _, err := doWithWindow(ctx, h, space, func(w string) (struct{}, error) {
		return struct{}{}, h.c.Rename(ctx, w, space, name)
	})
	return ternErr(err)
}

// RenameSlot names a tab, through one of its blocks (tern renames a block's tab).
func (h *Host) RenameSlot(ctx context.Context, slot, name string) error {
	v, err := h.look(ctx, false)
	if err != nil {
		return err
	}
	refreshed := false
	b, ok := v.tabBlock[slot]
	if !ok {
		refreshed = true
		if v, err = h.look(ctx, true); err != nil {
			return err
		}
		if b, ok = v.tabBlock[slot]; !ok {
			return fmt.Errorf("tern: no tab %s", slot)
		}
	}
	w := v.window[slot]
	err = h.c.Rename(ctx, w, b, name)
	if errors.Is(err, terncli.ErrNotFound) && !refreshed {
		v2, lookErr := h.look(ctx, true)
		if lookErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if errors.Is(lookErr, host.ErrNotRunning) {
				return lookErr
			}
			return ternErr(err)
		}
		if b2, ok := v2.tabBlock[slot]; ok && (b2 != b || v2.window[slot] != w) {
			err = h.c.Rename(ctx, v2.window[slot], b2, name)
		}
	}
	return ternErr(err)
}

// Close closes a block (its tab with it when it was the only one). A session left with no blocks that no window shows
// (one Persona opened) is ended too: tern keeps an empty session otherwise. A block already gone counts as closed.
func (h *Host) Close(ctx context.Context, pane host.PaneRef, space, _ string) error {
	_, _, err := doWithWindow(ctx, h, pane.ID, func(w string) (struct{}, error) {
		return struct{}{}, h.c.Close(ctx, w, pane.ID)
	})
	if err != nil && !errors.Is(err, terncli.ErrNotFound) {
		return ternErr(err)
	}
	if space == "" {
		return nil
	}
	v, err := h.look(ctx, true)
	if err != nil {
		return nil // closed; what is left of the session is looked at next time
	}
	if s, ok := v.sessions[space]; ok && !s.Shown() && ternEmpty(s) {
		if err := h.c.KillSession(ctx, v.window[space], s.ID()); err != nil && !errors.Is(err, terncli.ErrNotFound) {
			h.c.Logf("tern: ending empty session %s: %v", space, err)
		}
	}
	return nil
}

// ternEmpty: a session without a block left.
func ternEmpty(s terncli.Session) bool {
	for _, t := range s.Tabs() {
		if len(t.Blocks()) > 0 {
			return false
		}
	}
	return true
}
