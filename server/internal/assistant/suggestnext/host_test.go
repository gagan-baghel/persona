package suggestnext

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost is the suggestion's Host on the platform's fake: the switch off and no chat open, so only an agent's own
// reported step is offered (the model's suggestion runs through the whole Service in the root's tests).
type fakeHost struct {
	*platformtest.FakeBase
	mu        sync.Mutex
	published []string
}

var _ Host = (*fakeHost)(nil)

// DeliveryCloseout takes a reply's record from its last "<closeout" on; the root reads the record's ownership rules.
func (h *fakeHost) DeliveryCloseout(text string) string {
	if i := strings.LastIndex(text, "<closeout"); i >= 0 {
		return text[i:]
	}
	return ""
}

func (h *fakeHost) FullItem(context.Context, string, string, string) (proto.Item, error) {
	return proto.Item{}, errors.New("no whole item in this fake")
}

func (h *fakeHost) LastTurn(items []proto.Item) []proto.Item { return items }

func (h *fakeHost) Models() *models.Component { return nil }

func (h *fakeHost) NextSuggestionsOn(context.Context) bool { return false }

func (h *fakeHost) PublishSessions(machine string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.published = append(h.published, machine)
}

func (h *fakeHost) SessionWatched(string, string) bool { return false }

func (h *fakeHost) TurnFailed(sess proto.Session) bool { return sess.TurnError != "" }

// newFake is the component on a fake Host whose machine "mac" answers session.items with an agent's final record that
// offers step, and the channel that gets every call's end.
func newFake(t *testing.T, step string) (*Component, *fakeHost, chan string) {
	t.Helper()
	h := &fakeHost{FakeBase: platformtest.NewBase(t)}
	h.HandleCalls(func(_ context.Context, device, method string, _ any) (any, error) {
		if device != "mac" || method != "session.items" {
			return nil, errors.New("unexpected call " + device + " " + method)
		}
		record := "Reviewed.\n<closeout status=\"done\">\nnext: " + step + "\n</closeout>"
		return map[string]any{"items": []proto.Item{{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: record}}}, nil
	})
	c := New(h)
	ended := make(chan string, 4)
	c.nextSug.done = func(_, _, text string) { ended <- text }
	return c, h, ended
}

func waitEnd(t *testing.T, ended chan string) string {
	t.Helper()
	select {
	case text := <-ended:
		return text
	case <-time.After(5 * time.Second):
		t.Fatal("no suggestion call ended")
		return ""
	}
}

func TestTurnEndedOffersTheReportedStepUntilDropped(t *testing.T) {
	const step = "Draft the summary."
	c, h, ended := newFake(t, step)
	sess := codexSession()
	sess.Status = proto.StatusDone
	if !c.TurnEnded("mac", sess) {
		t.Fatal("no suggestion started for a finished standalone turn")
	}
	if got := waitEnd(t, ended); got != step {
		t.Fatalf("offered %q, want %q", got, step)
	}
	h.mu.Lock()
	published := append([]string(nil), h.published...)
	h.mu.Unlock()
	if len(published) != 1 || published[0] != "mac" {
		t.Fatalf("session lists told again for %v, want once for mac", published)
	}
	shown := c.Suggestions("mac")
	if r := shown["cx1"]; r.text != step || !r.proposed {
		t.Fatalf("suggestions %+v", shown)
	}
	if other := c.Suggestions("another-machine"); len(other) != 0 {
		t.Fatalf("another machine got %+v", other)
	}
	Decorate(&sess, shown, pushRisky)
	if sess.Suggestion != step || sess.SuggestionRisky {
		t.Fatalf("listed %q risky=%v", sess.Suggestion, sess.SuggestionRisky)
	}
	if !c.Drop("mac", "cx1") {
		t.Fatal("Drop found no suggestion to drop")
	}
	if len(c.Suggestions("mac")) != 0 || c.Drop("mac", "cx1") {
		t.Fatal("the dropped suggestion is still kept")
	}
}

func TestTurnEndedStartsNothingWhereTheRulesSayNo(t *testing.T) {
	failed := codexSession()
	failed.TurnError = "API Error: 500"
	sub := codexSession()
	sub.IsSubagent = true
	waiting := codexSession()
	waiting.PendingInteractions = 1
	for name, sess := range map[string]proto.Session{"failed turn": failed, "subagent": sub, "card waiting": waiting} {
		t.Run(name, func(t *testing.T) {
			c, h, ended := newFake(t, "Fix both.")
			if c.TurnEnded("mac", sess) {
				t.Fatal("a suggestion started")
			}
			select {
			case text := <-ended:
				t.Fatalf("a call ended with %q", text)
			case <-time.After(50 * time.Millisecond):
			}
			h.mu.Lock()
			published := len(h.published)
			h.mu.Unlock()
			if len(c.Suggestions("mac")) != 0 || published != 0 {
				t.Fatal("something was offered")
			}
		})
	}
}
