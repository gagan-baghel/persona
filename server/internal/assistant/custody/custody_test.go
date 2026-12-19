package custody_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

func conv(t *testing.T, id string) custody.ConversationID {
	t.Helper()
	return domaintest.Ok(t, custody.ParseConversationID(id))
}

func space(t *testing.T, id string) custody.SpaceID {
	t.Helper()
	return domaintest.Ok(t, custody.ParseSpaceID(id))
}

func agent(t *testing.T, session string) agentref.Ref {
	t.Helper()
	return domaintest.Ok(t, agentref.ParseRef("box", session))
}

func link(t *testing.T, child agentref.Ref, parent custody.Party) custody.Link {
	t.Helper()
	return domaintest.Ok(t, custody.NewLink(child, parent))
}

// raises fails the test unless do raises the defect want ("<where>: <cause>").
func raises(t *testing.T, want string, do func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if d, ok := r.(defect.Defect); !ok || d.Error() != want {
			t.Errorf("raised %v, want the defect %q", r, want)
		}
	}()
	do()
}

// levels is the test's own visitor: it writes each level as "kind:id", naming ids from the test's own words.
type levels struct {
	t     *testing.T
	names []string
}

// ids are every conversation and agent session the tests name.
func ids() []string {
	return []string{"main", "research", "writing", "space-lead", "other-lead", "loner", "leaderless", "stored",
		"legacy", "first-lead", "second-lead", "by-research", "started-by-hand"}
}

func (r *levels) conversation(c custody.ConversationID) string {
	for _, id := range ids() {
		if c == conv(r.t, id) {
			return id
		}
	}
	return "?"
}

func (r *levels) VisitAgent(a agentref.Ref) {
	name := "?"
	for _, id := range ids() {
		if a == agent(r.t, id) {
			name = id
		}
	}
	r.names = append(r.names, "agent:"+name)
}
func (r *levels) VisitSession(c custody.ConversationID) {
	r.names = append(r.names, "session:"+r.conversation(c))
}
func (r *levels) VisitLead(c custody.ConversationID) {
	r.names = append(r.names, "lead:"+r.conversation(c))
}
func (r *levels) VisitMain(c custody.ConversationID) {
	r.names = append(r.names, "main:"+r.conversation(c))
}

func names(t *testing.T, c custody.Chain) []string {
	v := levels{t: t}
	c.Accept(&v)
	return v.names
}

// world is a main conversation, a space with a lead and two member conversations, a second space with a lead, a
// space with no lead, and a conversation in no space; each conversation started one agent, and the research
// conversation's agent started a helper.
func world(t *testing.T) custody.Ledger {
	t.Helper()
	main := conv(t, "main")
	links := []custody.Link{
		link(t, agent(t, "by-main"), custody.PartyConversation(main)),
		link(t, agent(t, "by-research"), custody.PartyConversation(conv(t, "research"))),
		link(t, agent(t, "by-writing"), custody.PartyConversation(conv(t, "writing"))),
		link(t, agent(t, "by-lead"), custody.PartyConversation(conv(t, "space-lead"))),
		link(t, agent(t, "by-loner"), custody.PartyConversation(conv(t, "loner"))),
		link(t, agent(t, "by-leaderless"), custody.PartyConversation(conv(t, "leaderless"))),
		link(t, agent(t, "helper"), custody.PartyAgent(agent(t, "by-research"))),
		link(t, agent(t, "orphan-helper"), custody.PartyAgent(agent(t, "started-by-hand"))),
	}
	rooms := []custody.Room{
		custody.NewRoom(conv(t, "research"), space(t, "trip"), custody.SeatMember()),
		custody.NewRoom(conv(t, "writing"), space(t, "trip"), custody.SeatMember()),
		custody.NewRoom(conv(t, "space-lead"), space(t, "trip"), custody.SeatLead()),
		custody.NewRoom(conv(t, "other-lead"), space(t, "garden"), custody.SeatLead()),
		custody.NewRoom(conv(t, "leaderless"), space(t, "notes"), custody.SeatMember()),
	}
	return custody.NewLedger(main, links, rooms)
}

func TestResolveClimbsToMainThroughTheSpaceLead(t *testing.T) {
	l := world(t)
	for _, tc := range []struct {
		child string
		want  []string
	}{
		{"by-main", []string{"main:main"}},
		{"by-research", []string{"session:research", "lead:space-lead", "main:main"}},
		{"by-lead", []string{"lead:space-lead", "main:main"}},
		{"by-loner", []string{"session:loner", "main:main"}},
		{"by-leaderless", []string{"session:leaderless", "main:main"}},
		{"helper", []string{"agent:by-research", "session:research", "lead:space-lead", "main:main"}},
		{"orphan-helper", []string{"agent:started-by-hand", "main:main"}},
	} {
		got := names(t, domaintest.Ok(t, custody.Resolve(l, agent(t, tc.child))))
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: chain %v, want %v", tc.child, got, tc.want)
		}
	}
}

func TestResolveRefusesAnUnownedAgentAndALoop(t *testing.T) {
	l := world(t)
	if got, want := domaintest.Fails(t, custody.Resolve(l, agent(t, "started-by-hand"))), "missing custody.agent.unowned"; got != want {
		t.Errorf("an agent with no link: got %q, want %q", got, want)
	}
	loop := custody.NewLedger(conv(t, "main"), []custody.Link{
		link(t, agent(t, "a"), custody.PartyAgent(agent(t, "b"))),
		link(t, agent(t, "b"), custody.PartyAgent(agent(t, "a"))),
	}, nil)
	if got, want := domaintest.Fails(t, custody.Resolve(loop, agent(t, "a"))), "conflict custody.chain.loop"; got != want {
		t.Errorf("a loop: got %q, want %q", got, want)
	}
}

// A conversation covers only the agents it started; the space's lead covers every conversation's
// agents in its space; main covers everything.
func TestCoversTheDispatcherTheSpaceLeadAndMainOnly(t *testing.T) {
	l := world(t)
	research := domaintest.Ok(t, custody.Resolve(l, agent(t, "by-research")))
	helper := domaintest.Ok(t, custody.Resolve(l, agent(t, "helper")))
	loner := domaintest.Ok(t, custody.Resolve(l, agent(t, "by-loner")))
	for _, tc := range []struct {
		name   string
		chain  custody.Chain
		caller custody.Party
		want   bool
	}{
		{"the dispatching conversation", research, custody.PartyConversation(conv(t, "research")), true},
		{"the space lead", research, custody.PartyConversation(conv(t, "space-lead")), true},
		{"main", research, custody.PartyConversation(conv(t, "main")), true},
		{"another member of the same space", research, custody.PartyConversation(conv(t, "writing")), false},
		{"another space's lead", research, custody.PartyConversation(conv(t, "other-lead")), false},
		{"the agent itself", research, custody.PartyAgent(agent(t, "by-research")), false},
		{"the parent agent of a helper", helper, custody.PartyAgent(agent(t, "by-research")), true},
		{"the space lead over a helper", helper, custody.PartyConversation(conv(t, "space-lead")), true},
		{"a space lead outside a conversation in no space", loner, custody.PartyConversation(conv(t, "space-lead")), false},
		{"main over a conversation in no space", loner, custody.PartyConversation(conv(t, "main")), true},
	} {
		if got := tc.chain.Covers(tc.caller); got != tc.want {
			t.Errorf("%s: covers %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNewLedgerKeepsTheFirstFact(t *testing.T) {
	child := agent(t, "child")
	l := custody.NewLedger(conv(t, "main"), []custody.Link{
		link(t, child, custody.PartyConversation(conv(t, "stored"))),
		link(t, child, custody.PartyConversation(conv(t, "legacy"))),
	}, []custody.Room{
		custody.NewRoom(conv(t, "stored"), space(t, "trip"), custody.SeatMember()),
		custody.NewRoom(conv(t, "stored"), space(t, "garden"), custody.SeatMember()),
		custody.NewRoom(conv(t, "first-lead"), space(t, "trip"), custody.SeatLead()),
		custody.NewRoom(conv(t, "second-lead"), space(t, "trip"), custody.SeatLead()),
		custody.NewRoom(conv(t, "main"), space(t, "garden"), custody.SeatLead()),
	})
	got := names(t, domaintest.Ok(t, custody.Resolve(l, child)))
	if want := []string{"session:stored", "lead:first-lead", "main:main"}; !slices.Equal(got, want) {
		t.Errorf("chain %v, want %v", got, want)
	}
}

func TestNewLinkRefusesAnAgentThatStartedItself(t *testing.T) {
	a := agent(t, "a")
	if got, want := domaintest.Fails(t, custody.NewLink(a, custody.PartyAgent(a))), "refused custody.link.self"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseRefusesEmptyIDs(t *testing.T) {
	if got, want := domaintest.Fails(t, custody.ParseConversationID(" ")), "invalid custody.conversation.empty conversation"; got != want {
		t.Errorf("conversation: got %q, want %q", got, want)
	}
	if got, want := domaintest.Fails(t, custody.ParseSpaceID("")), "invalid custody.space.empty space"; got != want {
		t.Errorf("space: got %q, want %q", got, want)
	}
}

func TestZeroValuesAreDefects(t *testing.T) {
	var noLedger custody.Ledger
	var noChain custody.Chain
	var noConversation custody.ConversationID
	var noSpace custody.SpaceID
	var noSeat custody.Seat
	var noLink custody.Link
	var noRoom custody.Room
	raises(t, "custody.Resolve: the zero Ledger", func() { domaintest.Ok(t, custody.Resolve(noLedger, agent(t, "a"))) })
	raises(t, "custody.Chain.Accept: the zero Chain", func() { noChain.Accept(&levels{t: t}) })
	raises(t, "custody.Chain.Covers: the zero Chain", func() { noChain.Covers(custody.PartyConversation(conv(t, "main"))) })
	raises(t, "custody.NewLedger: the zero ConversationID", func() { custody.NewLedger(noConversation, nil, nil) })
	raises(t, "custody.NewLedger: the zero Link", func() { custody.NewLedger(conv(t, "main"), []custody.Link{noLink}, nil) })
	raises(t, "custody.NewLedger: the zero Room", func() { custody.NewLedger(conv(t, "main"), nil, []custody.Room{noRoom}) })
	raises(t, "custody.NewRoom: the zero ConversationID", func() { custody.NewRoom(noConversation, space(t, "s"), custody.SeatLead()) })
	raises(t, "custody.NewRoom: the zero SpaceID", func() { custody.NewRoom(conv(t, "c"), noSpace, custody.SeatLead()) })
	raises(t, "custody.NewRoom: the zero Seat", func() { custody.NewRoom(conv(t, "c"), space(t, "s"), noSeat) })
	raises(t, "custody.PartyConversation: the zero ConversationID", func() { custody.PartyConversation(noConversation) })
	raises(t, "custody.Seat.Accept: the zero Seat", func() { noSeat.Accept(nil) })
	raises(t, "custody.Link.Accept: the zero Link", func() { noLink.Accept(nil) })
}

func TestAuthorizeCoversChainSpaceLeadAndMain(t *testing.T) {
	main := conv(t, "main")
	lead := conv(t, "lead")
	research := conv(t, "research")
	writing := conv(t, "writing")
	trip := space(t, "trip")
	researcher := agent(t, "researcher")
	helper := agent(t, "helper")
	unowned := agent(t, "unowned")

	ledger := custody.NewLedger(
		main,
		[]custody.Link{
			domaintest.Ok(t, custody.NewLink(researcher, custody.PartyConversation(research))),
			domaintest.Ok(t, custody.NewLink(helper, custody.PartyAgent(researcher))),
		},
		[]custody.Room{
			custody.NewRoom(lead, trip, custody.SeatLead()),
			custody.NewRoom(research, trip, custody.SeatMember()),
			custody.NewRoom(writing, trip, custody.SeatMember()),
		},
	)

	targetHelper := custody.NewTarget(helper, opt.None[custody.SpaceID]())
	targetUnownedInTrip := custody.NewTarget(unowned, opt.Some(trip))
	targetUnownedPlain := custody.NewTarget(unowned, opt.None[custody.SpaceID]())

	for _, action := range []custody.Action{
		custody.ActionList(), custody.ActionRead(), custody.ActionSend(), custody.ActionModes(),
		custody.ActionInterrupt(), custody.ActionArchive(), custody.ActionClose(), custody.ActionForceClose(), custody.ActionSupervise(),
	} {
		for _, caller := range []custody.Party{
			custody.PartyAgent(researcher),
			custody.PartyConversation(research),
			custody.PartyConversation(lead),
			custody.PartyConversation(main),
		} {
			if got := custody.Authorize(ledger, caller, targetHelper, action); !got.Allows() {
				t.Errorf("caller %v action %v on helper = %v, want Allow", caller, action, got)
			}
		}
		if got := custody.Authorize(ledger, custody.PartyConversation(lead), targetUnownedInTrip, action); !got.Allows() {
			t.Errorf("space lead action %v on unowned agent in its space = %v, want Allow", action, got)
		}
		if got := custody.Authorize(ledger, custody.PartyConversation(main), targetUnownedPlain, action); !got.Allows() {
			t.Errorf("main action %v on unowned agent = %v, want Allow", action, got)
		}
	}

	// Another member of the same space gets space default for list/read and confirm for mutating actions.
	if got := custody.Authorize(ledger, custody.PartyConversation(writing), targetHelper, custody.ActionRead()); !got.UsesSpaceDefault() {
		t.Errorf("sibling read = %v, want SpaceDefault", got)
	}
	if got := custody.Authorize(ledger, custody.PartyConversation(writing), targetHelper, custody.ActionList()); !got.UsesSpaceDefault() {
		t.Errorf("sibling list = %v, want SpaceDefault", got)
	}
	for _, mode := range []custody.Release{custody.ReleaseStop(), custody.ReleaseClose(), custody.ReleaseForceClose()} {
		if got := custody.Authorize(ledger, custody.PartyConversation(writing), targetHelper, custody.ReleaseAction(mode)); !got.NeedsConfirm() {
			t.Errorf("sibling release %v = %v, want Confirm", mode, got)
		}
	}
}
