package source

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// A row says when a voice call passed the words on, with the owner's own lines the call carried, and names the parts
// that look pasted with the words without them, so a reader of the owner's words can leave them out (#28296).
func TestOwnerMessagesMarkVoiceAndPastedWords(t *testing.T) {
	from := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	in := from.Add(5 * time.Hour)
	voice := prompts.RenderVoiceDelegated(prompts.VoiceDelegated{Lang: "en", Task: "Find the flight confirmation and add it to my calendar.",
		History: []prompts.VoiceLine{{Role: "user", Text: "Um, the flight on Friday, can you put it in my calendar?"}, {Role: "assistant", Text: "Sure."}}})
	withLog := "Why does the nightly job fail?\n2026-11-09 23:00:01 INFO job started\n2026-11-09 23:00:09 ERROR timeout after 8s"
	h := (&fakeHost{owners: true,
		persona:  []proto.Session{{MachineID: "hub", SessionID: "main", Title: "Persona", UpdatedAt: in}},
		machines: []fakeMachine{{id: "hub", name: "Hub", reachable: true}},
		pages: &ownerPages{items: map[string][]proto.Item{"hub/main": {
			ownerText(1, in, voice),
			ownerText(2, in.Add(time.Minute), withLog),
			ownerText(3, in.Add(2*time.Minute), "Thanks, that is all for today."),
		}}},
	}).start(t)
	r := New(h)
	t.Cleanup(r.Close)
	res, _, err := askOwner(t, r, context.Background(), map[string]any{"since": "2026-11-10", "until": "2026-11-11"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Messages) != 3 {
		t.Fatalf("rows %+v", res.Messages)
	}
	v, p, plain := res.Messages[0], res.Messages[1], res.Messages[2]
	if v.Via != assistantwire.AssistantMessageViaVoice || v.Text != "Find the flight confirmation and add it to my calendar." ||
		!slices.Equal(v.Spoken, []string{"Um, the flight on Friday, can you put it in my calendar?"}) || v.Source != ownerSourceApp {
		t.Errorf("the voice row: %+v", v)
	}
	if !slices.Equal(p.Pasted, []assistantwire.AssistantPastedKind{assistantwire.AssistantPastedLog}) || p.OwnText != "Why does the nightly job fail?" || p.Text != withLog {
		t.Errorf("the pasted row: %+v", p)
	}
	if plain.Via != "" || plain.Pasted != nil || plain.OwnText != "" || plain.Spoken != nil {
		t.Errorf("the plain row has marks: %+v", plain)
	}
}
