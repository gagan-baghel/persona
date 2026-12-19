package assistant

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/screencard"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/screen"
)

// ---- screen cards ----

// canReadBlockedScreen says whether a blocked session has a terminal pane Persona can read a screen dialog and press
// keys into. Legacy rows (no source kind) predate the capability field and always had a terminal; every other source
// advertises one explicitly.
func canReadBlockedScreen(sess proto.Session) bool {
	// Legacy sessions have a terminal. Other sources advertise one explicitly.
	return sess.Status == proto.StatusBlocked && (sess.SourceKind == "" || sess.Capabilities != nil && sess.Capabilities.Terminal)
}

// canProbeReadOnlyHeld says whether a blocked Claude session runs in a surface with no readable terminal pane (the
// desktop app or an IDE extension, #25972). Its only screen-card signal is the node's transcript-backed read-only
// held payload; createScreenInteraction probes session.screen and makes a card only when that payload is present, so
// ordinary blocked states (end-of-turn questions, plugin permissions) create no placeholder card.
func canProbeReadOnlyHeld(sess proto.Session) bool {
	return sess.Status == proto.StatusBlocked && sess.Agent == "claude" && sess.PaneID == "" &&
		sess.SourceKind != "" && !(sess.Capabilities != nil && sess.Capabilities.Terminal)
}

// canCreateScreenCard is the admission predicate for createScreenInteraction: a readable pane dialog, or a pane-less
// Claude that may carry the read-only held card (#25972).
func canCreateScreenCard(sess proto.Session) bool {
	return canReadBlockedScreen(sess) || canProbeReadOnlyHeld(sess)
}

// syncScreenAfterHookExpiry checks the session the expired card covered. It can stay blocked without a new status
// event. The screen read and the checks for a newer card or user handback are shared with the session-list path.
func (s *Service) syncScreenAfterHookExpiry(machine, session string) {
	if sess, ok := s.nodeSession(machine, session); ok && canReadBlockedScreen(sess) {
		go s.createScreenInteraction(machine, sess)
	}
}

// syncScreenInteractions turns blocked agents without a hook-driven interaction into "screen" interactions
// (folder trust, model pickers, any TUI dialog hooks cannot see), and clears them once the agent moves on. Pane-less
// Claude sessions (desktop app / IDE, #25972) are probed too, but createScreenInteraction makes their card only from
// the node's transcript-backed read-only held payload.
func (s *Service) syncScreenInteractions(machine string, list []proto.Session) {
	blocked := map[string]proto.Session{}
	for _, sess := range list {
		switch {
		case canReadBlockedScreen(sess), canProbeReadOnlyHeld(sess):
			// Both kinds own a screen card: the readable pane dialog, or the pane-less Claude's transcript-backed
			// read-only held card (#25972). Including the latter in the cleanup set withdraws its card when the
			// session leaves blocked or the machine's list drops it.
			blocked[sess.SessionID] = sess
		}
	}
	s.fleet.mu.Lock()
	now := time.Now()
	for k, a := range s.fleet.screenAnswered {
		if _, still := blocked[a.session]; a.machine == machine && !still || !a.until.IsZero() && now.After(a.until) {
			delete(s.fleet.screenAnswered, k)
		}
	}
	for k, g := range s.fleet.screenHandedBack {
		if _, still := blocked[g.session]; g.machine == machine && !still || now.Sub(g.at) > screenHandedBackFor {
			delete(s.fleet.screenHandedBack, k)
		}
	}
	for id, g := range s.fleet.screenDetached {
		// Too old, or the agent moved on while its node was away (anything but blocked, or unknown while the node is
		// gone): the same dialog asked later is a new question (screenBackLocked).
		if now.Sub(g.at) > resumeGrace || g.machine == machine && slices.ContainsFunc(list, func(sess proto.Session) bool {
			return sess.SessionID == g.session && sess.Status != proto.StatusBlocked && sess.Status != proto.StatusUnknown
		}) {
			delete(s.fleet.screenDetached, id)
		}
	}
	var stale []*pending
	hasHook := map[string]bool{}
	for id, p := range s.fleet.interactions {
		if p.ix.MachineID != machine {
			continue
		}
		if p.ix.Kind == proto.IxScreen {
			sess, still := blocked[p.ix.SessionID]
			if !still {
				delete(s.fleet.interactions, id)
				stale = append(stale, p)
			}
			if sess.Agent != "codex" {
				hasHook[p.ix.SessionID] = true
			}
		} else if coversScreen(p) && !screencard.NativePermission(p.ix) {
			hasHook[p.ix.SessionID] = true
		}
	}
	s.fleet.mu.Unlock()
	for _, p := range stale {
		s.finishScreen(p)
	}
	for sid, sess := range blocked {
		if hasHook[sid] {
			continue
		}
		go s.createScreenInteraction(machine, sess)
	}
}

func (s *Service) createScreenInteraction(machine string, sess proto.Session) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Hook dialogs flip the agent to blocked a moment before the hook reaches us; give them a head start. A Codex
	// node reads its approvals off the screen once a second: a little longer. A Claude Code without Persona's hooks
	// (the user's own profile) asks only on the screen: its card is made at once (#751).
	if wait := screenCardWait(sess, s.hasHooks(machine, sess)); wait > 0 {
		time.Sleep(wait)
	}
	cur, ok := s.nodeSession(machine, sess.SessionID)
	if !ok || !canCreateScreenCard(cur) {
		return
	}
	s.fleet.mu.Lock()
	var observed *pending
	for _, p := range s.fleet.interactions {
		if p.ix.Kind == proto.IxScreen && p.ix.MachineID == machine && p.ix.SessionID == sess.SessionID {
			observed = p
			break
		}
	}
	s.fleet.mu.Unlock()
	text, d, owned, err := s.screenDialog(ctx, machine, sess.SessionID)
	if err != nil {
		return
	}
	if latest, found := s.nodeSession(machine, cur.SessionID); !found || !canCreateScreenCard(latest) || latest.PaneID != cur.PaneID {
		return
	}
	if d == nil && !canReadBlockedScreen(cur) {
		// A pane-less desktop/IDE Claude was probed for its transcript-backed held payload (#25972) and none is
		// present: its ordinary blocked states (end-of-turn question, plugin permission) have their own cards or
		// rows, and must not get an empty screen placeholder here.
		return
	}
	ix := screencard.CleanTitle(screencard.Interaction(machine, cur, text, d, time.Now().UTC()))
	id := ix.ID
	ix.DecisionClass = screenDecisionClass(ix)
	var approval *screen.CodexApprovalDialog
	var rows map[string]*proto.Session
	idle := d == nil && screen.LimitAutoContinue(text) // Claude Code waits out its usage limit and goes on by itself
	if cur.Agent == "codex" {
		view := screen.ReadCodex(text)
		idle = idle || view.View == screen.CodexComposer && d == nil
		if view.Approval.Native() && !owned {
			approval = view.Approval
			list, _ := s.nodeSessions(machine, nil, false)
			rows = screencard.SessionIndex(list)
		}
	}
	s.fleet.mu.Lock()
	for _, p := range s.fleet.interactions {
		if !owned && screencard.NativePermission(p.ix) {
			owned = screencard.CoversApproval(p.ix, ix, approval, rows)
		}
	}
	if observed != nil && s.fleet.interactions[observed.ix.ID] == observed {
		stale := idle || d != nil && observed.ix.ID != id && screen.NativeCodexApproval(observed.ix.Screen) != nil
		if owned || stale {
			delete(s.fleet.interactions, observed.ix.ID)
			defer s.finishScreen(observed)
		}
	}
	if owned || idle { // nothing asks: no card, and none kept from before
		s.fleet.mu.Unlock()
		return
	}
	if s.screenHandedBackLocked(machine, sess.SessionID, id, d != nil) {
		s.fleet.mu.Unlock()
		return
	}
	s.screenMovedOnLocked(machine, sess.SessionID, id)
	if hold, retryIn := s.screenJustAnsweredLocked(id, time.Now()); hold {
		s.fleet.mu.Unlock()
		if retryIn > 0 {
			s.retryScreenAfterQuiet(machine, sess.SessionID, retryIn)
		}
		return
	}
	asking := false
	for _, p := range s.fleet.interactions {
		if p.ix.MachineID == machine && p.ix.SessionID == sess.SessionID {
			if p.ix.Kind == proto.IxScreen || coversScreen(p) && !screencard.NativePermission(p.ix) {
				s.fleet.mu.Unlock()
				return
			}
			asking = true
		}
	}
	if asking && d == nil && !ix.TerminalOnly { // only a question's input box on screen: its card says it all
		s.fleet.mu.Unlock()
		return
	}
	back, rang, told := s.screenBackLocked(machine, sess.SessionID, id, d != nil, time.Now())
	// Back from a detach: its predecessor's ring is carried (announced), and whether it was the user's (told).
	p := &pending{ix: ix, announced: rang || !back && d != nil, told: told, local: func(_ context.Context, r proto.Resolution) error {
		if ix.TerminalOnly {
			return errCodexTerminalReview
		}
		if r.Dismiss {
			return nil
		}
		params, err := screencard.Answer(sess.SessionID, d, r)
		if err != nil {
			s.forgetScreenAnswer(ix) // nothing pressed: the dialog is the same question still
			return err
		}
		kctx, kcancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer kcancel()
		err = s.nodeCall(kctx, machine, "session.keys", params, nil)
		var re *rpc.Error
		errors.As(err, &re)
		if re != nil && re.Code == screen.PromptChanged {
			// Both revisions and what the node read, from a node that says so (#5538).
			s.logf("[%s] screen card %s: prompt_changed, the node read %s", machine, id, re.Data)
			s.forgetScreenAnswer(ix)                    // nothing pressed
			go s.createScreenInteraction(machine, sess) // the card for what is on screen now
			return err
		}
		s.settleScreenAnswer(ix, re != nil && re.Code == "codex_read_only")
		if err == nil {
			go s.recheckScreen(machine, sess.SessionID, ix.ID)
			if d != nil && d.Held != nil && d.Held.FromSession != "" && r.Option == d.Held.Deny { // declined: the sender is told (#25941)
				go s.relayOrQueue(context.Background(), d.Held.FromSession, heldDeclined(s.hello(context.Background()).Locale, sess, d.Held.HeldSend))
			}
		}
		return err
	}}
	s.ixMapLocked()[id] = p
	s.fleet.mu.Unlock()
	s.record(ix)
	s.fleet.mu.Lock()
	current := s.fleet.interactions[id] == p
	s.fleet.mu.Unlock()
	if !current {
		return
	}
	if ix.TerminalOnly {
		s.tellApps(ix)
		return
	}
	if back && !told && supervisedScreen(ix) && s.restoreRoute(ctx, ix) {
		return // Reconnecting a terminal must not lose a question held by its supervisor.
	}
	if back || d == nil {
		s.show(ix) // back: pushed before the node's connection ended (#4252); no dialog: the real card rings later (#4450)
		if back {
			go s.larkModule().AskBack(ix, resumeGrace)
		}
	} else {
		s.announce(ix)
	}
	if d == nil {
		s.fleet.mu.Lock()
		if s.runCtx().Err() == nil {
			s.fleet.upgrades.Add(1)
			go func() {
				defer s.fleet.upgrades.Done()
				s.upgradeScreenCard(machine, sess.SessionID, id, p)
			}()
		}
		s.fleet.mu.Unlock()
	}
}

func (s *Service) finishScreen(p *pending) {
	if err := s.recordEndOccurrenceStrictBy(p.ix, "cancelled", db.EndedByCleared,
		&proto.Resolution{Dismiss: true, Reason: proto.DismissedCleared}); err != nil {
		s.logf("record screen card withdrawal: %v", err)
	}
	s.finishLogicalInteractionRoute(p.ix.ID)
	s.finished(p)
}

// screenGone is a screen card its node's connection ended while it was open (cancelMachineInteractions).
type screenGone struct {
	machine, session string
	at               time.Time
	announced        bool // the card had rung (pending.announced)
	told             bool // the card was the user's (pending.told): only this one card back takes it over
}

// screenBackLocked: card id is a screen card whose node's connection ended within resumeGrace, read again off the same
// dialog now that the node is back. Its push went out already, so it comes back without ringing the phone a second
// time (#4252), as a Codex card a reconnected node lists again does; the mark is used up. A card read before the
// dialog is drawn (no dialog: a half-drawn screen right after the reconnect) is that card too while the session has a
// mark, which it leaves for the card upgradeScreenCard makes once the dialog shows. announced is whether the card
// matched had rung: a placeholder (#4450) detached inside its window had not, and still rings once (#4979). told is
// whether it was the user's (pending.told, not announced: that is set before the ring goes out), and only for card id
// itself back (its mark used up), never one matched by its session. Callers hold s.fleet.mu.
func (s *Service) screenBackLocked(machine, session, id string, dialog bool, now time.Time) (back, announced, told bool) {
	for k, g := range s.fleet.screenDetached {
		if now.Sub(g.at) > resumeGrace {
			delete(s.fleet.screenDetached, k)
		}
	}
	if g, ok := s.fleet.screenDetached[id]; ok {
		delete(s.fleet.screenDetached, id)
		return true, g.announced, g.told
	}
	if dialog {
		return false, false, false
	}
	for _, g := range s.fleet.screenDetached {
		if g.machine == machine && g.session == session {
			return true, g.announced, false
		}
	}
	return false, false, false
}

// screenUpgradeEvery: how often, and screenUpgradeFor how long, a screen card made without a dialog it could read
// looks at the screen again (upgradeScreenCard; fleetBook.upgradeEvery / upgradeFor override them).
const screenUpgradeEvery, screenUpgradeFor = 500 * time.Millisecond, 30 * time.Second

// upgradeScreenCard: the agent may be called blocked before it draws its dialog (Orca does so from its PreToolUse
// hook; on Windows the hooks take seconds before AskUserQuestion's dialog shows), so the card made then has no dialog
// to answer. Look at the screen again; once a dialog shows, its card replaces this one. The loop is pinned to its own
// card generation (p), so after blocked -> working -> blocked a placeholder reusing this id belongs to a newer card.
// Failed reads cost one more poll; the last poll past the window rings the unreadable card once, unless it rang
// already (p.announced: a reconnect-back card whose predecessor rang before the detach, #4252/#4979).
func (s *Service) upgradeScreenCard(machine, session, id string, p *pending) {
	every, span := cmp.Or(s.fleet.upgradeEvery, screenUpgradeEvery), cmp.Or(s.fleet.upgradeFor, screenUpgradeFor)
	end := time.Now().Add(span)
	runCtx := s.runCtx()
	for {
		timer := time.NewTimer(every)
		select {
		case <-runCtx.Done():
			timer.Stop()
			s.ringScreenUpgradeIfDue(id, p, end)
			return
		case <-timer.C:
		}
		cur, ok := s.nodeSession(machine, session)
		if !ok || cur.Status != proto.StatusBlocked {
			return
		}
		s.fleet.mu.Lock()
		still := s.fleet.interactions[id] == p
		s.fleet.mu.Unlock()
		if !still {
			return
		}
		ctx, cancel := context.WithTimeout(runCtx, 5*time.Second)
		text, d, owned, err := s.screenDialog(ctx, machine, session)
		cancel()
		if err == nil && (d != nil || owned || screen.LimitAutoContinue(text)) { // a usage-limit wait asks nothing
			s.fleet.mu.Lock()
			same := s.fleet.interactions[id] == p
			if same {
				delete(s.fleet.interactions, id)
				if p.orphaned != nil {
					p.orphaned.Stop()
				}
				p.stopReminderLocked()
			}
			s.fleet.mu.Unlock()
			if same {
				s.finishScreen(p)
				if !owned && d != nil {
					s.createScreenInteraction(machine, cur)
				}
			}
			return
		}
		if s.ringScreenUpgradeIfDue(id, p, end) {
			return
		}
	}
}

// ringScreenUpgradeIfDue finishes an expired polling window, including when cancellation wins the final timer select.
// It reports whether the window is over; only the still-current card that never rang is announced.
func (s *Service) ringScreenUpgradeIfDue(id string, p *pending, end time.Time) bool {
	if time.Now().Before(end) {
		return false
	}
	s.fleet.mu.Lock()
	ring := s.fleet.interactions[id] == p && !p.announced
	p.announced = true
	s.fleet.mu.Unlock()
	if ring {
		s.announce(p.ix)
	}
	return true
}

// screenRecheck: how often, and screenRecheckFor how long, the screen is looked at again after a screen card's
// answer (recheckScreen).
var screenRecheck, screenRecheckFor = 250 * time.Millisecond, 2 * time.Second

// screenAnsweredQuiet: how long after a screen card's answer the same dialog read off the screen is taken for the
// answered one (its keys not landed yet, herdr still calling the agent blocked), not a new question (#4391).
var screenAnsweredQuiet = 5 * time.Second

// answeredScreen holds a card while its answer is in flight and while the keys settle.
type answeredScreen struct {
	machine, session string
	createdAt        time.Time
	until            time.Time // zero while the request is in flight
	retry            bool      // the dialog was observed again and needs a look after the quiet time
}

// screenHandedBackFor: how long a screen card handed back to the computer is remembered at most (its card's own
// lifetime); a session that stays blocked longer, or a machine that never lists again, does not keep it forever.
const screenHandedBackFor = 24 * time.Hour

// handBackScreenLocked preserves a dialog on the computer after dismissal or a permanent control refusal.
// Callers hold s.fleet.mu.
func (s *Service) handBackScreenLocked(ix proto.Interaction) {
	delete(s.fleet.screenAnswered, ix.ID)
	if s.fleet.screenHandedBack == nil {
		s.fleet.screenHandedBack = map[string]screenGone{}
	}
	s.fleet.screenHandedBack[ix.ID] = screenGone{machine: ix.MachineID, session: ix.SessionID, at: time.Now()}
}

// screenHandedBackLocked suppresses the dialog until the agent moves on. A card handed back before its dialog
// could be read is the first dialog drawn after it, as in upgradeScreenCard. Callers hold s.fleet.mu.
func (s *Service) screenHandedBackLocked(machine, session, id string, dialog bool) bool {
	bare := "scr_" + machine + "_" + session
	for k, g := range s.fleet.screenHandedBack {
		if g.machine != machine || g.session != session {
			continue
		}
		delete(s.fleet.screenHandedBack, k)
		switch {
		case k == id:
		case k == bare && dialog: // the half-drawn card handed back: this dialog is it
			g.at = time.Now()
		default: // another question
			continue
		}
		s.fleet.screenHandedBack[id] = g
		return true
	}
	return false
}

// screenMovedOnLocked: machine's session shows something other than screen card keep (another dialog, none, or it
// is no longer blocked): a dialog answered there and read again later is a new question. Callers hold s.fleet.mu.
func (s *Service) screenMovedOnLocked(machine, session, keep string) {
	for k, a := range s.fleet.screenAnswered {
		if a.machine == machine && a.session == session && k != keep {
			delete(s.fleet.screenAnswered, k)
		}
	}
}

// forgetScreenAnswer releases this occurrence's hold when the dialog changed or the answer failed validation.
func (s *Service) forgetScreenAnswer(ix proto.Interaction) {
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	if a, ok := s.fleet.screenAnswered[ix.ID]; ok && a.createdAt.Equal(ix.CreatedAt) {
		delete(s.fleet.screenAnswered, ix.ID)
	}
}

func (s *Service) settleScreenAnswer(ix proto.Interaction, readOnly bool) {
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	a, ok := s.fleet.screenAnswered[ix.ID]
	if !ok || !a.createdAt.Equal(ix.CreatedAt) {
		return
	}
	if readOnly {
		s.handBackScreenLocked(ix)
		return
	}
	a.until = time.Now().Add(screenAnsweredQuiet)
	s.fleet.screenAnswered[ix.ID] = a
	if a.retry {
		s.retryScreenAfterQuiet(ix.MachineID, ix.SessionID, screenAnsweredQuiet)
	}
}

// screenJustAnsweredLocked holds the same dialog until delivery returns and the quiet time elapses.
// Its first repeat schedules a fresh look after that hold. Callers hold s.fleet.mu.
func (s *Service) screenJustAnsweredLocked(id string, now time.Time) (hold bool, retryIn time.Duration) {
	for k, a := range s.fleet.screenAnswered {
		if !a.until.IsZero() && !now.Before(a.until) {
			delete(s.fleet.screenAnswered, k)
		}
	}
	a, ok := s.fleet.screenAnswered[id]
	if !ok {
		return false, 0
	}
	if !a.retry {
		a.retry = true
		s.fleet.screenAnswered[id] = a
		if !a.until.IsZero() {
			return true, a.until.Sub(now)
		}
	}
	return true, 0
}

func (s *Service) retryScreenAfterQuiet(machine, session string, wait time.Duration) {
	time.AfterFunc(wait, func() {
		if cur, ok := s.nodeSession(machine, session); ok && canReadBlockedScreen(cur) {
			s.createScreenInteraction(machine, cur)
		}
	})
}

// recheckScreen: after a screen card's answer the agent may ask again at once (the next question of an
// AskUserQuestion, the next permission) while herdr keeps calling it blocked, so no status change makes that card.
// Look again until a dialog that is not the answered one shows (its card is made), the agent works again (a new
// question then comes with its own change to blocked), or another card is up (#751).
func (s *Service) recheckScreen(machine, session, answered string) {
	for end := time.Now().Add(screenRecheckFor); time.Now().Before(end); {
		time.Sleep(screenRecheck)
		cur, ok := s.nodeSession(machine, session)
		if !ok || cur.Status != proto.StatusBlocked {
			return
		}
		s.fleet.mu.Lock()
		asked := false
		for _, p := range s.fleet.interactions {
			asked = asked || p.ix.MachineID == machine && p.ix.SessionID == session
		}
		s.fleet.mu.Unlock()
		if asked {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, d, owned, err := s.screenDialog(ctx, machine, session)
		cancel()
		if err != nil || owned {
			return
		}
		// No dialog (the screen between two) or the answered one (the keys not landed yet): look again.
		if d != nil && "scr_"+machine+"_"+session+"_"+d.Rev != answered {
			s.createScreenInteraction(machine, cur)
			return
		}
	}
}

// screenDialog reads a session's screen as a screen card shows it ("dialog": a cut prompt read whole, #23323), and the
// dialog on it (screencard.Dialog: its revision is the node's own, the one it will check the answer against). For a
// Claude session with no readable terminal pane (#25972) the node cannot parse a Held-message screen dialog; its
// session.screen fallback instead returns the kept HeldSend (with cause) and a stable "ro…" revision on an empty
// offline read. That becomes a keyless read-only held dialog (no Deliver/Deny), which the web HeldMessageCard draws
// in its "handle it on the computer" form.
func (s *Service) screenDialog(ctx context.Context, machine, session string) (string, *screen.Dialog, bool, error) {
	var scr struct {
		Text  string           `json:"text"`
		Rev   string           `json:"dialog_rev"`
		Owned bool             `json:"codex_approval_owned"`
		Held  *dialogwire.Held `json:"held"`
	}
	if err := s.nodeCall(ctx, machine, "session.screen", map[string]any{"session_id": session, "lines": screen.DialogLines, "dialog": true}, &scr); err != nil {
		return "", nil, false, err
	}
	lang := s.lang(ctx)
	d := screencard.Dialog(scr.Text, scr.Rev, lang)
	if d == nil && scr.Held != nil && scr.Held.Deliver == "" && scr.Held.Deny == "" {
		// Pane-less desktop app / IDE Claude: the node's transcript-backed readonly held projection.
		return scr.Text, screencard.ReadOnlyHeld(*scr.Held, cmp.Or(scr.Rev, "ro"+scr.Held.FromSession), lang), scr.Owned, nil
	}
	var sent *dialogwire.HeldSend
	if scr.Held != nil {
		sent = &scr.Held.HeldSend
	}
	return scr.Text, screencard.WithHeld(d, sent, lang), scr.Owned, nil
}

// screenCardCodexWait and screenCardHookWait are screenCardWait's head starts (TestMain shortens them).
var screenCardCodexWait, screenCardHookWait = 3 * time.Second, 1500 * time.Millisecond

// screenCardWait is how long a blocked session's screen card waits for a card its agent asks for itself.
func screenCardWait(sess proto.Session, hooks bool) time.Duration {
	switch {
	case sess.Agent == "codex" || sess.Agent == "traex":
		return screenCardCodexWait
	case hooks:
		return screenCardHookWait
	}
	return 0
}

// coversScreen: the interaction stands for what the terminal waits on (a hook's, a Codex approval or overlay
// question), so no screen card is made beside it. A Codex async question does not: Codex shows no dialog for it,
// though herdr calls the agent blocked while it is open. Nor does a command waiting for input: it is a task of the
// Agent's, not the Agent's own screen (fleet_ix_command.go).
func coversScreen(p *pending) bool {
	return !(p.codex && (p.ix.ToolName == "request_user_input_async" || p.ix.ToolName == proto.CommandInputTool))
}

// heldDeclined is the notice for the conversation whose message to Agent sess the owner declined on its card (#25941).
func heldDeclined(locale string, sess proto.Session, h dialogwire.HeldSend) relayMsg {
	text := prompts.RenderRelayRefused(prompts.RelayRefused{Language: answerLanguage(locale), Tool: "agent_send", ID: sess.SessionID,
		Title: agentLabel(sess), Code: "owner_declined", Excerpt: clip(oneLine(h.Text), 120)})
	return relayMsg{From: sess.SessionID, FromTitle: agentLabel(sess), Tool: relayRefusedTool, Text: text, At: time.Now().UTC()}
}
