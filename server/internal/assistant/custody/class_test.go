package custody_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

// classes is the test's own visitor: it writes the class it is told.
type classes struct{ names []string }

func (c *classes) VisitReturn()   { c.names = append(c.names, "return") }
func (c *classes) VisitDecision() { c.names = append(c.names, "decision") }
func (c *classes) VisitNotice()   { c.names = append(c.names, "notice") }

func TestClassesGoAtOnceUnlessTheyOnlyInform(t *testing.T) {
	var v classes
	for _, tc := range []struct {
		class  custody.Class
		atOnce bool
	}{
		{custody.ClassReturn(), true},
		{custody.ClassDecision(), true},
		{custody.ClassNotice(), false},
	} {
		if got := tc.class.AtOnce(); got != tc.atOnce {
			t.Errorf("AtOnce = %v, want %v", got, tc.atOnce)
		}
		tc.class.Accept(&v)
	}
	if want := []string{"return", "decision", "notice"}; !slices.Equal(v.names, want) {
		t.Errorf("visited %v, want %v", v.names, want)
	}
	if custody.ClassReturn() == custody.ClassDecision() || custody.ClassDecision() == custody.ClassNotice() {
		t.Error("two classes compare equal")
	}
}

func TestResolveConversationClimbsFromTheConversationItself(t *testing.T) {
	l := world(t)
	for _, tc := range []struct {
		conversation string
		want         []string
	}{
		{"main", []string{"main:main"}},
		{"research", []string{"session:research", "lead:space-lead", "main:main"}},
		{"space-lead", []string{"lead:space-lead", "main:main"}},
		{"other-lead", []string{"lead:other-lead", "main:main"}},
		{"loner", []string{"session:loner", "main:main"}},
		{"leaderless", []string{"session:leaderless", "main:main"}},
	} {
		got := names(t, domaintest.Ok(t, custody.ResolveConversation(l, conv(t, tc.conversation))))
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: chain %v, want %v", tc.conversation, got, tc.want)
		}
	}
}

func TestZeroClassAndConversationAreDefects(t *testing.T) {
	var noClass custody.Class
	var noConversation custody.ConversationID
	var noLedger custody.Ledger
	raises(t, "custody.Class.AtOnce: the zero Class", func() { noClass.AtOnce() })
	raises(t, "custody.Class.Accept: the zero Class", func() { noClass.Accept(&classes{}) })
	raises(t, "custody.ResolveConversation: the zero ConversationID", func() {
		domaintest.Ok(t, custody.ResolveConversation(world(t), noConversation))
	})
	raises(t, "custody.ResolveConversation: the zero Ledger", func() {
		domaintest.Ok(t, custody.ResolveConversation(noLedger, conv(t, "main")))
	})
}
