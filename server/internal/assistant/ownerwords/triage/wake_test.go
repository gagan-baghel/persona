package triage_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
)

// byTitle answers each line attached to the task its words name before a colon ("Ship the release: go ahead").
func byTitle(in prompts.OwnerWordsTriageInput) string {
	var out []string
	for _, l := range in.Lines {
		title, _, _ := strings.Cut(l.Text, ":")
		out = append(out, `{"id":"`+l.ID+`","decision":"attach","task":"`+taskShown(in, title)+`","reason":"Its task."}`)
	}
	return rows(out...)
}

// newWakeWorld is a world whose open tasks wait on the owner or not, with their supervisors: "Ship the release" waits on
// the owner's decision and "Renew the cert" on the owner's action, both supervised by lead-1; "Tidy the docs" waits on
// someone else (external); "Plan the trip" waits on the owner but nobody supervises it. The owner's time is UTC+8.
func newWakeWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, byTitle)
	now := time.Now()
	w.st.Tasks = []db.TriageTask{{ID: "todo_ship", Title: "Ship the release", UpdatedAt: now}, {ID: "todo_cert", Title: "Renew the cert", UpdatedAt: now},
		{ID: "todo_docs", Title: "Tidy the docs", UpdatedAt: now}, {ID: "todo_trip", Title: "Plan the trip", UpdatedAt: now}}
	w.st.Waiting = map[string]string{"todo_ship": db.WaitingKindOwnerDecision, "todo_cert": db.WaitingKindOwnerAction, "todo_docs": db.WaitingKindExternal,
		"todo_trip": db.WaitingKindOwnerDecision}
	w.host.Supervisors = map[string]string{"todo_ship": "lead-1", "todo_cert": "lead-1", "todo_docs": "lead-1"}
	w.host.SetLocation(time.FixedZone("UTC+8", 8*3600))
	return w
}

func (w *world) round(t *testing.T) {
	t.Helper()
	if _, err := w.t.Now(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// at is how a wake shows when line id was written: the owner's month, day and time.
func (w *world) at(id int64) string {
	return w.row(id).At.In(time.FixedZone("UTC+8", 8*3600)).Format("01-02 15:04")
}

// A round that attaches the owner's new words to a task waiting on the owner (a decision or an action) tells the task's
// supervisor, once per task, with the words, when and where they were written; the task is left as it was. A task that
// waits on someone else, or that nobody supervises, wakes nobody, and a line written in the supervisor's own conversation is
// not told (it was read there).
func TestARoundWakesTheSupervisorOfATaskWaitingOnTheOwner(t *testing.T) {
	w := newWakeWorld(t)
	w.run(t)
	a := w.put(5*time.Minute, "chat-1", "Ship the release: go ahead", chat)
	w.put(4*time.Minute, "lead-1", "Ship the release: and tag it", chat)
	w.put(3*time.Minute, "chat-1", "Tidy the docs: later", chat)
	w.put(2*time.Minute, "chat-1", "Plan the trip: Rome", chat)
	e := w.put(time.Minute, "term-1", "Renew the cert: done, renewed it", input)
	w.round(t)
	if links := w.st.Links(); len(links) != 5 {
		t.Fatalf("links = %+v, want the five lines attached", links)
	}
	woken := w.host.Woken()
	if len(woken) != 2 || woken[0].Task != "todo_ship" || woken[1].Task != "todo_cert" {
		t.Fatalf("woken = %+v, want the supervisors of the release, then of the cert", woken)
	}
	ship, cert := woken[0], woken[1]
	if want := w.at(a) + ` in "tab chat-1": "Ship the release: go ahead"`; ship.Key != "line:"+strconv.FormatInt(a, 10) ||
		!strings.Contains(ship.Detail, want) || !strings.Contains(ship.Detail, "owner's decision") || strings.Contains(ship.Detail, "tag it") {
		t.Errorf("the release's wake = %+v, want %q on the owner's decision, without the line from lead-1", ship, want)
	}
	if want := w.at(e) + ` in "tab term-1": "Renew the cert: done, renewed it"`; cert.Key != "line:"+strconv.FormatInt(e, 10) ||
		!strings.Contains(cert.Detail, want) || !strings.Contains(cert.Detail, "owner's action") {
		t.Errorf("the cert's wake = %+v, want %q on the owner's action", cert, want)
	}
	if got := w.st.Waiting["todo_ship"]; got != db.WaitingKindOwnerDecision {
		t.Errorf("the release waits on %q, want it unchanged", got)
	}
}

// An owner ask open on a task waits on the owner's decision without a waiting_kind (#33400): execution state
// waiting_owner, or, where none is recorded, a pending needs_user review. A recorded state other than waiting_owner, or
// neither, wakes nobody.
func TestAnOpenOwnerAskWaitsOnTheOwner(t *testing.T) {
	w := newWakeWorld(t)
	w.st.Waiting, w.host.Supervisors["todo_trip"] = nil, "lead-1"
	w.st.Execution = map[string]string{"todo_ship": "waiting_owner", "todo_cert": "running"}
	w.st.Supervision = map[string]string{"todo_cert": "needs_user", "todo_docs": "needs_user"}
	w.run(t)
	for i, words := range []string{"Ship the release: go ahead", "Renew the cert: renew it", "Tidy the docs: fine", "Plan the trip: Rome"} {
		w.put(time.Duration(4-i)*time.Minute, "chat-1", words, chat)
	}
	w.round(t)
	woken := w.host.Woken()
	if len(woken) != 2 || woken[0].Task != "todo_ship" || woken[1].Task != "todo_docs" ||
		!strings.Contains(woken[0].Detail, "owner's decision") || !strings.Contains(woken[1].Detail, "owner's decision") {
		t.Fatalf("woken = %+v, want the release's and the docs' supervisors told of the owner's decision", woken)
	}
}

// A task's supervisor is told at most once in 15 minutes: what is attached meanwhile is held and goes in one message
// once they have passed; what is held for a task that stopped waiting on the owner meanwhile is not told.
func TestAWakeHoldsWhatComesWithinFifteenMinutes(t *testing.T) {
	w := newWakeWorld(t)
	var clock atomic.Int64
	start := time.Now()
	triage.SetNow(w.t, func() time.Time { return start.Add(time.Duration(clock.Load())) })
	w.run(t)
	next := func(t *testing.T, after time.Duration, text string) int64 {
		t.Helper()
		clock.Store(int64(after))
		id := w.put(time.Minute-after, "chat-"+strconv.Itoa(int(after/time.Minute)), text, chat)
		w.round(t)
		return id
	}
	flush := func(after time.Duration) {
		clock.Store(int64(after))
		triage.Flush(w.t, t.Context())
	}
	next(t, 0, "Ship the release: go ahead")
	if woken := w.host.Woken(); len(woken) != 1 {
		t.Fatalf("woken = %+v, want one wake", woken)
	}
	next(t, 3*time.Minute, "Ship the release: deleted instruction")
	if err := w.st.DropOwnerUtterances(t.Context(), "mac-1", "chat-3"); err != nil {
		t.Fatal(err)
	}
	b := next(t, 5*time.Minute, "Ship the release: but not on Friday")
	flush(10 * time.Minute)
	c := next(t, 12*time.Minute, "Ship the release: Monday is fine")
	flush(14 * time.Minute)
	if woken := w.host.Woken(); len(woken) != 1 {
		t.Fatalf("woken = %+v, want none more within 15 minutes", woken)
	}
	flush(16 * time.Minute)
	woken := w.host.Woken()
	if len(woken) != 2 || strings.Contains(woken[1].Detail, "deleted instruction") || woken[1].Key != "line:"+strconv.FormatInt(c, 10) || !strings.Contains(woken[1].Detail, "not on Friday") ||
		!strings.Contains(woken[1].Detail, "Monday is fine") || strings.Index(woken[1].Detail, "Friday") > strings.Index(woken[1].Detail, "Monday") {
		t.Fatalf("woken = %+v, want a second wake with lines %d and %d, oldest first", woken, b, c)
	}
	next(t, 20*time.Minute, "Ship the release: actually wait")
	w.st.Waiting["todo_ship"] = ""
	flush(40 * time.Minute)
	if woken := w.host.Woken(); len(woken) != 2 {
		t.Fatalf("woken = %+v, want nothing told of a task that no longer waits on the owner", woken)
	}
}

// Only new lines wake: not one written over an hour before its round (twice the owner's interval when longer), not one
// the backfill wrote, not one written before the loop saw the triage turned on. They are attached all the same.
func TestOnlyNewLinesWake(t *testing.T) {
	w := newWakeWorld(t)
	w.run(t)
	old := w.put(61*time.Minute, "chat-1", "Ship the release: go ahead", chat)
	filled := w.st.Put(db.OwnerUtteranceRow{At: time.Now().Add(-time.Minute), Channel: db.UtteranceChannelPersona, MachineID: "mac-1",
		SessionID: "chat-2", ItemID: "item-filled", Text: "Ship the release: go", Source: db.UtteranceSourceOwnerApp,
		Evidence: []byte(`{"rule":"` + chat + `","backfill":true}`)})
	w.round(t)
	if links := w.st.Links(); links[old].TaskID != "todo_ship" || links[filled].TaskID != "todo_ship" {
		t.Fatalf("links = %+v, want both lines on the release", links)
	}
	if woken := w.host.Woken(); len(woken) != 0 {
		t.Fatalf("woken = %+v, want nobody for an old or a backfilled line", woken)
	}

	w.host.SetTriageSetting("false")
	triage.Due(w.t, t.Context(), time.Time{})
	before := w.put(2*time.Minute, "chat-3", "Renew the cert: renew it", chat)
	w.host.SetTriageSetting("true")
	triage.Due(w.t, t.Context(), time.Time{})
	after := w.put(-time.Second, "chat-4", "Renew the cert: today please", chat)
	w.round(t)
	if links := w.st.Links(); links[before].TaskID != "todo_cert" || links[after].TaskID != "todo_cert" {
		t.Fatalf("links = %+v, want both lines on the cert", links)
	}
	woken := w.host.Woken()
	if len(woken) != 1 || !strings.Contains(woken[0].Detail, "today please") || strings.Contains(woken[0].Detail, "renew it") {
		t.Fatalf("woken = %+v, want one wake with the line written after the triage was turned on", woken)
	}
}

// A window run (sorting a past window) wakes nobody, even for lines it attaches to a task waiting on the owner.
func TestAWindowRunWakesNobody(t *testing.T) {
	w := newWakeWorld(t)
	w.run(t)
	a := w.put(5*time.Minute, "chat-1", "Ship the release: go ahead", chat)
	now := time.Now()
	if _, err := w.t.Window(t.Context(), modapi.OwnerUtteranceWindow{Since: now.Add(-30 * time.Minute), Until: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-triage.WindowDone(w.t):
	case <-time.After(10 * time.Second):
		t.Fatal("the window run did not end")
	}
	if links := w.st.Links(); links[a].TaskID != "todo_ship" {
		t.Fatalf("links = %+v, want the line on the release", links)
	}
	if woken := w.host.Woken(); len(woken) != 0 {
		t.Fatalf("woken = %+v, want nobody for a window run", woken)
	}
}

// What the supervisor is told, in each of the owner's languages (UPDATE_GOLDEN=1 rewrites the goldens).
func TestTheWakeGolden(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			w := newWakeWorld(t)
			w.host.SetHello(assistantwire.Hello{Locale: string(lang)})
			w.run(t)
			w.st.Put(db.OwnerUtteranceRow{At: time.Now().Add(-2 * time.Minute), Channel: db.UtteranceChannelTerminal, MachineID: "mac-1",
				SessionID: "term-1", ItemID: "item-1", TabTitle: "release tab", Directory: "/work/app", Text: "Renew the cert: done",
				Source: db.UtteranceSourceOwnerApp, Evidence: []byte(`{"rule":"` + input + `"}`)})
			w.st.Put(db.OwnerUtteranceRow{At: time.Now().Add(-time.Minute), Channel: db.UtteranceChannelPersona, MachineID: "mac-1",
				SessionID: "chat-1", ItemID: "item-2", ConversationTitle: "Morning plan", TabTitle: "tab", Text: "Renew the cert:\n  it is renewed",
				Source: db.UtteranceSourceOwnerApp, Evidence: []byte(`{"rule":"` + chat + `"}`)})
			w.round(t)
			woken := w.host.Woken()
			if len(woken) != 1 {
				t.Fatalf("woken = %+v, want one wake", woken)
			}
			// The times move with the clock; the golden keeps their place.
			got := woken[0].Detail
			for _, r := range w.st.Rows() {
				got = strings.ReplaceAll(got, r.At.In(time.FixedZone("UTC+8", 8*3600)).Format("01-02 15:04"), "MM-DD hh:mm")
			}
			path := filepath.Join("testdata", "prompts", "owner_words_wake."+string(lang)+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s differs (UPDATE_GOLDEN=1 rewrites it):\n%s", path, got)
			}
		})
	}
}

// The loop sends what is held once 15 minutes have passed since the supervisor was told, without another round.
func TestTheLoopSendsWhatIsHeld(t *testing.T) {
	w := newWakeWorld(t)
	var clock atomic.Int64
	start := time.Now()
	triage.SetNow(w.t, func() time.Time { return start.Add(time.Duration(clock.Load())) })
	triage.Tick(w.t, 5*time.Millisecond)
	w.run(t)
	woken := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); len(w.host.Woken()) != n; {
			if time.Now().After(deadline) {
				t.Fatalf("woken = %+v, want %d wakes", w.host.Woken(), n)
			}
			runtime.Gosched()
		}
	}
	w.put(2*time.Minute, "chat-1", "Ship the release: go ahead", chat)
	woken(1) // the loop's own round: none ran before
	clock.Store(int64(5 * time.Minute))
	w.put(time.Minute, "chat-2", "Ship the release: not on Friday", chat)
	w.round(t)
	if got := w.host.Woken(); len(got) != 1 {
		t.Fatalf("woken = %+v, want the second line held", got)
	}
	clock.Store(int64(16 * time.Minute))
	woken(2)
	if got := w.host.Woken()[1].Detail; !strings.Contains(got, "not on Friday") {
		t.Errorf("the held wake = %q, want the second line", got)
	}
}
