package node

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/claudeplugin"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
	"github.com/nwverse/persona/server/internal/sessionexec"
)

// Claude Code asks every session of a config directory that was already open when a plugin was first installed there
// whether to turn it on (2.1.337):
//
//	Turn on the plugin persona@persona?
//	It was installed while this session was open. This reloads your plugins, as /reload-plugins does.
//	❯ 1. Not now
//	  2. Turn it on
//	  3. Chat about this
//
// No hook is asked; the Agent in the session waits until someone answers in its terminal (#24458). For the plugin this
// build carries, installed by the resident node's keeper or `persona-link plugin install` (claudeplugin.go), the
// resident node answers "Turn it on" itself in the terminals it drives (#24553), and only when all of these hold;
// anything unclear presses nothing and leaves the question for a person:
//
//   - the screen shows exactly that question for exactly this build's plugin (pluginAskKeys), and still does when it
//     is read again right before the key goes;
//   - the session is a Claude Code pane the node lists in an engine whose screens it reads, not on Claude's agents
//     list, and one Persona shows: with only Persona-started sessions shown, one Persona started (pluginAskSession);
//   - the config directory the session's own claude runs with has that plugin turned on at the bundled version, read
//     from the node's own folder, which holds exactly the bundled build (claudeplugin.Manager.Owns).
//
// The screens are the ones the node reads anyway for a resting Claude's dialog (dialogstatus.go readDialog); a pane its
// host calls blocked, which that read skips, is read for this question alone (lookForPluginAsk). Sessions in a plain
// terminal or the desktop app are never reached. The keeper's automatic first install (claudeplugin.Manager.InUse)
// waits only for sessions this cannot answer (claudeConfigDirInUse).

const (
	// pluginAskMark is in every screen that can show the question: the only screens parsed for it.
	pluginAskMark = "installed while this session was open"
	// pluginAskQuestion and pluginAskBody are the question for one plugin, with nothing updated along with it
	// ("Turning it on also updates …"), as Claude Code 2.1.337 asks it.
	pluginAskQuestion = "Turn on the plugin %s?"
	pluginAskBody     = "It was installed while this session was open. This reloads your plugins, as /reload-plugins does."
	pluginAskHeader   = "Plugins"
)

// pluginAskAgain: how soon the same question in the same pane is taken up again, after a check that did not hold (a
// check may run while the keeper is still installing) or keys that did not close it.
const pluginAskAgain = 30 * time.Second

// pluginAskWait bounds one answer: the session check, Owns (two CLI commands under the check lock, which waits for a
// check under way) and the keys.
const pluginAskWait = 3 * time.Minute

// pluginAskForget: a pane not looked at for this long is forgotten.
const pluginAskForget = 10 * time.Minute

// pluginAskKeys are the keys that answer "Turn it on" to Claude Code's question about plugin id (its number, 2, which
// picks a choice of its question picker as a card's answer does), nil when d is not exactly that question: its header
// (when drawn) "Plugins", the question and its one sentence word for word (wrapped rows joined), the choices "Not now"
// and "Turn it on" with no detail, at most "Chat about this" after them, and the cursor on one of them. Nothing else
// may be on it: no command, warning, steps, check boxes, review or free-text field.
func pluginAskKeys(d *screen.Dialog, id string) []string {
	if d == nil || id == "" || d.Cursor == "" || d.Multi || len(d.Steps) > 0 || d.Review || d.Incomplete ||
		d.Command != "" || d.CommandCut || d.Warning != "" || d.Description != "" {
		return nil
	}
	if d.Header != "" && d.Header != pluginAskHeader {
		return nil
	}
	if strings.Join(strings.Fields(d.Question+" "+d.Detail), " ") != fmt.Sprintf(pluginAskQuestion, id)+" "+pluginAskBody {
		return nil
	}
	opts := d.Options
	chat := len(opts) == 3 && opts[2].Kind == screen.KindChat
	if chat {
		opts = opts[:2]
	}
	if len(opts) != 2 {
		return nil
	}
	no, yes := opts[0], opts[1]
	// The parser takes the choice above "Chat about this" for AskUserQuestion's free-text field showing typed text
	// (screen.typedOption): this question has no such field, so that text is the choice's own label.
	if chat && yes.Kind == screen.KindTypeSomething {
		yes.Label, yes.Kind, yes.Text = yes.Text, "", ""
	}
	if no.Label != "Not now" || yes.Label != "Turn it on" {
		return nil
	}
	for _, o := range []screen.Option{no, yes} {
		if o.Kind != "" || o.Detail != "" || o.Checked || o.Text != "" {
			return nil
		}
	}
	if !slices.ContainsFunc(d.Options, func(o screen.Option) bool { return o.Key == d.Cursor }) || !slices.Equal(yes.Keys, []string{"2"}) {
		return nil
	}
	return []string{"2"}
}

// pluginAskKeeper is what the answer needs of the keeper (claudeplugin.Keeper).
type pluginAskKeeper interface {
	PluginID() string
	Owns(ctx context.Context, id, dir string) (bool, string)
}

// pluginAsks is the node's state for the question, per pane.
type pluginAsks struct {
	mu    sync.Mutex
	panes map[string]*pluginAskPane
	// keeper and configDir stand in for the resident keeper and a claude's own environment in tests; nil in a node.
	keeper    pluginAskKeeper
	configDir func(pid int) (string, bool)
}

type pluginAskPane struct {
	touched time.Time
	looking bool      // a read for the question alone is under way
	looked  time.Time // when the last one started
	busy    bool      // an answer is under way
	rev     string    // the question last taken up here
	at      time.Time // when that ended
	why     string    // why it was left for a person then ("" when answered): logged when it changes
}

// pane is p's state for pane, made when missing; the panes not touched for pluginAskForget go. Callers hold p.mu.
func (p *pluginAsks) pane(pane string, now time.Time) *pluginAskPane {
	if p.panes == nil {
		p.panes = map[string]*pluginAskPane{}
	}
	for k, s := range p.panes {
		if k != pane && !s.busy && !s.looking && now.Sub(s.touched) > pluginAskForget {
			delete(p.panes, k)
		}
	}
	s := p.panes[pane]
	if s == nil {
		s = &pluginAskPane{}
		p.panes[pane] = s
	}
	s.touched = now
	return s
}

// begin takes the question rev in pane up, false when it is being answered or was taken up within pluginAskAgain.
func (p *pluginAsks) begin(pane, rev string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.pane(pane, now)
	if s.busy || s.rev == rev && now.Sub(s.at) < pluginAskAgain {
		return false
	}
	s.busy = true
	return true
}

// end records how the question rev in pane was left: why "" answered, else why not. changed says whether why differs
// from the last time (the log says each reason once).
func (p *pluginAsks) end(pane, rev, why string, now time.Time) (changed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.pane(pane, now)
	changed = s.rev != rev || s.why != why
	s.busy, s.rev, s.at, s.why = false, rev, now, why
	return changed
}

// due starts a read of pane for the question alone, false when one is under way or started within paneDialogEvery.
func (p *pluginAsks) due(pane string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.pane(pane, now)
	if s.looking || now.Sub(s.looked) < paneDialogEvery {
		return false
	}
	s.looking, s.looked = true, now
	return true
}

func (p *pluginAsks) doneLooking(pane string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.panes[pane]; s != nil {
		s.looking = false
	}
}

// pluginAskKeeper is the keeper the answer checks with, nil in a node that keeps no plugin (not resident).
func (n *Node) pluginAskKeeper() pluginAskKeeper {
	if k := n.pluginAsks.keeper; k != nil {
		return k
	}
	if k := claudePluginKeeper.Load(); k != nil {
		return k
	}
	return nil
}

// screenPolledPane: pane is in an engine whose screens the node reads and types into for a dialog (restingClaude).
func screenPolledPane(pane string) bool {
	k := host.ParsePane(pane).Kind
	return k == host.Herdr || k == host.HerdrCore || k == host.Tern || k == host.Rex || k == host.Orca
}

// seePluginAsk looks at a screen read from pane, session id's, for the question: when it shows exactly that question
// for this build's plugin, the answer is worked out in the background (answerPluginAsk).
func (n *Node) seePluginAsk(id, pane, text string) {
	if !strings.Contains(text, pluginAskMark) {
		return
	}
	k := n.pluginAskKeeper()
	if k == nil {
		return
	}
	plugin := k.PluginID()
	d := screen.ParseDialog(text)
	keys := pluginAskKeys(d, plugin)
	rev := ""
	if d != nil {
		rev = d.Rev
	}
	now := time.Now()
	if !n.pluginAsks.begin(pane, rev, now) {
		return
	}
	if keys == nil {
		if n.pluginAsks.end(pane, rev, "not exactly the question for "+plugin, now) {
			n.logf("claude plugin: session %s (pane %s) shows a plugin question that is not exactly the one for %s; left for a person", id, pane, plugin)
		}
		return
	}
	go n.answerPluginAsk(id, pane, rev, keys, k, plugin)
}

// answerPluginAsk checks the session and the plugin, reads the screen again and presses keys when it still shows the
// same question.
func (n *Node) answerPluginAsk(id, pane, rev string, keys []string, k pluginAskKeeper, plugin string) {
	ctx, cancel := context.WithTimeout(context.Background(), pluginAskWait)
	defer cancel()
	why := ""
	defer func() {
		if n.pluginAsks.end(pane, rev, why, time.Now()) && why != "" {
			n.logf("claude plugin: session %s (pane %s) asks to turn %s on; left for a person: %s", id, pane, plugin, why)
		}
	}()
	listed, pid, dir, w := n.pluginAskSession(id)
	switch {
	case w != "":
		why = w
		return
	case listed != pane:
		why = "the question is in pane " + pane + ", the session in " + listed
		return
	}
	if ok, w := k.Owns(ctx, plugin, dir); !ok {
		why = w
		return
	}
	text, err := n.dialogScreen(ctx, pane)
	if err != nil {
		why = "the screen could not be read again: " + err.Error()
		return
	}
	d := screen.ParseDialog(text)
	if d == nil || d.Rev != rev || !slices.Equal(pluginAskKeys(d, plugin), keys) {
		why = "the question changed before the answer"
		return
	}
	if err := n.sendKeys(ctx, pane, keys...); err != nil {
		why = "the keys did not go: " + err.Error()
		return
	}
	n.forgetDialog(pane)
	if n.events != nil {
		n.events.poke(true)
	}
	n.logf("claude plugin: turned %s on in session %s (pane %s, config directory %s, claude %d): Claude Code asked because it was installed while the session was open",
		plugin, id, pane, dir, pid)
}

// pluginAskSession checks that session id is one whose plugin question the node answers, and returns its pane, the
// pid of the one live claude running it and that claude's config directory; why says what did not hold.
func (n *Node) pluginAskSession(id string) (pane string, pid int, dir, why string) {
	n.mu.Lock()
	a, ok := n.agents[id]
	onList := n.onAgentsList[id]
	n.mu.Unlock()
	switch {
	case !ok || a.Agent != "claude" || a.PaneID == "":
		return "", 0, "", "not a Claude Code pane the node lists"
	case !screenPolledPane(a.PaneID):
		return "", 0, "", "its terminal is not one whose screen the node reads"
	case onList:
		return "", 0, "", "it is on Claude's agents list"
	case n.personaStartedSessionsOnly.Load() && !n.startedByPersona(&proto.Session{SessionID: id}):
		return "", 0, "", "Persona shows only the sessions it started"
	}
	run, ok := n.sessionRun(id)
	if !ok || run.PID <= 0 {
		return "", 0, "", "no single live claude runs it"
	}
	if run.Start != "" && procStartMark(run.PID) != run.Start {
		return "", 0, "", "its claude has exited"
	}
	dir, ok = n.pluginAskConfigDir(run.PID)
	if !ok {
		return "", 0, "", "its claude's config directory is unknown"
	}
	return a.PaneID, run.PID, dir, ""
}

// pluginAskConfigDir is the config directory claude pid runs with: its CLAUDE_CONFIG_DIR, else ~/.claude. false when its
// environment was not read (Windows keeps only the claudes that set a variable).
func (n *Node) pluginAskConfigDir(pid int) (string, bool) {
	if f := n.pluginAsks.configDir; f != nil {
		return f(pid)
	}
	pe, ok := scanClaudeProcesses()[pid]
	if !ok {
		return "", false
	}
	if pe.ConfigDir == "" {
		return filepath.Join(n.home, ".claude"), true
	}
	return proto.ExpandHome(pe.ConfigDir, n.home), true
}

// lookForPluginAsk reads a Claude pane its host calls blocked for the question alone (the dialog read skips such
// panes), at most every paneDialogEvery, in the background.
func (n *Node) lookForPluginAsk(id string, a host.Agent) {
	if a.Agent != "claude" || !screenPolledPane(a.PaneID) || n.pluginAskKeeper() == nil || !n.pluginAsks.due(a.PaneID, time.Now()) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		text, err := n.dialogScreen(ctx, a.PaneID)
		cancel()
		n.pluginAsks.doneLooking(a.PaneID)
		if err == nil {
			n.seePluginAsk(id, a.PaneID, text)
		}
	}()
}

// pluginAskNode is the resident Node serving now (watchClaudePlugin): the one whose panes the keeper's InUse asks
// about. nil while none serves.
var pluginAskNode sessionexec.ConnectionRef[func(int) bool]

// answersPluginAsk: claude pid runs a session the serving resident node would answer the question for.
func answersPluginAsk(pid int) bool {
	n := pluginAskNode.Load()
	return n != nil && n(pid)
}

func (n *Node) answersPluginAskFor(pid int) bool {
	n.mu.Lock()
	var ids []string
	for id, a := range n.agents {
		if a.Agent == "claude" {
			ids = append(ids, id)
		}
	}
	n.mu.Unlock()
	for _, id := range ids {
		if run, ok := n.sessionRun(id); ok && run.PID == pid {
			_, runs, _, why := n.pluginAskSession(id)
			return why == "" && runs == pid
		}
	}
	return false
}

var _ pluginAskKeeper = (*claudeplugin.Keeper)(nil)
