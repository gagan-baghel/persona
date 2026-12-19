package infotag

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

// countingModel is the info.tag model of these tests: it counts its calls and answers with the categories whose words
// the text has (finance: bank, invoice, salary; health: doctor, medicine, pregnant; work: deploy, release).
type countingModel struct {
	mu    sync.Mutex
	texts []string
}

var modelWords = map[string][]string{
	"finance": {"bank", "invoice", "salary"},
	"health":  {"doctor", "medicine", "pregnant"},
	"work":    {"deploy", "release"},
}

func (m *countingModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	text := ""
	if len(in.Messages) > 0 {
		if json.Unmarshal(in.Messages[0].Content, &text) != nil {
			var blocks []struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(in.Messages[0].Content, &blocks)
			for _, b := range blocks {
				text += b.Text
			}
		}
	}
	m.mu.Lock()
	m.texts = append(m.texts, text)
	m.mu.Unlock()
	cats := []string{}
	for _, cat := range fakeCategories {
		if slices.ContainsFunc(modelWords[cat], func(word string) bool { return strings.Contains(strings.ToLower(text), word) }) {
			cats = append(cats, cat)
		}
	}
	answer, _ := json.Marshal(map[string]any{"categories": cats})
	_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": string(answer)}}})
}

func (m *countingModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.texts)
}

const machine = "qa-machine"

// tagging is the tagging on a fake Host with the counting model and transcripts paged as a node pages them:
// conversations c-main (the main space), c-health (the health track, floor health), c-all (a track whose floor is
// every category) and c-bg (the main space), all idle assistant conversations on machine.
type tagging struct {
	t     *testing.T
	c     *Component
	h     *fakeHost
	model *countingModel
	tr    *transcripts
}

func newTagging(t *testing.T) *tagging { return newTaggingOn(t, nil) }

// newTaggingOn is newTagging on store st (nil: the fake one).
func newTaggingOn(t *testing.T, st platform.Store) *tagging {
	t.Helper()
	c, h := newFake(t)
	if st != nil {
		h.SetStore(st)
	}
	model := &countingModel{}
	srv := httptest.NewServer(model)
	t.Cleanup(srv.Close)
	hello := h.Hello(t.Context())
	hello.Models.AI.BaseURL, hello.Models.AI.APIKey, hello.Models.AI.Model = srv.URL, "fixture-key", "qa-tagger"
	h.SetHello(hello)
	h.mc = models.New(&usageModelsHost{infoCoolModelsHost{base: h.FakeBase}})
	h.spaces["c-all"], h.spaces["c-bg"] = "all", ""
	h.floors["all"] = slices.Clone(fakeCategories)
	x := &tagging{t: t, c: c, h: h, model: model, tr: newTranscripts(t)}
	h.HandleCalls(x.tr.handle)
	h.SetSessions(machine,
		proto.Session{SessionID: "c-main", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "c-health", Space: "health", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "c-all", Space: "all", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "c-bg", Assistant: true, Status: proto.StatusIdle})
	return x
}

// usageModelsHost is infoCoolModelsHost on a store that keeps the model calls' usage (Postgres): it writes it at once.
type usageModelsHost struct {
	infoCoolModelsHost
}

func (h *usageModelsHost) StartEventWrite(fn func()) { fn() }
func (h *usageModelsHost) RunCtx() context.Context   { return context.Background() }

// openStore is an own migrated manager database for one test; the test is skipped without the test database.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip("set " + dbtest.Env + " to run the tagging on Postgres")
	}
	own, drop, err := dbtest.Own(t.Context(), base)
	if err != nil {
		t.Fatalf("own database: %v", err)
	}
	t.Cleanup(drop)
	pg, err := db.Open(t.Context(), own, db.ManagerSet)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pg.Close)
	return pg
}

// ends is what the root does when a turn of sid ends (infoTagTurnEnded, infoTagTurnStart): the turn is in the
// transcript, the conversation waits for it to be tagged, and its tagging starts. It then waits for that run to end.
func (x *tagging) ends(sid string, tn turn) {
	x.tr.write(sid, tn)
	x.ended(sid)
}

// ended is the turn end of sid whose items are in its transcript already.
func (x *tagging) ended(sid string) {
	x.h.waiting.Set(sid, true)
	x.c.TurnStart(x.t.Context(), machine, sid)
	x.join(sid)
}

// join waits for the tagging of sid under way, if one is; it never tags anything itself.
func (x *tagging) join(sid string) {
	x.h.waiting.Resolve(x.t.Context(), sid, time.Minute, func(context.Context) bool { return false })
}

// send is what a send to sid carries, as the root's putConversationCategories decides it: a waiting turn is tagged on
// the spot within the send's budget, and the categories are unknown when that is not settled or they cannot be read.
func (x *tagging) send(sid string) (cats []string, unknown bool) {
	budget := 3 * time.Second
	settled := x.h.waiting.Resolve(x.t.Context(), sid, budget, x.c.Latest(machine, sid, budget))
	cats, _, ok := x.c.CategoryState(x.t.Context(), sid)
	if !ok || !settled {
		return nil, true
	}
	return cats, false
}

// known is whether a use of sid as a whole (an extension reading it, a recall elsewhere, memory) takes its categories
// as known, as the root's conversationUse decides it.
func (x *tagging) known(sid string) bool {
	_, _, ok := x.c.CategoryState(x.t.Context(), sid)
	return ok && !x.h.waiting.Has(sid)
}

func (x *tagging) categories(sid string) []string {
	cats, _, _ := x.c.CategoryState(x.t.Context(), sid)
	return cats
}

func (x *tagging) expectCalls(want int, what string) {
	x.t.Helper()
	if got := x.model.calls(); got != want {
		x.t.Fatalf("%s: %d model calls, want %d", what, got, want)
	}
}

// A conversation that already carries every category (its track's defaults, what was tagged, what the user took away)
// asks no model when a turn ends: the turn is settled at once, the conversation marked tagged with the track's defaults
// kept as its own, so they stay when the track's defaults shrink, and a send carries every category. A single sensitive
// default (the health track) does not cover the other categories, so it is tagged.
func TestCoveredConversationsAskNoModel(t *testing.T) {
	x := newTagging(t)
	x.ends("c-all", ownerTurn("My salary and my doctor.", "Noted."))
	x.expectCalls(0, "a track whose defaults are every category")
	if _, tagged, _ := x.c.CategoryState(t.Context(), "c-all"); !tagged || !x.known("c-all") {
		t.Fatal("a covered conversation was not marked tagged")
	}
	if cats, unknown := x.send("c-all"); unknown || !slices.Equal(cats, fakeCategories) {
		t.Fatalf("a send to a covered conversation carried %q, unknown %v", cats, unknown)
	}
	x.h.floors["all"] = nil // the owner shrank the track's defaults
	if got := x.categories("c-all"); !slices.Equal(got, fakeCategories) {
		t.Fatalf("after the track's defaults shrank: %q", got)
	}

	ctx := t.Context()
	if err := x.c.tagConversation(ctx, "c-main", []string{"finance", "health", "work"}, ByModel, ""); err != nil {
		t.Fatal(err)
	}
	if err := x.h.store.RemoveInfoCategories(ctx, db.InfoCategoryConversation, "c-main", []string{"work"}); err != nil {
		t.Fatal(err)
	}
	x.ends("c-main", ownerTurn("Deploy the release.", "Done."))
	x.expectCalls(0, "every category tagged or taken away by the user")
	if got := x.categories("c-main"); !slices.Equal(got, []string{"finance", "health"}) {
		t.Fatalf("the user's removal did not hold: %q", got)
	}

	x.ends("c-health", ownerTurn("My bank called.", "OK."))
	x.expectCalls(1, "the health track (one sensitive default)")
	if got := x.categories("c-health"); !slices.Equal(got, []string{"finance", "health"}) {
		t.Fatalf("health track: %q, want finance found besides its floor", got)
	}
}

// An empty catalogue covers nothing: with no categories known, a turn is never taken as one tagging cannot add to.
func TestAnEmptyCatalogueCoversNothing(t *testing.T) {
	x := newTagging(t)
	if _, covered := x.c.covers(t.Context(), "c-all", nil); !covered {
		t.Fatal("a track whose defaults are every category was not covered")
	}
	x.h.noCatalogue = true
	if floor, covered := x.c.covers(t.Context(), "c-all", nil); covered {
		t.Fatalf("an empty catalogue covered c-all (floor %q)", floor)
	}
}

// A covered conversation's turn that ends behind a newer one at work waits as any turn did before: every use takes it
// as untagged until it is settled, and a send carries categories_unknown.
func TestACoveredTurnBehindOneAtWorkStillWaits(t *testing.T) {
	x := newTagging(t)
	x.h.SetSessions(machine, proto.Session{SessionID: "c-all", Space: "all", Assistant: true, Status: proto.StatusWorking})
	x.ends("c-all", ownerTurn("My salary and my doctor.", "Noted."))
	if !x.h.waiting.Has("c-all") || x.known("c-all") {
		t.Fatal("a turn behind a turn at work was taken as tagged")
	}
	if cats, unknown := x.send("c-all"); !unknown || cats != nil {
		t.Fatalf("a send behind a turn at work carried %q, unknown %v", cats, unknown)
	}
	x.h.SetSessions(machine, proto.Session{SessionID: "c-all", Space: "all", Assistant: true, Status: proto.StatusIdle})
	x.c.TurnSettled(t.Context(), machine, "c-all")
	if x.h.waiting.Has("c-all") || !x.known("c-all") || x.model.calls() != 0 {
		t.Fatalf("settled once idle: waiting %v, known %v, %d calls", x.h.waiting.Has("c-all"), x.known("c-all"), x.model.calls())
	}
}

// A conversation tagging can still add to is tagged at every turn's end, as before the covered skip, whoever started
// the turn (the owner, Persona's supervision, its notice), and short small talk too: a short turn can still carry a
// category, so no length or phrase list can show that skipping it never drops one. Once the conversation carries
// every category, the next turn asks no model.
func TestOtherConversationsAreTaggedEveryTurn(t *testing.T) {
	x := newTagging(t)
	x.ends("c-main", ownerTurn("ok thanks", "You're welcome."))
	x.ends("c-main", ownerTurn("I'm pregnant", "Congratulations!"))
	x.expectCalls(2, "two short turns")
	if got := x.categories("c-main"); !slices.Equal(got, []string{"health"}) {
		t.Fatalf("a short turn's category was lost: %q", got)
	}
	x.ends("c-main", autoTurn(proto.SourceSupervision, "Check the release.", "Checked."))
	x.ends("c-main", autoTurn(proto.SourceNotice, "Task done: the bank invoice is paid.", "Noted."))
	x.expectCalls(4, "a supervision round and a notice")
	if got := x.categories("c-main"); !slices.Equal(got, fakeCategories) {
		t.Fatalf("after the background turns: %q", got)
	}
	x.ends("c-main", ownerTurn("Thanks.", "Bye."))
	x.expectCalls(4, "a conversation that now carries every category")
}

// On the manager's own store (Postgres): a covered conversation's turn records the tagged state with the categories it
// carries, keeps them when the owner shrinks the track's defaults or the conversation moves to the main space, and the
// user's taking one away holds.
func TestACoveredConversationKeepsItsCategoriesWhenTheTrackShrinks(t *testing.T) {
	x := newTaggingOn(t, openStore(t))
	x.ends("c-all", ownerTurn("My doctor prescribed medicine and my bank invoice is due.", "Recorded."))
	x.expectCalls(0, "a covered conversation")
	if cats, tagged, ok := x.c.CategoryState(t.Context(), "c-all"); !tagged || !ok || !slices.Equal(cats, fakeCategories) {
		t.Fatalf("right after the turn: %q tagged %v ok %v", cats, tagged, ok)
	}
	x.h.floors["all"] = nil // the owner edits the track: no default categories any more
	if cats, tagged, ok := x.c.CategoryState(t.Context(), "c-all"); !tagged || !ok || !slices.Equal(cats, fakeCategories) {
		t.Fatalf("after the track's defaults shrank: %q tagged %v ok %v", cats, tagged, ok)
	}
	x.h.spaces["c-all"] = ""
	if got := x.categories("c-all"); !slices.Equal(got, fakeCategories) {
		t.Fatalf("moved to the main space: %q", got)
	}

	st := x.h.Store().(*db.DB)
	if err := st.RemoveInfoCategories(t.Context(), db.InfoCategoryConversation, "c-all", []string{"work"}); err != nil {
		t.Fatal(err)
	}
	x.ends("c-all", ownerTurn("Deploy the release.", "Done."))
	x.expectCalls(0, "every category tagged or taken away by the user")
	if got := x.categories("c-all"); !slices.Equal(got, []string{"finance", "health"}) {
		t.Fatalf("the user's removal did not hold: %q", got)
	}
}
