// Package terncli drives Tern, Stencil's multiplexing terminal, through its `tern` command line
// (docs/integrations/engines.md "Tern"): the layout (`tern inspect`), a block's foreground process (`tern process`),
// screen captures, input, opening and closing blocks, renames and the event stream.
//
// Tern scopes every command to one window's sessions. Every call here names its window with --window (the first
// window's key is ""), so a node that happens to run inside a Tern pane does not end up scoped to that pane's window.
// The flag goes right after the command's first word: before it, tern takes "" for a file to open; after the
// positional arguments, `tern run` and `tern send` would take it for more of the command or text.
//
//persona:layer application
package terncli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
)

// ErrNotInstalled: no tern binary on this machine.
var ErrNotInstalled = errors.New("tern is not installed")

// ErrNotRunning: tern is installed but its session daemon is not running ("no Tern is running").
var ErrNotRunning = errors.New("tern is not running")

// ErrNotFound: the block, session or window named does not exist (any more).
var ErrNotFound = errors.New("tern: not found")

// callTimeout bounds one command; a capture of a long scrollback is the slowest (a few tens of ms otherwise).
const callTimeout = 5 * time.Second

// streamLiveAfter: a `tern events` that has not failed this long after starting is live.
var streamLiveAfter = 300 * time.Millisecond

// Client runs the tern binary. The zero value is not usable: New sets the binary lookup and the runner.
type Client struct {
	bin    func() string
	run    func(ctx context.Context, bin string, args ...string) ([]byte, error)
	stream func(ctx context.Context, bin string, args ...string) (stream, error)
	log    func(format string, args ...any)
}

// New is a client of the tern binary FindBin finds.
func New() *Client { return &Client{bin: FindBin, run: run, stream: startStream} }

// NewWith builds a client with custom binary lookup and command runner (used in tests).
func NewWith(bin func() string, runner func(ctx context.Context, bin string, args ...string) ([]byte, error)) *Client {
	if bin == nil {
		bin = FindBin
	}
	if runner == nil {
		runner = run
	}
	return &Client{bin: bin, run: runner, stream: startStream}
}

// SetLog sets the diagnostic logger used by the client and its host.
func (c *Client) SetLog(fn func(format string, args ...any)) { c.log = fn }

// Logf writes a diagnostic log entry when a logger is configured.
func (c *Client) Logf(format string, args ...any) {
	if c.log != nil {
		c.log(format, args...)
	}
}

// Bin finds the tern binary path, or "" when Tern is not installed.
func (c *Client) Bin() string {
	if c == nil || c.bin == nil {
		return ""
	}
	return c.bin()
}

// FindBin is tern on PATH, else ~/.local/bin/tern (where a user links it), else, on a Mac, the binary inside the app
// bundle: a resident node (launchd, systemd) has only the system's PATH.
func FindBin() string {
	if p, err := exec.LookPath("tern"); err == nil {
		return p
	}
	var cands []string
	if home, err := os.UserHomeDir(); err == nil {
		cands = append(cands, filepath.Join(home, ".local", "bin", "tern"))
	}
	if runtime.GOOS == "darwin" {
		cands = append(cands, "/Applications/Tern.app/Contents/MacOS/tern")
		if home, err := os.UserHomeDir(); err == nil {
			cands = append(cands, filepath.Join(home, "Applications", "Tern.app", "Contents", "MacOS", "tern"))
		}
	}
	for _, p := range cands {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// run is the real runner: the binary's standard output, or an error carrying its standard error.
func run(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("%w: %s", err, msg)
		}
		return out, err
	}
	return out, nil
}

// classify turns tern's error text into this package's errors (the text is all tern gives: exit status 1 for all).
func classify(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no Tern is running"):
		return fmt.Errorf("%w: %v", ErrNotRunning, err)
	case strings.Contains(msg, "no block is called"), strings.Contains(msg, "no session is called"),
		strings.Contains(msg, "no tab is called"), strings.Contains(msg, "no window has key"):
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	return err
}

// call runs one command (args[0] its first word) in a window and returns its output.
func (c *Client) call(ctx context.Context, window string, args ...string) ([]byte, error) {
	bin := c.Bin()
	if bin == "" {
		return nil, ErrNotInstalled
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	out, err := c.run(ctx, bin, windowArgs(window, args...)...)
	return out, classify(err)
}

// windowArgs puts --window right after the command's first word ("send --window W BLOCK keys enter").
func windowArgs(window string, args ...string) []string {
	out := make([]string, 0, len(args)+2)
	out = append(out, args[0], "--window", window)
	return append(out, args[1:]...)
}

// Version is the binary's version ("0.9.13"), "" when Tern is not installed or does not answer. It needs no running
// Tern.
func (c *Client) Version(ctx context.Context) string {
	bin := c.Bin()
	if bin == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	out, err := c.run(ctx, bin, "--version")
	if err != nil {
		return ""
	}
	return parseVersion(string(out))
}

// parseVersion takes "tern 0.9.13 (8c6dfbd)" to "0.9.13".
func parseVersion(s string) string {
	f := strings.Fields(s)
	if len(f) >= 2 && f[0] == "tern" {
		return f[1]
	}
	if len(f) == 1 {
		return f[0]
	}
	return ""
}

// jsonID decodes Tern's numeric or string IDs without floating-point rounding.
type jsonID struct {
	v string
}

func (i *jsonID) UnmarshalJSON(b []byte) error {
	raw := bytes.TrimSpace(b)
	if bytes.Equal(raw, []byte("null")) {
		i.v = ""
		return nil
	}
	var s string
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("tern id %s: %w", b, err)
		}
		if s == "" {
			i.v = ""
			return nil
		}
	} else {
		s = string(raw)
	}
	if _, err := strconv.ParseInt(s, 10, 64); err != nil {
		return fmt.Errorf("tern id %s: %w", b, err)
	}
	i.v = s
	return nil
}

// Inspect is `tern inspect --json` of one window: its sessions with their tabs and blocks, every live pane and every
// client (a window, a command line).
type Inspect struct {
	sessions []Session
	panes    []Pane
	clients  []ClientRef
}

// Sessions returns the inspected window's sessions.
func (in *Inspect) Sessions() []Session { return in.sessions }

// Panes returns the inspected window's live panes.
func (in *Inspect) Panes() []Pane { return in.panes }

// Clients returns the daemon's connected clients.
func (in *Inspect) Clients() []ClientRef { return in.clients }

// Session is a Tern session: tabs of blocks.
type Session struct {
	id    string
	name  string
	shown bool
	tabs  []Tab
}

func (s Session) ID() string   { return s.id }
func (s Session) Name() string { return s.name }
func (s Session) Shown() bool  { return s.shown }
func (s Session) Tabs() []Tab  { return s.tabs }

// Tab is a session's tab; name is nil in Tern until someone names it.
type Tab struct {
	id     string
	name   *string
	number int
	shown  bool
	blocks []Block
}

// NewTabRef builds a minimal Tab carrying its id (used when refreshing one block).
func NewTabRef(id string) Tab { return Tab{id: id} }

func (t Tab) ID() string      { return t.id }
func (t Tab) Name() *string   { return t.name }
func (t Tab) Number() int     { return t.number }
func (t Tab) Shown() bool     { return t.shown }
func (t Tab) Blocks() []Block { return t.blocks }

// Block is a tab's block: a terminal (live while its program runs) or another kind (a browser, a file viewer), which
// has no program.
type Block struct {
	id      string
	program string
	args    []string
	cwd     string
	title   string
	focused bool
	live    bool
	browser *string
}

// NewBlockRef builds a minimal Block carrying id, cwd and title (used when refreshing one block).
func NewBlockRef(id, cwd, title string) Block { return Block{id: id, cwd: cwd, title: title} }

func (b Block) ID() string       { return b.id }
func (b Block) Program() string  { return b.program }
func (b Block) Args() []string   { return b.args }
func (b Block) Cwd() string      { return b.cwd }
func (b Block) Title() string    { return b.title }
func (b Block) Focused() bool    { return b.focused }
func (b Block) Live() bool       { return b.live }
func (b Block) Browser() *string { return b.browser }

// Terminal reports whether the block is a terminal whose program still runs.
func (b Block) Terminal() bool { return b.live && b.browser == nil && b.program != "" }

// Pane is a live terminal pane: working is Tern's own "output is coming" signal (it misses an agent thinking quietly).
type Pane struct {
	pane    string
	program string
	cwd     string
	title   string
	working bool
	quietMS int64
}

func (p Pane) Pane() string    { return p.pane }
func (p Pane) Program() string { return p.program }
func (p Pane) Cwd() string     { return p.cwd }
func (p Pane) Title() string   { return p.title }
func (p Pane) Working() bool   { return p.working }
func (p Pane) QuietMS() int64  { return p.quietMS }

// ClientRef is one client of the daemon: a window ("window") or a command line ("cli"), with the window it serves.
type ClientRef struct {
	kind   string
	window string
}

func (c ClientRef) Kind() string   { return c.kind }
func (c ClientRef) Window() string { return c.window }

// Windows are the keys of the windows open now, the first window's ("") first; just "" when none reports.
func (in *Inspect) Windows() []string {
	out := []string{""}
	for _, c := range in.clients {
		if c.kind == "window" && c.window != "" && !contains(out, c.window) {
			out = append(out, c.window)
		}
	}
	return out
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

type wireInspect struct {
	Sessions []wireSession   `json:"sessions"`
	Panes    []wirePane      `json:"panes"`
	Clients  []wireClientRef `json:"clients"`
}

type wireSession struct {
	ID    jsonID    `json:"id"`
	Name  string    `json:"name"`
	Shown bool      `json:"shown"`
	Tabs  []wireTab `json:"tabs"`
}

type wireTab struct {
	ID     jsonID      `json:"id"`
	Name   *string     `json:"name"`
	Number int         `json:"number"`
	Shown  bool        `json:"shown"`
	Blocks []wireBlock `json:"blocks"`
}

type wireBlock struct {
	ID      jsonID   `json:"id"`
	Program string   `json:"program"`
	Args    []string `json:"args"`
	Cwd     string   `json:"cwd"`
	Title   string   `json:"title"`
	Focused bool     `json:"focused"`
	Live    bool     `json:"live"`
	Browser *string  `json:"browser"`
}

type wirePane struct {
	Pane    jsonID `json:"pane"`
	Program string `json:"program"`
	Cwd     string `json:"cwd"`
	Title   string `json:"title"`
	Working bool   `json:"working"`
	QuietMS int64  `json:"quiet_ms"`
}

type wireClientRef struct {
	Kind   string `json:"kind"`
	Window string `json:"window"`
}

// Inspect is one window's layout.
func (c *Client) Inspect(ctx context.Context, window string) (*Inspect, error) {
	out, err := c.call(ctx, window, "inspect", "--json")
	if err != nil {
		return nil, err
	}
	var raw wireInspect
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("tern inspect: %w", err)
	}
	in := &Inspect{
		sessions: make([]Session, 0, len(raw.Sessions)),
		panes:    make([]Pane, 0, len(raw.Panes)),
		clients:  make([]ClientRef, 0, len(raw.Clients)),
	}
	for _, ws := range raw.Sessions {
		tabs := make([]Tab, 0, len(ws.Tabs))
		for _, wt := range ws.Tabs {
			blocks := make([]Block, 0, len(wt.Blocks))
			for _, wb := range wt.Blocks {
				blocks = append(blocks, Block{
					id: wb.ID.v, program: wb.Program, args: wb.Args, cwd: wb.Cwd,
					title: wb.Title, focused: wb.Focused, live: wb.Live, browser: wb.Browser,
				})
			}
			tabs = append(tabs, Tab{id: wt.ID.v, name: wt.Name, number: wt.Number, shown: wt.Shown, blocks: blocks})
		}
		in.sessions = append(in.sessions, Session{id: ws.ID.v, name: ws.Name, shown: ws.Shown, tabs: tabs})
	}
	for _, wp := range raw.Panes {
		in.panes = append(in.panes, Pane{
			pane: wp.Pane.v, program: wp.Program, cwd: wp.Cwd, title: wp.Title, working: wp.Working, quietMS: wp.QuietMS,
		})
	}
	for _, wc := range raw.Clients {
		in.clients = append(in.clients, ClientRef{kind: wc.Kind, window: wc.Window})
	}
	return in, nil
}

// Proc is a process of a block.
type Proc struct {
	pid  int
	name string
	argv []string
	cwd  string
}

func (p *Proc) Pid() int       { return p.pid }
func (p *Proc) Name() string   { return p.name }
func (p *Proc) Argv() []string { return p.argv }
func (p *Proc) Cwd() string    { return p.cwd }

// Process is `tern process`: the block's own program (child, usually a shell) and the program in its foreground.
type Process struct {
	pane       string
	child      *Proc
	group      int
	foreground *Proc
}

func (p *Process) Pane() string      { return p.pane }
func (p *Process) Child() *Proc      { return p.child }
func (p *Process) Group() int        { return p.group }
func (p *Process) Foreground() *Proc { return p.foreground }

type wireProc struct {
	Pid  int      `json:"pid"`
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
}

func (w *wireProc) toProc() *Proc {
	if w == nil {
		return nil
	}
	return &Proc{pid: w.Pid, name: w.Name, argv: w.Argv, cwd: w.Cwd}
}

type wireProcess struct {
	Pane       jsonID    `json:"pane"`
	Child      *wireProc `json:"child"`
	Group      int       `json:"group"`
	Foreground *wireProc `json:"foreground"`
}

// Process is a block's processes.
func (c *Client) Process(ctx context.Context, window, block string) (*Process, error) {
	out, err := c.call(ctx, window, "process", block, "--json")
	if err != nil {
		return nil, err
	}
	var raw wireProcess
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("tern process: %w", err)
	}
	return &Process{
		pane:       raw.Pane.v,
		child:      raw.Child.toProc(),
		group:      raw.Group,
		foreground: raw.Foreground.toProc(),
	}, nil
}

// Capture is a block's screen as text, with its colors as ANSI escapes when ansi is set, from its scrollback on when
// scrollback is set.
func (c *Client) Capture(ctx context.Context, window, block string, ansi, scrollback bool) (string, error) {
	args := []string{"capture", block}
	if ansi {
		args = append(args, "--ansi")
	}
	if scrollback {
		args = append(args, "--scrollback")
	}
	out, err := c.call(ctx, window, args...)
	return string(out), err
}

// Keys presses keys in a block; Tern takes Persona's spelling ("enter", "esc", "shift+tab", "ctrl+u", "up",
// "backspace"…) as is.
func (c *Client) Keys(ctx context.Context, window, block string, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := c.call(ctx, window, append([]string{"send", block, "keys"}, keys...)...)
	return err
}

// Text types text into a block as keystrokes, without enter.
func (c *Client) Text(ctx context.Context, window, block, text string) error {
	_, err := c.call(ctx, window, "send", block, "text", text)
	return err
}

// Paste pastes text into a block (a bracketed paste when its program asked for one), without enter.
func (c *Client) Paste(ctx context.Context, window, block, text string) error {
	_, err := c.call(ctx, window, "send", block, "paste", text)
	return err
}

// RunCommand types command into a block and presses enter.
func (c *Client) RunCommand(ctx context.Context, window, block, command string) error {
	_, err := c.call(ctx, window, "run", block, command)
	return err
}

// Created is what `tern new … --json` opened.
type Created struct {
	session string
	tab     string
	block   string
}

func (cr *Created) Session() string { return cr.session }
func (cr *Created) Tab() string     { return cr.tab }
func (cr *Created) Block() string   { return cr.block }

type wireCreated struct {
	Session jsonID `json:"session"`
	Tab     jsonID `json:"tab"`
	Block   jsonID `json:"block"`
}

// NewSession opens a session called name with one tab in cwd running the user's shell. It is not shown: no window
// switches to it.
func (c *Client) NewSession(ctx context.Context, window, name, cwd string) (*Created, error) {
	return c.created(ctx, window, "new", "session", name, "--cwd", cwd, "--json")
}

// NewTab opens a tab in session with one block in cwd running the user's shell.
func (c *Client) NewTab(ctx context.Context, window, session, cwd string) (*Created, error) {
	return c.created(ctx, window, "new", "tab", session, "--cwd", cwd, "--json")
}

func (c *Client) created(ctx context.Context, window string, args ...string) (*Created, error) {
	out, err := c.call(ctx, window, args...)
	if err != nil {
		return nil, err
	}
	var raw wireCreated
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("tern %s: %w", strings.Join(args[:2], " "), err)
	}
	if raw.Block.v == "" {
		return nil, fmt.Errorf("tern %s: no block in %q", strings.Join(args[:2], " "), bytes.TrimSpace(out))
	}
	return &Created{session: raw.Session.v, tab: raw.Tab.v, block: raw.Block.v}, nil
}

// Close closes a block (its tab with it when it was the tab's only block).
func (c *Client) Close(ctx context.Context, window, block string) error {
	_, err := c.call(ctx, window, "close", block)
	return err
}

// KillSession ends a session with everything in it.
func (c *Client) KillSession(ctx context.Context, window, session string) error {
	_, err := c.call(ctx, window, "kill", "session", session)
	return err
}

// Rename names a session (target a session id) or the tab of a block (target a block id).
func (c *Client) Rename(ctx context.Context, window, target, name string) error {
	_, err := c.call(ctx, window, "rename", target, name)
	return err
}

// Event is one line of `tern events`: name names it ("pane_spawned", "layout_changed", "title_changed"…), pane the
// pane it is about when it is about one.
type Event struct {
	name string
	pane string
}

func (e Event) Name() string { return e.name }
func (e Event) Pane() string { return e.pane }

type wireEvent struct {
	Event string `json:"event"`
	Pane  jsonID `json:"pane"`
}

// stream is a running `tern events`: its output, and the wait for its end (with its standard error in the error).
type stream struct {
	out  *bufio.Scanner
	stop func()
	wait func() error
}

func startStream(ctx context.Context, bin string, args ...string) (stream, error) {
	sctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(sctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return stream{}, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return stream{}, err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return stream{out: sc, stop: cancel, wait: func() error {
		defer cancel()
		err := cmd.Wait()
		if msg := strings.TrimSpace(stderr.String()); err != nil && msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}}, nil
}

// Events streams the events named in kinds (all when empty) to fn until ctx ends or tern stops, and returns why it
// stopped. live is called once the stream has started.
func (c *Client) Events(ctx context.Context, kinds []string, live func(), fn func(Event)) error {
	bin := c.Bin()
	if bin == "" {
		return ErrNotInstalled
	}
	args := windowArgs("", "events")
	if len(kinds) > 0 {
		args = append(args, "--filter", strings.Join(kinds, ","))
	}
	s, err := c.stream(ctx, bin, args...)
	if err != nil {
		return err
	}
	// tern says nothing when a stream starts: it counts as live once it has run a moment without failing (a Tern that
	// is not running ends it at once), or at its first event. Serialize the live callback against stream exit so an
	// already-fired timer callback never runs after Events returns.
	var (
		liveMu  sync.Mutex
		lived   bool
		stopped bool
	)
	goLive := func() {
		liveMu.Lock()
		defer liveMu.Unlock()
		if stopped || lived {
			return
		}
		lived = true
		if live != nil {
			live()
		}
	}
	timer := time.AfterFunc(streamLiveAfter, goLive)
	stopLive := func() {
		timer.Stop()
		liveMu.Lock()
		stopped = true
		liveMu.Unlock()
	}
	defer stopLive()
	for s.out.Scan() {
		goLive()
		var raw wireEvent
		if json.Unmarshal(s.out.Bytes(), &raw) == nil && raw.Event != "" {
			fn(Event{name: raw.Event, pane: raw.Pane.v})
		}
	}
	stopLive()
	scanErr := s.out.Err()
	if scanErr != nil && s.stop != nil {
		s.stop()
	}
	err = s.wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanErr != nil {
		return scanErr
	}
	return classify(err)
}
