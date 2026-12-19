package fleetlive

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/proto"
)

// Persona Link's "Needs you" summary of given agents and cards (fleet_attention.go linkAttention): its cap, its texts,
// its order, and which card stands for an agent. The summary of the shared fixtures and of the fleet's own inputs, and
// the cards that go through a Service, are the root's fleet_attention_test.go's.

// allTold is every card of ixs as told to the apps.
func allTold(ixs []proto.Interaction) map[string]bool {
	told := map[string]bool{}
	for _, ix := range ixs {
		told[ix.ID] = true
	}
	return told
}

// Twenty items at most, the rest counted in more; the texts clipped; the largest summary far below what a post and
// the link take.
func TestLinkAttentionCapsAndClips(t *testing.T) {
	long := strings.Repeat("<", 300) // escaped in JSON: the most bytes a rune can cost there
	var agents []Input
	var ixs []proto.Interaction
	at := time.Date(2026, 11, 9, 7, 0, 0, 123456789, time.UTC)
	for i := range 23 {
		sid := fmt.Sprintf("%064d", i)
		agents = append(agents, Input{Machine: long, Session: &proto.Session{MachineID: strings.Repeat("m", 64), SessionID: sid,
			State: proto.StateNeedsYou, Title: long, SpaceName: long, SlotName: long}})
		ixs = append(ixs, proto.Interaction{ID: strings.Repeat("i", 60) + fmt.Sprint(i), MachineID: strings.Repeat("m", 64), SessionID: sid,
			Kind: proto.IxQuestion, CreatedAt: at, Questions: []proto.Question{{Question: long}}})
	}
	a := linkAttention("en", agents, ixs, allTold(ixs))
	if a.NeedsYou != 23 || a.More != 3 || len(a.Items) != link.AttentionMaxItems {
		t.Fatalf("needs_you %d more %d items %d", a.NeedsYou, a.More, len(a.Items))
	}
	it := a.Items[0]
	if utf8.RuneCountInString(it.Title) != linkTextMax || utf8.RuneCountInString(it.Place) != linkTextMax ||
		utf8.RuneCountInString(it.Detail) != linkDetailMax || !strings.HasSuffix(it.Title, "…") || it.Since != "2026-11-09T07:00:00Z" {
		t.Fatalf("item %+v", it)
	}
	exact := strings.Repeat("t", linkTextMax)
	if it := linkAttention("en", []Input{{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: "s",
		Title: exact, State: proto.StateNeedsYou}}}, nil, nil).Items[0]; it.Title != exact {
		t.Fatalf("a title of exactly %d runes was cut: %q", linkTextMax, it.Title)
	}
	a.Rev, a.WebURL = strings.Repeat("f", 16), "https://hub.example.com/"+strings.Repeat("p", 200)
	b, _ := json.Marshal(link.Message{Type: "attention", Attention: &a})
	if len(b) >= link.AttentionBodyMax || len(b) >= 1<<20 {
		t.Fatalf("the largest summary is %d bytes: over the post cap %d or the link's read limit", len(b), link.AttentionBodyMax)
	}
}

// The newest first: past the cap the oldest go to more, so an agent that just started waiting is always listed and
// Persona Link can notify it. A card's time counts, else when the agent went "Needs you".
func TestLinkAttentionKeepsTheNewest(t *testing.T) {
	at := time.Date(2026, 11, 9, 7, 0, 0, 0, time.UTC)
	var agents []Input
	var ixs []proto.Interaction
	for i := range 22 { // cards oldest first, as the fleet keeps them
		sid := fmt.Sprintf("s-%02d", i)
		agents = append(agents, Input{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: sid, State: proto.StateNeedsYou}})
		ixs = append(ixs, proto.Interaction{ID: "ix-" + sid, MachineID: "mac", SessionID: sid, Kind: proto.IxPermission, OutwardWrite: true,
			CreatedAt: at.Add(time.Duration(i) * time.Minute)})
	}
	agents = append(agents, Input{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: "s-dialog",
		State: proto.StateNeedsYou, StateSince: at.Add(time.Hour)}}) // a terminal dialog newer than every card
	a := linkAttention("en", agents, ixs, allTold(ixs))
	var got []string
	for _, it := range a.Items {
		got = append(got, it.SessionID)
	}
	if a.NeedsYou != 23 || a.More != 3 || len(got) != link.AttentionMaxItems || got[0] != "s-dialog" || got[1] != "s-21" ||
		got[19] != "s-03" || slices.Contains(got, "s-02") || a.Items[0].Since != "2026-11-09T08:00:00Z" {
		t.Fatalf("needs_you %d more %d items %v", a.NeedsYou, a.More, got)
	}
}

// fleetInputs reads the sessions, then the cards. A card answered in between leaves a row that counts a card no
// longer read: listed as the web badge counts it, but not notified, as no terminal dialog waits there. A card raised in
// between and not decided on yet does not notify either. The Live Activity shows the first as a dialog, as it did.
func TestLinkAttentionCardsReadApartFromTheirRows(t *testing.T) {
	answered := []Input{{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: "s-1", State: proto.StateNeedsYou,
		PendingInteractions: 1}}}
	if a := linkAttention("en", answered, nil, nil); a.NeedsYou != 1 || a.Items[0].Kind != proto.IxScreen || a.Items[0].Notify {
		t.Fatalf("a card answered between the reads: %+v", a)
	}
	if st := buildFleet(answered, nil); st.NeedsYou != 1 || st.Items[0].Kind != proto.IxScreen {
		t.Fatalf("Live Activity %+v", st)
	}
	raised := []Input{{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: "s-1", State: proto.StateNeedsYou}}}
	ixs := []proto.Interaction{{ID: "ix-1", MachineID: "mac", SessionID: "s-1", Kind: proto.IxPermission, OutwardWrite: true, CreatedAt: time.Now()}}
	if a := linkAttention("en", raised, ixs, nil); a.NeedsYou != 1 || a.Items[0].InteractionID != "ix-1" || a.Items[0].Notify {
		t.Fatalf("a card raised between the reads: %+v", a)
	}
}

// The card that stands for an agent is its oldest one handed to the user, whatever came before it; only an agent
// with none is listed by a card it does not notify for (one being decided on), and it notifies once one is handed.
func TestLinkAttentionStandsByTheHandedCard(t *testing.T) {
	at := time.Date(2026, 11, 9, 7, 0, 0, 0, time.UTC)
	agents := []Input{{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: "s-1", State: proto.StateNeedsYou}}}
	deciding := proto.Interaction{ID: "ix-deciding", MachineID: "mac", SessionID: "s-1", Kind: proto.IxQuestion, CreatedAt: at, Delegating: true}
	undecided := proto.Interaction{ID: "ix-undecided", MachineID: "mac", SessionID: "s-1", Kind: proto.IxPlan, CreatedAt: at.Add(time.Minute)}
	handed := proto.Interaction{ID: "ix-handed", MachineID: "mac", SessionID: "s-1", Kind: proto.IxPermission, OutwardWrite: true, CreatedAt: at.Add(2 * time.Minute)}
	for _, tc := range []struct {
		ixs    []proto.Interaction
		told   map[string]bool
		stands string
		since  string
		notify bool
	}{
		{[]proto.Interaction{deciding, undecided, handed}, map[string]bool{"ix-deciding": true, "ix-handed": true}, "ix-handed", "07:02", true},
		{[]proto.Interaction{deciding, undecided}, map[string]bool{"ix-deciding": true}, "ix-deciding", "07:00", false},
		{[]proto.Interaction{undecided}, nil, "ix-undecided", "07:01", false},
		{[]proto.Interaction{undecided}, map[string]bool{"ix-undecided": true}, "ix-undecided", "07:01", true},
	} {
		a := linkAttention("en", agents, tc.ixs, tc.told)
		it := a.Items[0]
		if a.NeedsYou != 1 || it.InteractionID != tc.stands || it.Since != "2026-11-09T"+tc.since+":00Z" || it.Notify != tc.notify {
			t.Errorf("cards %v told %v: %+v; want %s since %s notify %v", len(tc.ixs), tc.told, it, tc.stands, tc.since, tc.notify)
		}
	}
}

// The same agents and cards read in any order give the same summary, so a look that changes nothing sends nothing: cards
// of the same time stand by id, items of the same time go by machine and session.
func TestLinkAttentionSameInAnyOrder(t *testing.T) {
	at := time.Date(2026, 11, 9, 7, 0, 0, 0, time.UTC)
	var agents []Input
	var ixs []proto.Interaction
	for i := range 23 {
		sid := fmt.Sprintf("s-%02d", i)
		agents = append(agents, Input{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: sid, State: proto.StateNeedsYou}})
		for j := range 2 { // two cards of the same time each
			ixs = append(ixs, proto.Interaction{ID: fmt.Sprintf("ix-%s-%d", sid, j), MachineID: "mac", SessionID: sid, Kind: proto.IxPermission, OutwardWrite: true, CreatedAt: at})
		}
	}
	want := linkAttention("en", agents, ixs, allTold(ixs))
	if want.More != 3 || want.Items[0].InteractionID != "ix-s-00-0" {
		t.Fatalf("summary %+v", want)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		a, x := slices.Clone(agents), slices.Clone(ixs)
		rng.Shuffle(len(a), func(i, j int) { a[i], a[j] = a[j], a[i] })
		rng.Shuffle(len(x), func(i, j int) { x[i], x[j] = x[j], x[i] })
		if got := linkAttention("en", a, x, allTold(ixs)); !reflect.DeepEqual(got, want) {
			t.Fatalf("another order gave another summary:\n%+v\nwant\n%+v", got, want)
		}
	}
}

// The list is the badge's by the same rows: a card read after a row that said working or idle (fleetInputs reads the
// rows, then the cards) is not listed until its row says "Needs you", announced or not. The Live Activity keeps its
// own rule and shows the card.
func TestLinkAttentionCountsByTheRow(t *testing.T) {
	ixs := []proto.Interaction{{ID: "ix-1", MachineID: "mac", SessionID: "s-1", Kind: proto.IxPermission, OutwardWrite: true, CreatedAt: time.Now()}}
	for _, state := range []string{proto.StateWorking, proto.StateIdle} {
		agents := []Input{{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: "s-1", State: state}}}
		for _, told := range []map[string]bool{nil, {"ix-1": true}} {
			if a := linkAttention("en", agents, ixs, told); a.NeedsYou != 0 || len(a.Items) != 0 {
				t.Errorf("row %s, told %v: %+v", state, told, a)
			}
		}
		if st := buildFleet(agents, ixs); st.NeedsYou != 1 {
			t.Errorf("Live Activity, row %s: %+v", state, st)
		}
	}
}
