package cardburst

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func ownerAsk(id, tool, text string) proto.Interaction {
	return proto.Interaction{
		ID: id, ToolUseID: tool, MachineID: "box", SessionID: "session", Kind: proto.IxQuestion,
		Questions: []proto.Question{{Question: text}},
	}
}

func isOwnerAsk(ix proto.Interaction) bool { return ix.Kind == proto.IxQuestion }

func TestOwnerQuestionWindowAndPendingCard(t *testing.T) {
	now := time.Unix(1000, 0)
	var checked []string
	g := NewOwnerQuestionGate(func() time.Time { return now }, isOwnerAsk, func(id string) bool {
		checked = append(checked, id)
		return id == "hook"
	})
	if !g.Take(ownerAsk("dialog", "", "Which branch should we use? (choose one)")) {
		t.Fatal("first question was suppressed")
	}
	now = now.Add(2 * time.Minute)
	if g.Take(ownerAsk("hook", "call", " WHICH BRANCH SHOULD WE USE? ")) || len(checked) != 0 {
		t.Fatalf("replacement at the inclusive boundary should be quiet without a lookup, checked %v", checked)
	}
	now = now.Add(time.Nanosecond)
	if g.Take(ownerAsk("live", "", "Which branch should we use?")) {
		t.Fatal("a pending hook still owns this question")
	}
	if !g.Take(ownerAsk("fresh", "", "Which branch should we use?")) {
		t.Fatal("a replacement extended the original window after the card left")
	}
	if len(checked) != 2 || checked[0] != "hook" || checked[1] != "live" {
		t.Fatalf("pending lookups = %v, want [hook live]", checked)
	}
}

func TestOwnerQuestionIdentityAndLateClear(t *testing.T) {
	now := time.Unix(1000, 0)
	g := NewOwnerQuestionGate(func() time.Time { return now }, isOwnerAsk, func(string) bool {
		t.Fatal("a tool identity should decide without checking liveness")
		return false
	})
	first := ownerAsk("first", "one", "Continue?")
	second := ownerAsk("second", "one", "Proceed?")
	if !g.Take(first) {
		t.Fatal("first question was suppressed")
	}
	now = now.Add(time.Hour)
	if g.Take(second) {
		t.Fatal("same tool call rang again")
	}
	g.Clear(first)
	if g.Take(second) {
		t.Fatal("late cleanup cleared the successor")
	}
	g.Clear(second)
	if !g.Take(second) || !g.Take(ownerAsk("third", "two", "Proceed?")) {
		t.Fatal("cleared question or different tool call was suppressed")
	}
}

func TestOwnerQuestionScopesAndBypass(t *testing.T) {
	newGate := func() *OwnerQuestionGate {
		return NewOwnerQuestionGate(time.Now, isOwnerAsk, func(string) bool { return false })
	}
	g := newGate()
	ix := ownerAsk("first", "one", "Continue?")
	other, sessionless, machine, session := ix, ix, ix, ix
	other.Kind, sessionless.SessionID = proto.IxPermission, ""
	machine.MachineID, session.SessionID = "another", "another"
	for _, card := range []proto.Interaction{other, other, sessionless, sessionless, ix, machine, session} {
		if !g.Take(card) {
			t.Fatalf("unexpected suppression for %s on %q/%q", card.Kind, card.MachineID, card.SessionID)
		}
	}
	if g.Take(ix) || !newGate().Take(ix) {
		t.Fatal("independent gates did not keep independent histories")
	}
}

func TestOwnerQuestionConcurrentTake(t *testing.T) {
	g := NewOwnerQuestionGate(time.Now, isOwnerAsk, func(string) bool { return false })
	var pushes atomic.Int32
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			if g.Take(ownerAsk(fmt.Sprint(i), "one", "Continue?")) {
				pushes.Add(1)
			}
		})
	}
	wg.Wait()
	if got := pushes.Load(); got != 1 {
		t.Fatalf("got %d pushes for one call, want 1", got)
	}
}

func TestOwnerQuestionRechecksAfterConcurrentTakeover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Unix(1000, 0)
		checking, resume := make(chan struct{}), make(chan struct{})
		g := NewOwnerQuestionGate(func() time.Time { return now }, isOwnerAsk, func(id string) bool {
			if id == "old" {
				close(checking)
				<-resume
				return false
			}
			return id == "new"
		})
		old := ownerAsk("old", "one", "Continue?")
		g.Take(old)
		now = now.Add(time.Hour)
		push := make(chan bool, 1)
		go func() { push <- g.Take(ownerAsk("late", "", "Continue?")) }()
		<-checking
		// The lookup is blocked, but a replacement can take the ring and the old card can finish.
		if g.Take(ownerAsk("new", "one", "Continue?")) {
			t.Error("replacement rang twice")
		}
		g.Clear(old)
		close(resume)
		if <-push {
			t.Fatal("used the stale lookup instead of checking the live replacement")
		}
	})
}
