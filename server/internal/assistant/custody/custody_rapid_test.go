package custody_test

// Property and model-based tests for the custody authorization boundary:
// chain shape/order/no-cycle/top-main invariants, the nine-action authorization
// matrix with cross-space and no-relation isolation red lines, and the
// Return/Decision/Notice classification.
//
// An independent reference world (plain maps replayed with the documented
// first-fact-wins rules) computes the expected chain and access decision; the
// real Ledger/Resolve/Authorize must agree across randomized graphs, rooms,
// target-space hints and callers.

import (
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"pgregory.net/rapid"
)

// ---------- small constructors for rapid.T ----------

func rapidConv(t *rapid.T, raw string) custody.ConversationID {
	t.Helper()
	c, f := outcome.Unpack(custody.ParseConversationID(raw))
	if f != nil {
		t.Fatalf("ParseConversationID(%q): %v", raw, f)
	}
	return c
}

func rapidSpace(t *rapid.T, raw string) custody.SpaceID {
	t.Helper()
	s, f := outcome.Unpack(custody.ParseSpaceID(raw))
	if f != nil {
		t.Fatalf("ParseSpaceID(%q): %v", raw, f)
	}
	return s
}

func rapidAgent(t *rapid.T, session string) agentref.Ref {
	t.Helper()
	r, f := outcome.Unpack(agentref.ParseRef("box", session))
	if f != nil {
		t.Fatalf("ParseRef(%q): %v", session, f)
	}
	return r
}

// ---------- reference world model ----------

type refParty struct {
	conv  string
	agent string
}

type refLevel struct {
	kind  string // agent, session, lead, main
	conv  string
	agent string
}

type rapidWorld struct {
	main string

	convs  []string // every conversation id except main
	spaces []string

	// Raw room facts in the exact order handed to NewLedger.
	rooms []rawRoom
	// Replayed first-fact-wins indexes (the same rules NewLedger uses).
	convSpace map[string]string
	leads     map[string]string // space -> lead conversation (main excluded)

	agents []string // every agent session
	links  []rawLink
	// Replayed first-parent-wins index.
	parents map[string]refParty
}

type rawRoom struct {
	conv  string
	space string
	lead  bool
}

type rawLink struct {
	child       string
	parentConv  string // set when the parent is a conversation
	parentAgent string // set when the parent is an agent
}

// shuffleRapid randomizes a slice in place with rapid draws (Fisher-Yates).
func shuffleRapid[T any](t *rapid.T, s []T) {
	for i := len(s) - 1; i > 0; i-- {
		j := rapid.IntRange(0, i).Draw(t, "shuffle")
		s[i], s[j] = s[j], s[i]
	}
}

func drawWorld(t *rapid.T) *rapidWorld {
	w := &rapidWorld{
		main:      "main",
		convSpace: map[string]string{},
		leads:     map[string]string{},
		parents:   map[string]refParty{},
	}

	nConv := rapid.IntRange(1, 8).Draw(t, "convs")
	for i := 0; i < nConv; i++ {
		w.convs = append(w.convs, fmt.Sprintf("c%d", i))
	}
	nSpace := rapid.IntRange(0, 3).Draw(t, "spaces")
	for i := 0; i < nSpace; i++ {
		w.spaces = append(w.spaces, fmt.Sprintf("sp%d", i))
	}
	nAgent := rapid.IntRange(0, 10).Draw(t, "agents")
	for i := 0; i < nAgent; i++ {
		w.agents = append(w.agents, fmt.Sprintf("a%d", i))
	}

	// Rooms: assign each conversation (sometimes main) to a space and seat.
	allConvs := append([]string{w.main}, w.convs...)
	for _, c := range allConvs {
		if len(w.spaces) == 0 || rapid.Bool().Draw(t, "noRoom") {
			continue
		}
		sp := w.spaces[rapid.IntRange(0, len(w.spaces)-1).Draw(t, "roomSpace")]
		lead := rapid.Bool().Draw(t, "seatLead")
		w.rooms = append(w.rooms, rawRoom{conv: c, space: sp, lead: lead})
	}
	// Shuffle room order so first-fact-wins is exercised.
	shuffleRapid(t, w.rooms)
	for _, r := range w.rooms {
		if _, had := w.convSpace[r.conv]; !had {
			w.convSpace[r.conv] = r.space
		}
		if r.lead && r.conv != w.main {
			if _, led := w.leads[r.space]; !led {
				w.leads[r.space] = r.conv
			}
		}
	}

	// Links: each agent gets 1-2 candidate parents (conversation or agent).
	for _, child := range w.agents {
		nLinks := rapid.IntRange(1, 2).Draw(t, "linksPerAgent")
		for k := 0; k < nLinks; k++ {
			l := rawLink{child: child}
			if rapid.Bool().Draw(t, "parentIsAgent") && len(w.agents) > 1 {
				parent := w.agents[rapid.IntRange(0, len(w.agents)-1).Draw(t, "parentAgent")]
				if parent == child {
					// NewLink refuses a self-parent; fall back to a conversation.
					l.parentConv = w.pickConv(t)
				} else {
					l.parentAgent = parent
				}
			} else {
				l.parentConv = w.pickConv(t)
			}
			w.links = append(w.links, l)
		}
	}
	shuffleRapid(t, w.links)
	for _, l := range w.links {
		if _, had := w.parents[l.child]; had {
			continue
		}
		w.parents[l.child] = refParty{conv: l.parentConv, agent: l.parentAgent}
	}
	return w
}

func (w *rapidWorld) pickConv(t *rapid.T) string {
	all := append([]string{w.main}, w.convs...)
	return all[rapid.IntRange(0, len(all)-1).Draw(t, "parentConv")]
}

// buildLedger constructs the production Ledger from the same raw facts.
func (w *rapidWorld) buildLedger(t *rapid.T) custody.Ledger {
	main := rapidConv(t, w.main)
	links := make([]custody.Link, 0, len(w.links))
	for _, l := range w.links {
		child := rapidAgent(t, l.child)
		var parent custody.Party
		if l.parentConv != "" {
			parent = custody.PartyConversation(rapidConv(t, l.parentConv))
		} else {
			parent = custody.PartyAgent(rapidAgent(t, l.parentAgent))
		}
		link, f := outcome.Unpack(custody.NewLink(child, parent))
		if f != nil {
			continue // refused (e.g. self-link); the reference also excludes it
		}
		links = append(links, link)
	}
	rooms := make([]custody.Room, 0, len(w.rooms))
	for _, r := range w.rooms {
		seat := custody.SeatMember()
		if r.lead {
			seat = custody.SeatLead()
		}
		rooms = append(rooms, custody.NewRoom(rapidConv(t, r.conv), rapidSpace(t, r.space), seat))
	}
	return custody.NewLedger(main, links, rooms)
}

// referenceChain is the independent walk over w.parents/w.convSpace/w.leads.
// It returns the ordered levels and whether the chain resolves (false for
// missing parent or a loop).
func (w *rapidWorld) referenceChain(child string) ([]refLevel, bool) {
	start, ok := w.parents[child]
	if !ok {
		return nil, false
	}
	seen := map[string]bool{child: true}
	var agents []string
	cur := start
	for cur.conv == "" {
		a := cur.agent
		if seen[a] {
			return nil, false
		}
		seen[a] = true
		agents = append(agents, a)
		next, has := w.parents[a]
		if !has {
			levels := make([]refLevel, 0, len(agents)+1)
			for _, ag := range agents {
				levels = append(levels, refLevel{kind: "agent", agent: ag})
			}
			levels = append(levels, refLevel{kind: "main", conv: w.main})
			return levels, true
		}
		cur = next
	}

	conv := cur.conv
	var convLevels []refLevel
	if conv == w.main {
		convLevels = []refLevel{{kind: "main", conv: conv}}
	} else {
		sp := w.convSpace[conv]
		lead, led := w.leads[sp]
		switch {
		case led && lead == conv:
			convLevels = []refLevel{{kind: "lead", conv: conv}, {kind: "main", conv: w.main}}
		case led:
			convLevels = []refLevel{
				{kind: "session", conv: conv},
				{kind: "lead", conv: lead},
				{kind: "main", conv: w.main},
			}
		default:
			convLevels = []refLevel{{kind: "session", conv: conv}, {kind: "main", conv: w.main}}
		}
	}
	levels := make([]refLevel, 0, len(agents)+len(convLevels))
	for _, ag := range agents {
		levels = append(levels, refLevel{kind: "agent", agent: ag})
	}
	levels = append(levels, convLevels...)
	return levels, true
}

// coverKeys returns the set of party keys ("c:<id>" / "a:<session>") on chain.
func coverKeys(levels []refLevel) map[string]bool {
	out := map[string]bool{}
	for _, l := range levels {
		switch l.kind {
		case "agent":
			out["a:"+l.agent] = true
		default:
			out["c:"+l.conv] = true
		}
	}
	return out
}

// recLevel records one production level as its domain values (compared directly,
// never via Wire, which only adapters may call).
type recLevel struct {
	kind  string // agent, session, lead, main
	conv  custody.ConversationID
	agent agentref.Ref
}

// chainRecorder records production levels via the public visitor.
type chainRecorder struct{ levels []recLevel }

func (r *chainRecorder) VisitAgent(a agentref.Ref) {
	r.levels = append(r.levels, recLevel{kind: "agent", agent: a})
}
func (r *chainRecorder) VisitSession(c custody.ConversationID) {
	r.levels = append(r.levels, recLevel{kind: "session", conv: c})
}
func (r *chainRecorder) VisitLead(c custody.ConversationID) {
	r.levels = append(r.levels, recLevel{kind: "lead", conv: c})
}
func (r *chainRecorder) VisitMain(c custody.ConversationID) {
	r.levels = append(r.levels, recLevel{kind: "main", conv: c})
}

// assertLevelsMatch compares recorded domain levels with the string oracle.
func assertLevelsMatch(t *rapid.T, got []recLevel, want []refLevel) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("chain length %d, want %d: got=%+v want=%+v", len(got), len(want), got, want)
	}
	for i, wl := range want {
		gl := got[i]
		if gl.kind != wl.kind {
			t.Fatalf("level %d kind %q, want %q (full got=%+v want=%+v)", i, gl.kind, wl.kind, got, want)
		}
		switch wl.kind {
		case "agent":
			if gl.agent != rapidAgent(t, wl.agent) {
				t.Fatalf("level %d agent mismatch: got %+v want %s", i, gl.agent, wl.agent)
			}
		default:
			if gl.conv != rapidConv(t, wl.conv) {
				t.Fatalf("level %d conversation mismatch: got %+v want %s", i, gl.conv, wl.conv)
			}
		}
	}
}

// assertChainShape checks the universal structural rules on a resolved chain.
func assertChainShape(t *rapid.T, levels []recLevel) {
	t.Helper()
	if len(levels) == 0 {
		t.Fatal("empty resolved chain")
	}
	// Main is exactly the last level and appears once.
	mainCount := 0
	agentSeen := map[agentref.Ref]bool{}
	convSeen := map[custody.ConversationID]bool{}
	kindOrder := []string{}
	for i, l := range levels {
		switch l.kind {
		case "agent":
			if i == len(levels)-1 {
				t.Fatal("agent level is last; main must top the chain")
			}
			if agentSeen[l.agent] {
				t.Fatalf("duplicate agent level %+v", l.agent)
			}
			agentSeen[l.agent] = true
		case "session", "lead", "main":
			if convSeen[l.conv] {
				t.Fatalf("duplicate conversation level %+v (%s)", l.conv, l.kind)
			}
			convSeen[l.conv] = true
		}
		if l.kind == "main" {
			mainCount++
			if i != len(levels)-1 {
				t.Fatal("main level is not last")
			}
		}
		kindOrder = append(kindOrder, l.kind)
	}
	if mainCount != 1 {
		t.Fatalf("main appears %d times, want exactly 1", mainCount)
	}
	// Strict category order: agents*, then at most one session, one lead, main.
	seenConvKind := ""
	for _, k := range kindOrder {
		if k == "agent" {
			if seenConvKind != "" {
				t.Fatalf("agent level after conversation level: %v", kindOrder)
			}
			continue
		}
		switch k {
		case "session":
			if seenConvKind != "" && seenConvKind != "session" {
				t.Fatalf("session after %s: %v", seenConvKind, kindOrder)
			}
			seenConvKind = "session"
		case "lead":
			if seenConvKind == "lead" {
				t.Fatalf("two lead levels: %v", kindOrder)
			}
			seenConvKind = "lead"
		case "main":
			if k != kindOrder[len(kindOrder)-1] {
				t.Fatalf("main not last: %v", kindOrder)
			}
		}
	}
	// At most four categories; the owner is not a level kind at all.
	kinds := map[string]bool{}
	for _, k := range kindOrder {
		kinds[k] = true
	}
	if len(kinds) > 4 {
		t.Fatalf("more than four level categories: %v", kinds)
	}
}

// ---------- chain resolution properties ----------

func TestRapidChainMatchesReferenceAndShape(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := drawWorld(t)
		ledger := w.buildLedger(t)

		targets := append([]string{}, w.agents...)
		targets = append(targets, "unlinked-agent")
		for _, child := range targets {
			wantLevels, wantOK := w.referenceChain(child)
			ref := rapidAgent(t, child)
			chain, f := outcome.Unpack(custody.Resolve(ledger, ref))
			if !wantOK {
				if f == nil {
					t.Fatalf("agent %s: reference says unresolved but Resolve succeeded: %v", child, chain)
				}
				continue
			}
			if f != nil {
				t.Fatalf("agent %s: reference chain resolved but Resolve failed: %v", child, f)
			}
			rec := &chainRecorder{}
			chain.Accept(rec)
			assertLevelsMatch(t, rec.levels, wantLevels)
			assertChainShape(t, rec.levels)

			// Covers must agree with the oracle levels for every party.
			covers := coverKeys(wantLevels)
			for _, c := range append([]string{w.main}, w.convs...) {
				caller := custody.PartyConversation(rapidConv(t, c))
				if got := chain.Covers(caller); got != covers["c:"+c] {
					t.Fatalf("Covers(conv %s)=%v want %v", c, got, covers["c:"+c])
				}
			}
			for _, a := range w.agents {
				caller := custody.PartyAgent(rapidAgent(t, a))
				if got := chain.Covers(caller); got != covers["a:"+a] {
					t.Fatalf("Covers(agent %s)=%v want %v", a, got, covers["a:"+a])
				}
			}
		}
	})
}

func TestRapidResolveConversationShape(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := drawWorld(t)
		ledger := w.buildLedger(t)
		convs := append([]string{w.main}, w.convs...)
		for _, c := range convs {
			chain, f := outcome.Unpack(custody.ResolveConversation(ledger, rapidConv(t, c)))
			if f != nil {
				t.Fatalf("ResolveConversation(%s): %v", c, f)
			}
			want, ok := w.referenceChainForConversation(c)
			if !ok {
				t.Fatalf("reference conversation chain failed for %s", c)
			}
			rec := &chainRecorder{}
			chain.Accept(rec)
			assertLevelsMatch(t, rec.levels, want)
			assertChainShape(t, rec.levels)
			if rec.levels[len(rec.levels)-1].kind != "main" {
				t.Fatalf("conversation %s chain does not top with main", c)
			}
		}
	})
}

// referenceChainForConversation is the conversation-only climb (no agents).
func (w *rapidWorld) referenceChainForConversation(conv string) ([]refLevel, bool) {
	if conv == w.main {
		return []refLevel{{kind: "main", conv: conv}}, true
	}
	sp := w.convSpace[conv]
	lead, led := w.leads[sp]
	switch {
	case led && lead == conv:
		return []refLevel{{kind: "lead", conv: conv}, {kind: "main", conv: w.main}}, true
	case led:
		return []refLevel{
			{kind: "session", conv: conv},
			{kind: "lead", conv: lead},
			{kind: "main", conv: w.main},
		}, true
	default:
		return []refLevel{{kind: "session", conv: conv}, {kind: "main", conv: w.main}}, true
	}
}

// ---------- authorization matrix ----------

var rapidAllActions = []custody.Action{
	custody.ActionList(), custody.ActionRead(), custody.ActionSend(), custody.ActionModes(),
	custody.ActionInterrupt(), custody.ActionArchive(), custody.ActionClose(),
	custody.ActionForceClose(), custody.ActionSupervise(),
}

var rapidMutatingActions = []custody.Action{
	custody.ActionSend(), custody.ActionModes(), custody.ActionInterrupt(),
	custody.ActionArchive(), custody.ActionClose(), custody.ActionForceClose(), custody.ActionSupervise(),
}

func accessKind(a custody.Access) int {
	switch {
	case a.Allows():
		return 0
	case a.NeedsConfirm():
		return 1
	case a.UsesSpaceDefault():
		return 2
	default:
		return -1
	}
}

// drawTargetSpace returns the target's optional space hint and its raw id
// ("" when the target carries no space).
func drawTargetSpace(t *rapid.T, w *rapidWorld) (opt.Option[custody.SpaceID], string) {
	if len(w.spaces) == 0 || rapid.Bool().Draw(t, "noSpaceHint") {
		return opt.None[custody.SpaceID](), ""
	}
	sp := w.spaces[rapid.IntRange(0, len(w.spaces)-1).Draw(t, "targetSpace")]
	return opt.Some(rapidSpace(t, sp)), sp
}

func TestRapidAuthorizeMatrixMatchesOracleAndRedLines(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := drawWorld(t)
		ledger := w.buildLedger(t)

		// Caller pool: every conversation/agent in the world plus strangers.
		type caller struct {
			party custody.Party
			key   string
			conv  string // non-empty for conversation callers
			agent string // non-empty for agent callers
		}
		var callers []caller
		addConv := func(id string) {
			callers = append(callers, caller{party: custody.PartyConversation(rapidConv(t, id)), key: "c:" + id, conv: id})
		}
		addConv(w.main)
		for _, c := range w.convs {
			addConv(c)
		}
		for _, a := range w.agents {
			callers = append(callers, caller{party: custody.PartyAgent(rapidAgent(t, a)), key: "a:" + a, agent: a})
		}
		addConv("stranger-conv")
		callers = append(callers, caller{
			party: custody.PartyAgent(rapidAgent(t, "stranger-agent")), key: "a:stranger-agent", agent: "stranger-agent",
		})

		agentTargets := append([]string{}, w.agents...)
		agentTargets = append(agentTargets, "unowned-agent")

		for _, child := range agentTargets {
			wantLevels, resolves := w.referenceChain(child)
			covers := map[string]bool{}
			if resolves {
				covers = coverKeys(wantLevels)
			}
			spaceHint, hintSpace := drawTargetSpace(t, w)
			target := custody.NewTarget(rapidAgent(t, child), spaceHint)

			// The target-space lead from the hint is an independent allow path.
			hintLead := w.leads[hintSpace]

			for _, cl := range callers {
				mainCaller := cl.conv == w.main
				chainCaller := covers[cl.key]
				spaceLeadCaller := hintLead != "" && cl.conv == hintLead

				allowed := mainCaller || chainCaller || spaceLeadCaller

				for _, action := range rapidAllActions {
					got := custody.Authorize(ledger, cl.party, target, action)
					kind := accessKind(got)
					var wantKind int
					switch {
					case allowed:
						wantKind = 0 // Allow for every action
					case action == custody.ActionList() || action == custody.ActionRead():
						wantKind = 2 // SpaceDefault
					default:
						wantKind = 1 // Confirm
					}
					if kind != wantKind {
						t.Fatalf("Authorize(%s on %s spaceHint=%v, action=%s): kind=%d want %d (main=%v chain=%v lead=%v)",
							cl.key, child, hintLead, actionKind(action), kind, wantKind, mainCaller, chainCaller, spaceLeadCaller)
					}
				}

				// Explicit isolation red line: any non-privileged caller must
				// never get direct Allow for a mutating/close/force action.
				if !allowed {
					for _, action := range rapidMutatingActions {
						got := custody.Authorize(ledger, cl.party, target, action)
						if got.Allows() {
							t.Fatalf("RED LINE: %s directly allowed %s on %s without custody relation",
								cl.key, actionKind(action), child)
						}
						if !got.NeedsConfirm() {
							t.Fatalf("RED LINE: %s mutating %s on %s did not require confirmation (kind=%d)",
								cl.key, actionKind(action), child, accessKind(got))
						}
					}
				}
			}
		}
	})
}

// actionKind labels actions for failure messages without relying on internals.
func actionKind(a custody.Action) string {
	v := &actionNameVisitor{}
	a.Accept(v)
	return v.name
}

type actionNameVisitor struct{ name string }

func (v *actionNameVisitor) VisitList()       { v.name = "List" }
func (v *actionNameVisitor) VisitRead()       { v.name = "Read" }
func (v *actionNameVisitor) VisitSend()       { v.name = "Send" }
func (v *actionNameVisitor) VisitModes()      { v.name = "Modes" }
func (v *actionNameVisitor) VisitInterrupt()  { v.name = "Interrupt" }
func (v *actionNameVisitor) VisitArchive()    { v.name = "Archive" }
func (v *actionNameVisitor) VisitClose()      { v.name = "Close" }
func (v *actionNameVisitor) VisitForceClose() { v.name = "ForceClose" }
func (v *actionNameVisitor) VisitSupervise()  { v.name = "Supervise" }

// TestRapidCrossSpaceLeadIsolation builds two spaces with leads and pins that a
// lead of one space cannot write/close an agent hinted into the other space
// unless the chain itself covers them.
func TestRapidCrossSpaceLeadIsolation(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		main := rapidConv(t, "main")
		leadA := rapidConv(t, "leadA")
		leadB := rapidConv(t, "leadB")
		memberA := rapidConv(t, "memberA")
		memberB := rapidConv(t, "memberB")
		spA := rapidSpace(t, "spA")
		spB := rapidSpace(t, "spB")
		agentA := rapidAgent(t, "agentA") // dispatched by memberA in spA
		agentB := rapidAgent(t, "agentB") // dispatched by memberB in spB

		ledger := custody.NewLedger(main, []custody.Link{
			mustLink(t, agentA, custody.PartyConversation(memberA)),
			mustLink(t, agentB, custody.PartyConversation(memberB)),
		}, []custody.Room{
			custody.NewRoom(leadA, spA, custody.SeatLead()),
			custody.NewRoom(memberA, spA, custody.SeatMember()),
			custody.NewRoom(leadB, spB, custody.SeatLead()),
			custody.NewRoom(memberB, spB, custody.SeatMember()),
		})

		// An unowned agent (no custody link) is hinted into spB. leadA leads a
		// different space: it is not on any chain (Resolve fails) and is not the
		// hinted-space lead, so every mutation must confirm.
		orphan := rapidAgent(t, "orphan")
		targetOrphanInB := custody.NewTarget(orphan, opt.Some(spB))
		for _, action := range rapidMutatingActions {
			got := custody.Authorize(ledger, custody.PartyConversation(leadA), targetOrphanInB, action)
			if got.Allows() {
				t.Fatalf("leadA allowed %s on an unowned agent hinted in spB", actionKind(action))
			}
			if !got.NeedsConfirm() {
				t.Fatalf("leadA %s on cross-space target = kind %d, want Confirm", actionKind(action), accessKind(got))
			}
		}
		// A non-lead member of space A is likewise an outsider for the orphan.
		for _, action := range rapidMutatingActions {
			if got := custody.Authorize(ledger, custody.PartyConversation(memberA), targetOrphanInB, action); !got.NeedsConfirm() {
				t.Fatalf("memberA %s on cross-space orphan = kind %d, want Confirm", actionKind(action), accessKind(got))
			}
		}
		// leadB is the hinted-space lead and is allowed every action.
		for _, action := range rapidAllActions {
			if got := custody.Authorize(ledger, custody.PartyConversation(leadB), targetOrphanInB, action); !got.Allows() {
				t.Fatalf("hint-space leadB denied %s on orphan in spB: kind %d", actionKind(action), accessKind(got))
			}
		}

		// Agent B is dispatched by memberB in spB. leadA is not on B's chain
		// (memberB -> leadB -> main) and the target carries no spA hint, so A
		// cannot write or close it.
		targetB := custody.NewTarget(agentB, opt.None[custody.SpaceID]())
		for _, action := range rapidMutatingActions {
			if got := custody.Authorize(ledger, custody.PartyConversation(leadA), targetB, action); got.Allows() || !got.NeedsConfirm() {
				t.Fatalf("leadA on agentB %s = kind %d, want Confirm", actionKind(action), accessKind(got))
			}
		}
		// The dispatching memberA remains on agentA's chain and is allowed.
		targetA := custody.NewTarget(agentA, opt.None[custody.SpaceID]())
		for _, action := range rapidAllActions {
			if got := custody.Authorize(ledger, custody.PartyConversation(memberA), targetA, action); !got.Allows() {
				t.Fatalf("dispatching memberA denied %s: kind %d", actionKind(action), accessKind(got))
			}
		}
	})
}

func mustLink(t *rapid.T, child agentref.Ref, parent custody.Party) custody.Link {
	t.Helper()
	l, f := outcome.Unpack(custody.NewLink(child, parent))
	if f != nil {
		t.Fatalf("NewLink: %v", f)
	}
	return l
}

// ---------- Class classification ----------

// classRecorder records the unique class branch visited.
type classRecorder struct{ visited string }

func (c *classRecorder) VisitReturn()   { c.visited = "return" }
func (c *classRecorder) VisitDecision() { c.visited = "decision" }
func (c *classRecorder) VisitNotice()   { c.visited = "notice" }

func TestRapidClassUniquenessAndThrottleBoundary(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		classes := []custody.Class{custody.ClassReturn(), custody.ClassDecision(), custody.ClassNotice()}
		for i, c := range classes {
			rec := &classRecorder{}
			c.Accept(rec)
			wantName := []string{"return", "decision", "notice"}[i]
			if rec.visited != wantName {
				t.Fatalf("class %d visited %q, want %q", i, rec.visited, wantName)
			}
			// Exactly one branch: the recorder was overwritten once.
			if c.AtOnce() != (wantName != "notice") {
				t.Fatalf("class %s AtOnce=%v, want %v", wantName, c.AtOnce(), wantName != "notice")
			}
			// Classes are disjoint values.
			for j, other := range classes {
				if i != j && c == other {
					t.Fatalf("class %s equals %s", wantName, []string{"return", "decision", "notice"}[j])
				}
			}
		}

		// A randomized signal stream: Return and Decision always go at once;
		// only Notice may wait behind routine spacing. Model the throttle
		// decision as the production AtOnce predicate.
		for range 50 {
			c := classes[rapid.IntRange(0, 2).Draw(t, "signal")]
			if c.AtOnce() && c == custody.ClassNotice() {
				t.Fatal("notice classified at-once")
			}
			if !c.AtOnce() && (c == custody.ClassReturn() || c == custody.ClassDecision()) {
				t.Fatal("return/decision deferred to routine spacing")
			}
		}
	})
}
