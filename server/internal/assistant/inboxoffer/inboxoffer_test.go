package inboxoffer_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxoffer"
	"github.com/nwverse/persona/server/internal/assistant/inboxoffer/inboxoffertest"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/slot"
)

// raises fails the test unless do raises the defect want ("<op>: <cause>").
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

// names is the test's own visitor of every closed set: it keeps the name of each value it is told.
type names struct{ got []string }

func (n *names) add(s string)                    { n.got = append(n.got, s) }
func (n *names) VisitConnector()                 { n.add("connector") }
func (n *names) VisitClosed()                    { n.add("closed") }
func (n *names) VisitChat()                      { n.add("chat") }
func (n *names) VisitMail()                      { n.add("mail") }
func (n *names) VisitNone()                      { n.add("none") }
func (n *names) VisitOpen()                      { n.add("open") }
func (n *names) VisitDone()                      { n.add("done") }
func (n *names) VisitNoCard()                    { n.add("no card") }
func (n *names) VisitReplyCard()                 { n.add("reply card") }
func (n *names) VisitOtherCard()                 { n.add("other card") }
func (n *names) VisitFree()                      { n.add("free") }
func (n *names) VisitQuarantined()               { n.add("quarantined") }
func (n *names) VisitPolicy()                    { n.add("policy") }
func (n *names) VisitReply()                     { n.add("reply") }
func (n *names) VisitAgent()                     { n.add("agent") }
func (n *names) VisitHandoff()                   { n.add("handoff") }
func (n *names) VisitConclusion()                { n.add("conclusion") }
func (n *names) VisitTodo()                      { n.add("todo") }
func (n *names) VisitOther()                     { n.add("other") }
func (n *names) VisitExecute()                   { n.add("execute") }
func (n *names) VisitBack()                      { n.add("back") }
func (n *names) VisitSummarize()                 { n.add("summarize") }
func (n *names) VisitBackground()                { n.add("background") }
func (n *names) VisitHandle()                    { n.add("handle") }
func (n *names) VisitLive()                      { n.add("live") }
func (n *names) VisitOffline()                   { n.add("offline") }
func (n *names) VisitAway()                      { n.add("away") }
func (n *names) VisitTakingAgent()               { n.add("taking agent") }
func (n *names) VisitReadOnly()                  { n.add("read only") }
func (n *names) VisitConversation()              { n.add("conversation") }
func (n *names) VisitArchived()                  { n.add("archived") }
func (n *names) VisitPreset(p inboxoffer.Preset) { p.Accept(n) }
func (n *names) VisitConfirm()                   { n.add("confirm") }
func (n *names) VisitEdit()                      { n.add("edit") }
func (n *names) VisitReject()                    { n.add("reject") }
func (n *names) VisitInstruct()                  { n.add("instruct") }
func (n *names) VisitLater()                     { n.add("later") }

func TestEveryClosedSetTellsEachValue(t *testing.T) {
	var n names
	for _, c := range []inboxoffer.Channel{inboxoffer.ChannelConnector(), inboxoffer.ChannelClosed(), inboxoffer.ChannelChat(), inboxoffer.ChannelMail(), inboxoffer.ChannelNone()} {
		c.Accept(&n)
	}
	inboxoffer.LifeOpen().Accept(&n)
	inboxoffer.LifeDone().Accept(&n)
	inboxoffer.CardNone().Accept(&n)
	inboxoffer.CardReply().Accept(&n)
	inboxoffer.CardOther().Accept(&n)
	inboxoffer.GuardFree().Accept(&n)
	inboxoffer.GuardQuarantined().Accept(&n)
	inboxoffer.GuardPolicy().Accept(&n)
	for _, k := range []inboxoffer.Kind{inboxoffer.KindReply(), inboxoffer.KindAgent(), inboxoffer.KindHandoff(), inboxoffer.KindConclusion(), inboxoffer.KindTodo(), inboxoffer.KindOther()} {
		k.Accept(&n)
	}
	inboxoffer.HandExecute().Accept(&n)
	inboxoffer.HandBack().Accept(&n)
	inboxoffer.ReachLive().Accept(&n)
	inboxoffer.ReachOffline().Accept(&n)
	inboxoffer.ReachAway().Accept(&n)
	for _, s := range []inboxoffer.Standing{inboxoffer.StandingAgent(), inboxoffer.StandingReadOnly(), inboxoffer.StandingConversation(), inboxoffer.StandingArchived()} {
		s.Accept(&n)
	}
	want := []string{"connector", "closed", "chat", "mail", "none", "open", "done", "no card", "reply card", "other card",
		"free", "quarantined", "policy", "reply", "agent", "handoff", "conclusion", "todo", "other", "execute", "back",
		"live", "offline", "away", "taking agent", "read only", "conversation", "archived"}
	if !slices.Equal(n.got, want) {
		t.Errorf("Accept told %q, want %q", n.got, want)
	}
}

func TestTheZeroValuesAreDefects(t *testing.T) {
	var (
		channel    inboxoffer.Channel
		life       inboxoffer.Life
		card       inboxoffer.Card
		guard      inboxoffer.Guard
		kind       inboxoffer.Kind
		hand       inboxoffer.Hand
		preset     inboxoffer.Preset
		reach      inboxoffer.Reach
		standing   inboxoffer.Standing
		item       inboxoffer.Item
		suggestion inboxoffer.Suggestion
		candidate  inboxoffer.Candidate
	)
	raises(t, "inboxoffer.Channel.Accept: the zero Channel", func() { channel.Accept(nil) })
	raises(t, "inboxoffer.Life.Accept: the zero Life", func() { life.Accept(nil) })
	raises(t, "inboxoffer.Card.Accept: the zero Card", func() { card.Accept(nil) })
	raises(t, "inboxoffer.Guard.Accept: the zero Guard", func() { guard.Accept(nil) })
	raises(t, "inboxoffer.Kind.Accept: the zero Kind", func() { kind.Accept(nil) })
	raises(t, "inboxoffer.Hand.Accept: the zero Hand", func() { hand.Accept(nil) })
	raises(t, "inboxoffer.Preset.Accept: the zero Preset", func() { preset.Accept(nil) })
	raises(t, "inboxoffer.Reach.Accept: the zero Reach", func() { reach.Accept(nil) })
	raises(t, "inboxoffer.Standing.Accept: the zero Standing", func() { standing.Accept(nil) })
	raises(t, "inboxoffer.Item.CanReply: the zero Item", func() { item.CanReply() })
	raises(t, "inboxoffer.Item.CanDraft: the zero Item", func() { item.CanDraft() })
	raises(t, "inboxoffer.Suggestion.Accept: the zero Suggestion", func() { suggestion.Accept(nil) })
	chat, open, none, free := inboxoffer.ChannelChat(), inboxoffer.LifeOpen(), inboxoffer.CardNone(), inboxoffer.GuardFree()
	raises(t, "inboxoffer.NewItem: the zero Channel", func() { inboxoffer.NewItem(channel, open, none, free) })
	raises(t, "inboxoffer.NewItem: the zero Life", func() { inboxoffer.NewItem(chat, life, none, free) })
	raises(t, "inboxoffer.NewItem: the zero Card", func() { inboxoffer.NewItem(chat, open, card, free) })
	raises(t, "inboxoffer.NewItem: the zero Guard", func() { inboxoffer.NewItem(chat, open, none, guard) })
	raises(t, "inboxoffer.NewSuggestion: the zero Kind", func() { inboxoffer.NewSuggestion(kind, inboxoffer.HandExecute()) })
	raises(t, "inboxoffer.NewSuggestion: the zero Hand", func() { inboxoffer.NewSuggestion(inboxoffer.KindReply(), hand) })
	at := instant.At(time.Unix(1, 0))
	raises(t, "inboxoffer.NewCandidate: the zero Reach", func() {
		inboxoffer.NewCandidate(inboxoffertest.Slot(0), reach, inboxoffer.StandingAgent(), at)
	})
	raises(t, "inboxoffer.NewCandidate: the zero Standing", func() {
		inboxoffer.NewCandidate(inboxoffertest.Slot(0), inboxoffer.ReachLive(), standing, at)
	})
	raises(t, "inboxoffer.NewCandidates: the zero Candidate", func() { inboxoffer.NewCandidates([]inboxoffer.Candidate{candidate}) })
}

func TestAReplyGoesOutOnlyWhereTheItemHasAWayBack(t *testing.T) {
	for _, c := range []struct {
		name    string
		channel inboxoffer.Channel
		want    bool
	}{
		{"connector", inboxoffer.ChannelConnector(), true},
		{"closed connector", inboxoffer.ChannelClosed(), false},
		{"chat", inboxoffer.ChannelChat(), true},
		{"mail", inboxoffer.ChannelMail(), true},
		{"none", inboxoffer.ChannelNone(), false},
	} {
		for _, life := range []inboxoffer.Life{inboxoffer.LifeOpen(), inboxoffer.LifeDone()} {
			it := inboxoffer.NewItem(c.channel, life, inboxoffer.CardReply(), inboxoffer.GuardPolicy())
			if got := it.CanReply(); got != c.want {
				t.Errorf("%s: CanReply = %v, want %v (done or not, whatever waits or guards it)", c.name, got, c.want)
			}
		}
	}
}

func TestDraftNeedsAnOpenAnswerableItemWithoutASuggestedReplyOrAGuard(t *testing.T) {
	chat, open, none, free := inboxoffer.ChannelChat(), inboxoffer.LifeOpen(), inboxoffer.CardNone(), inboxoffer.GuardFree()
	for _, c := range []struct {
		name string
		it   inboxoffer.Item
		want bool
	}{
		{"open chat", inboxoffer.NewItem(chat, open, none, free), true},
		{"another suggestion waits", inboxoffer.NewItem(chat, open, inboxoffer.CardOther(), free), true},
		{"mail", inboxoffer.NewItem(inboxoffer.ChannelMail(), open, none, free), true},
		{"connector", inboxoffer.NewItem(inboxoffer.ChannelConnector(), open, none, free), true},
		{"closed connector", inboxoffer.NewItem(inboxoffer.ChannelClosed(), open, none, free), false},
		{"no way back", inboxoffer.NewItem(inboxoffer.ChannelNone(), open, none, free), false},
		{"done", inboxoffer.NewItem(chat, inboxoffer.LifeDone(), none, free), false},
		{"a suggested reply waits", inboxoffer.NewItem(chat, open, inboxoffer.CardReply(), free), false},
		{"quarantined", inboxoffer.NewItem(chat, open, none, inboxoffer.GuardQuarantined()), false},
		{"the policy routes it elsewhere", inboxoffer.NewItem(chat, open, none, inboxoffer.GuardPolicy()), false},
	} {
		if got := c.it.CanDraft(); got != c.want {
			t.Errorf("%s: CanDraft = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestACardsButtonsFollowItsKindAndHand(t *testing.T) {
	withEdit := []string{"confirm", "edit", "reject", "instruct", "later"}
	without := []string{"confirm", "reject", "instruct", "later"}
	for _, c := range []struct {
		name string
		kind inboxoffer.Kind
		hand inboxoffer.Hand
		want []string
	}{
		{"reply", inboxoffer.KindReply(), inboxoffer.HandExecute(), withEdit},
		{"agent", inboxoffer.KindAgent(), inboxoffer.HandExecute(), withEdit},
		{"handoff", inboxoffer.KindHandoff(), inboxoffer.HandExecute(), withEdit},
		{"conclusion", inboxoffer.KindConclusion(), inboxoffer.HandExecute(), without},
		{"todo", inboxoffer.KindTodo(), inboxoffer.HandExecute(), without},
		{"unknown", inboxoffer.KindOther(), inboxoffer.HandExecute(), without},
		{"conclusion handed back", inboxoffer.KindConclusion(), inboxoffer.HandBack(), withEdit},
		{"todo handed back", inboxoffer.KindTodo(), inboxoffer.HandBack(), withEdit},
		{"unknown handed back", inboxoffer.KindOther(), inboxoffer.HandBack(), withEdit},
	} {
		var n names
		inboxoffer.NewSuggestion(c.kind, c.hand).Accept(&n)
		if !slices.Equal(n.got, c.want) {
			t.Errorf("%s: buttons %q, want %q", c.name, n.got, c.want)
		}
	}
}

func TestTheMenuOffersEveryPresetSummarizeFirst(t *testing.T) {
	var n names
	inboxoffer.NewMenu().Accept(&n)
	if want := []string{"summarize", "background", "handle"}; !slices.Equal(n.got, want) {
		t.Errorf("menu %q, want %q", n.got, want)
	}
}

// picked is the test's own targets visitor: the slots named, then the slots counted.
type picked struct{ named, more []slot.Slot }

func (p *picked) VisitTarget(s slot.Slot) { p.named = append(p.named, s) }
func (p *picked) VisitMore(s slot.Slot)   { p.more = append(p.more, s) }

// slots are the slots at these indexes.
func slots(at ...int) []slot.Slot {
	out := make([]slot.Slot, len(at))
	for i, n := range at {
		out[i] = inboxoffertest.Slot(n)
	}
	return out
}

func TestPickNamesTheThreeAgentsThatTakeItAndChangedLast(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	when := func(minutes int) instant.Instant { return instant.At(base.Add(time.Duration(minutes) * time.Minute)) }
	live, agent := inboxoffer.ReachLive(), inboxoffer.StandingAgent()
	var unknown instant.Instant
	list := []inboxoffer.Candidate{
		inboxoffer.NewCandidate(inboxoffertest.Slot(0), live, agent, when(1)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(1), live, agent, when(5)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(2), live, inboxoffer.StandingConversation(), when(9)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(3), live, inboxoffer.StandingArchived(), when(9)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(4), live, inboxoffer.StandingReadOnly(), when(9)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(5), inboxoffer.ReachOffline(), agent, when(9)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(6), inboxoffer.ReachAway(), agent, when(9)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(7), live, agent, when(3)),
		inboxoffer.NewCandidate(inboxoffertest.Slot(8), live, agent, when(3)), // the same instant as 7: after it
		inboxoffer.NewCandidate(inboxoffertest.Slot(9), live, agent, unknown),
	}
	var p picked
	inboxoffer.Pick(inboxoffer.NewCandidates(list)).Accept(&p)
	if want := slots(1, 7, 8); !slices.Equal(p.named, want) {
		t.Errorf("named %v, want %v", p.named, want)
	}
	if want := slots(0, 9); !slices.Equal(p.more, want) {
		t.Errorf("more %v, want %v", p.more, want)
	}
	var (
		none       picked
		candidates inboxoffer.Candidates
		targets    inboxoffer.Targets
	)
	inboxoffer.Pick(candidates).Accept(&none)
	targets.Accept(&none)
	if len(none.named)+len(none.more) != 0 {
		t.Errorf("no candidates named %v and counted %v", none.named, none.more)
	}
}

func TestPickConversationsNamesTheThreeNewestReachableConversations(t *testing.T) {
	old := instant.At(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	newer := instant.At(time.Date(2026, 1, 2, 3, 5, 5, 0, time.UTC))
	live, conversation := inboxoffer.ReachLive(), inboxoffer.StandingConversation()
	list := []inboxoffer.Candidate{
		inboxoffer.NewCandidate(inboxoffertest.Slot(0), live, conversation, old),
		inboxoffer.NewCandidate(inboxoffertest.Slot(1), live, conversation, newer),
		inboxoffer.NewCandidate(inboxoffertest.Slot(2), live, inboxoffer.StandingAgent(), newer),
		inboxoffer.NewCandidate(inboxoffertest.Slot(3), live, conversation, newer),
		inboxoffer.NewCandidate(inboxoffertest.Slot(4), live, inboxoffer.StandingArchived(), newer),
		inboxoffer.NewCandidate(inboxoffertest.Slot(5), inboxoffer.ReachOffline(), conversation, newer),
		inboxoffer.NewCandidate(inboxoffertest.Slot(6), live, inboxoffer.StandingReadOnly(), newer),
		inboxoffer.NewCandidate(inboxoffertest.Slot(7), live, conversation, newer),
	}
	var p picked
	inboxoffer.PickConversations(inboxoffer.NewCandidates(list)).Accept(&p)
	if want := slots(1, 3, 7); !slices.Equal(p.named, want) {
		t.Errorf("named %v, want %v", p.named, want)
	}
	if want := slots(0); !slices.Equal(p.more, want) {
		t.Errorf("more %v, want %v", p.more, want)
	}
}
