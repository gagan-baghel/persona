package utterance_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/utterance"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Each text keeps its own limits: an item in bytes, the words in characters (Chinese counts one a character).
func TestValuesRefuseEmptyAndOverlongText(t *testing.T) {
	ok := func(name string, o interface{ IsOk() bool }, want bool) {
		t.Helper()
		if o.IsOk() != want {
			t.Errorf("%s: ok=%v, want %v", name, o.IsOk(), want)
		}
	}
	ok("an item", utterance.ParseItemID("u-1"), true)
	ok("an empty item", utterance.ParseItemID(" "), false)
	ok("a 513-byte item", utterance.ParseItemID(strings.Repeat("x", 513)), false)
	ok("words", utterance.ParseWords("订一下周五的牙医"), true)
	ok("8,000 Chinese characters", utterance.ParseWords(strings.Repeat("字", 8000)), true)
	ok("8,001 characters", utterance.ParseWords(strings.Repeat("字", 8001)), false)
	ok("blank words", utterance.ParseWords(" \n"), false)
	ok("a task", utterance.ParseTaskRef("t1"), true)
	ok("no task", utterance.ParseTaskRef(""), false)
	ok("a reason", utterance.ParseReason("it asks about the dentist task"), true)
	ok("no reason", utterance.ParseReason(" "), false)
	ok("a model", utterance.ParseModel("triage-model"), true)
	ok("no model", utterance.ParseModel(""), false)
	ok("prompt 1", utterance.ParsePromptVersion(1), true)
	ok("prompt 0", utterance.ParsePromptVersion(0), false)
	ok("limit 500", utterance.ParseLimit(500), true)
	ok("limit 501", utterance.ParseLimit(501), false)
	ok("limit 0", utterance.ParseLimit(0), false)
}

// arrivalSeen is what an Arrival tells its visitor.
type arrivalSeen struct {
	place             utterance.Place
	at                instant.Instant
	words             utterance.Words
	persona, ownerApp bool
}

func (a *arrivalSeen) VisitArrival(p utterance.Place, at instant.Instant) { a.place, a.at = p, at }
func (a *arrivalSeen) VisitChannel(c utterance.Channel)                   { c.Accept(a) }
func (a *arrivalSeen) VisitPersona()                                      { a.persona = true }
func (a *arrivalSeen) VisitTerminal()                                     {}
func (a *arrivalSeen) VisitSource(s utterance.Source)                     { s.Accept(a) }
func (a *arrivalSeen) VisitOwnerApp()                                     { a.ownerApp = true }
func (a *arrivalSeen) VisitOwnerTyped()                                   {}
func (a *arrivalSeen) VisitWords(w utterance.Words)                       { a.words = w }

// A line joins only with every part: its place, a known time, a channel, a source and words.
func TestArrivalNeedsEveryPart(t *testing.T) {
	ref := outcome.Must("ref", agentref.ParseRef("mbp", "s1"))
	other := outcome.Must("place", utterance.NewPlace(ref, outcome.Must("item", utterance.ParseItemID("c-2"))))
	place := outcome.Must("place", utterance.NewPlace(ref, outcome.Must("item", utterance.ParseItemID("c-1"))))
	words := outcome.Must("words", utterance.ParseWords("Ship the fix."))
	at := instant.At(time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC))

	a, f := outcome.Unpack(utterance.NewArrivalBuilder(place).At(at).Channel(utterance.ChannelPersona()).
		Source(utterance.SourceOwnerApp()).Words(words).Build())
	if f != nil {
		t.Fatalf("a whole line was refused: %v", f)
	}
	var seen arrivalSeen
	a.Accept(&seen)
	if seen.place == other {
		t.Fatal("two items of one session are the same place")
	}
	if seen.place != place || !seen.at.Equal(at) || !seen.persona || !seen.ownerApp || seen.words != words {
		t.Fatalf("the line told %+v", seen)
	}

	var noPlace utterance.Place
	var noChannel utterance.Channel
	var noSource utterance.Source
	var noWords utterance.Words
	for name, b := range map[string]utterance.ArrivalBuilder{
		"no place":   utterance.NewArrivalBuilder(noPlace).At(at).Channel(utterance.ChannelPersona()).Source(utterance.SourceOwnerApp()).Words(words),
		"no time":    utterance.NewArrivalBuilder(place).At(instant.At(time.Time{})).Channel(utterance.ChannelPersona()).Source(utterance.SourceOwnerApp()).Words(words),
		"no channel": utterance.NewArrivalBuilder(place).At(at).Channel(noChannel).Source(utterance.SourceOwnerApp()).Words(words),
		"no source":  utterance.NewArrivalBuilder(place).At(at).Channel(utterance.ChannelTerminal()).Source(noSource).Words(words),
		"no words":   utterance.NewArrivalBuilder(place).At(at).Channel(utterance.ChannelTerminal()).Source(utterance.SourceOwnerTyped()).Words(noWords),
	} {
		if b.Build().IsOk() {
			t.Errorf("a line with %s joined", name)
		}
	}
}

// triageSeen is what a Triage tells its visitor.
type triageSeen struct {
	verdict           string
	task              utterance.TaskRef
	sorted, notOwner  bool
	reason            utterance.Reason
	model             utterance.Model
	prompt            utterance.PromptVersion
	pending, stateSet bool
}

func (s *triageSeen) VisitTriage(v utterance.Verdict, r utterance.Reason, m utterance.Model, p utterance.PromptVersion) {
	v.Accept(s)
	s.reason, s.model, s.prompt = r, m, p
}
func (s *triageSeen) VisitState(st utterance.State)    { s.stateSet = true; st.Accept(s) }
func (s *triageSeen) VisitPending()                    { s.pending = true }
func (s *triageSeen) VisitSorted()                     { s.sorted = true }
func (s *triageSeen) VisitTask(t utterance.TaskRef)    { s.verdict, s.task = "task", t }
func (s *triageSeen) VisitNewTask(t utterance.TaskRef) { s.verdict, s.task = "new_task", t }
func (s *triageSeen) VisitNotTask()                    { s.verdict = "not_task" }
func (s *triageSeen) VisitUnsure()                     { s.verdict = "unsure" }

// VisitNotOwner is the verdict, then again the state it leaves.
func (s *triageSeen) VisitNotOwner() {
	if s.verdict == "" {
		s.verdict = "not_owner"
		return
	}
	s.notOwner = true
}

// A triage needs its verdict, reason, model and prompt version; not owner leaves the line in that state, every other
// verdict sorts it.
func TestTriageSortsOrSetsNotOwner(t *testing.T) {
	reason := outcome.Must("reason", utterance.ParseReason("it is about the dentist"))
	model := outcome.Must("model", utterance.ParseModel("triage-model"))
	prompt := outcome.Must("prompt", utterance.ParsePromptVersion(2))
	task := outcome.Must("task", utterance.ParseTaskRef("t1"))
	for _, c := range []struct {
		verdict  utterance.Verdict
		name     string
		notOwner bool
	}{
		{utterance.VerdictTask(task), "task", false},
		{utterance.VerdictNewTask(task), "new_task", false},
		{utterance.VerdictNotTask(), "not_task", false},
		{utterance.VerdictUnsure(), "unsure", false},
		{utterance.VerdictNotOwner(), "not_owner", true},
	} {
		tr, f := outcome.Unpack(utterance.NewTriage(c.verdict, reason, model, prompt))
		if f != nil {
			t.Fatalf("%s refused: %v", c.name, f)
		}
		var seen triageSeen
		tr.Accept(&seen)
		hasTask := c.name == "task" || c.name == "new_task"
		if seen.verdict != c.name || seen.reason != reason || seen.model != model || seen.prompt != prompt ||
			(seen.task == task) != hasTask || !seen.stateSet || seen.pending || seen.notOwner != c.notOwner || seen.sorted == c.notOwner {
			t.Errorf("%s told %+v", c.name, seen)
		}
	}
	var noReason utterance.Reason
	if utterance.NewTriage(nil, reason, model, prompt).IsOk() || utterance.NewTriage(utterance.VerdictUnsure(), noReason, model, prompt).IsOk() {
		t.Fatal("a triage without its verdict or reason was taken")
	}
}

// A reader names both ends of a window, the end after the start.
func TestWindowNeedsBothEndsInOrder(t *testing.T) {
	since := instant.At(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC))
	until := instant.At(time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	if !utterance.NewWindow(since, until).IsOk() {
		t.Fatal("a window in order was refused")
	}
	for name, w := range map[string][2]instant.Instant{
		"no start": {instant.At(time.Time{}), until}, "no end": {since, instant.At(time.Time{})},
		"reversed": {until, since}, "empty": {since, since},
	} {
		if utterance.NewWindow(w[0], w[1]).IsOk() {
			t.Errorf("a window with %s was taken", name)
		}
	}
}
