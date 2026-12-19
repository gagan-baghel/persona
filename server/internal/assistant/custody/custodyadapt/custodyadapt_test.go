package custodyadapt_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/assistant/custody/custodyadapt"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func conversation(session string) custodyadapt.Record {
	return custodyadapt.Record{Kind: "conversation", Session: session}
}

func agent(session string) custodyadapt.Record {
	return custodyadapt.Record{Kind: "agent", Machine: "box", Session: session}
}

// world: helper was started by the agent researcher, which the conversation research dispatched (an older source
// names writing: the first link wins); research and writing are members of the space trip, which lead leads.
func world() *custodyadapt.Facts {
	var f custodyadapt.Facts
	f.Link(agent("helper"), agent("researcher"))
	f.Link(agent("researcher"), conversation("research"))
	f.Link(agent("researcher"), conversation("writing"))
	f.Link(agent("broken"), conversation("")) // no parent: left out
	f.Link(agent("self"), agent("self"))      // started itself: left out
	f.Place("research", "trip", false)
	f.Place("writing", "trip", false)
	f.Place("lead", "trip", true)
	f.Place("", "trip", true) // does not parse: left out
	return &f
}

func TestResolveReadsFactsAndPlacesIntoTheFourLevels(t *testing.T) {
	chain := domaintest.Ok(t, world().Resolve("main", agent("helper")))
	want := []custodyadapt.Record{
		{Kind: "agent", Machine: "box", Session: "researcher"},
		{Kind: "session", Session: "research"},
		{Kind: "lead", Session: "lead"},
		{Kind: "main", Session: "main"},
	}
	if got := custodyadapt.Levels(chain); !slices.Equal(got, want) {
		t.Errorf("levels %+v, want %+v", got, want)
	}
	if got, want := custodyadapt.Log(chain), "agent:box/researcher > session:research > lead:lead > main:main"; got != want {
		t.Errorf("log %q, want %q", got, want)
	}

	covers := func(r custodyadapt.Record) bool {
		t.Helper()
		return chain.Covers(domaintest.Ok(t, custodyadapt.Party(r)))
	}
	if !covers(conversation("lead")) || !covers(conversation("research")) || !covers(conversation("main")) || !covers(agent("researcher")) {
		t.Error("the dispatcher, its parent agent, the space lead or main does not cover the helper")
	}
	if covers(conversation("writing")) {
		t.Error("another member conversation of the space covers an agent it did not start")
	}
}

func TestResolveFailsForAnAgentNoLinkNames(t *testing.T) {
	for _, who := range []string{"stranger", "broken", "self"} {
		if got, want := domaintest.Fails(t, world().Resolve("main", agent(who))), "missing custody.agent.unowned"; got != want {
			t.Errorf("%s: got %q, want %q", who, got, want)
		}
	}
	if got, want := domaintest.Fails(t, world().Resolve("", agent("helper"))), "invalid custody.conversation.empty conversation"; got != want {
		t.Errorf("no main: got %q, want %q", got, want)
	}
}

// An unknown kind is an agent only with a machine: it never names a conversation.
func TestPartyRefusesAnUnknownKindWithoutAMachine(t *testing.T) {
	domaintest.Ok(t, custodyadapt.Party(conversation("main")))
	if _, f := outcome.Unpack(custodyadapt.Party(custodyadapt.Record{Kind: "owner", Session: "main"})); f == nil {
		t.Error("an unknown kind without a machine was read as a party")
	}
}

func TestResolveConversationClimbsFromTheConversation(t *testing.T) {
	for _, tc := range []struct {
		conversation string
		want         []custodyadapt.Record
	}{
		{"research", []custodyadapt.Record{{Kind: "session", Session: "research"}, {Kind: "lead", Session: "lead"}, {Kind: "main", Session: "main"}}},
		{"lead", []custodyadapt.Record{{Kind: "lead", Session: "lead"}, {Kind: "main", Session: "main"}}},
		{"elsewhere", []custodyadapt.Record{{Kind: "session", Session: "elsewhere"}, {Kind: "main", Session: "main"}}},
		{"main", []custodyadapt.Record{{Kind: "main", Session: "main"}}},
	} {
		chain := domaintest.Ok(t, world().ResolveConversation("main", tc.conversation))
		if got := custodyadapt.Levels(chain); !slices.Equal(got, tc.want) {
			t.Errorf("%s: levels %+v, want %+v", tc.conversation, got, tc.want)
		}
	}
	if got, want := domaintest.Fails(t, world().ResolveConversation("main", "")), "invalid custody.conversation.empty conversation"; got != want {
		t.Errorf("no conversation: got %q, want %q", got, want)
	}
}

func TestFactsAuthorize(t *testing.T) {
	f := world()
	if !f.Authorize("main", conversation("research"), agent("helper"), "", custody.ActionClose()).Allows() {
		t.Error("dispatcher should be authorized to close its nested helper")
	}
	if !f.Authorize("main", conversation("lead"), agent("helper"), "", custody.ActionForceClose()).Allows() {
		t.Error("space lead should be authorized to force-close a member's helper")
	}
	if !f.Authorize("main", conversation("writing"), agent("helper"), "", custody.ActionClose()).NeedsConfirm() {
		t.Error("sibling member should require confirmation to close another conversation's helper")
	}
	if !f.Authorize("main", conversation("writing"), agent("helper"), "", custody.ActionRead()).UsesSpaceDefault() {
		t.Error("sibling member read should defer to space default")
	}
}

// A card climbs every agent between the asker and its conversation as a rung of its own, then the conversations
// above them.
func TestRungsKeepIntermediateAgents(t *testing.T) {
	chain := domaintest.Ok(t, world().Resolve("main", agent("helper")))
	want := []custodyadapt.Record{agent("researcher"), {Kind: "session", Session: "research"}, {Kind: "lead", Session: "lead"},
		{Kind: "main", Session: "main"}}
	if got := custodyadapt.Rungs(chain, "box", "helper"); !slices.Equal(got, want) {
		t.Fatalf("Rungs = %+v, want %+v", got, want)
	}
	if got := custodyadapt.Rungs(chain, "box", "researcher"); len(got) != 3 || got[0].Session != "research" {
		t.Fatalf("the asker is a rung of its own card: %+v", got)
	}
}
