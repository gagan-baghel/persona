package progress_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

// main is a tool call from the main chat (progresstest's main-1), where a sort goes.
var main = modapi.ToolCall{Machine: "mac-hub", Session: "main-1"}

// tap sends the card action action on card key of the main chat, as an app does, and answers what the hub answered.
func (w *world) tap(key, action string) *httptest.ResponseRecorder {
	w.t.Helper()
	in := wire.ViewActionInput{Action: action, ClientMsgID: "c-" + action}
	if strings.HasPrefix(action, "undo:") {
		in.Page = "sort_record" // the record's page, as an app sends it
	}
	serve, ours := w.p.Apply("main-1", key, in)
	if !ours {
		w.t.Fatalf("%s: the progress card was not the progress's", action)
	}
	rec := httptest.NewRecorder()
	serve(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	return rec
}

// toSort is the card's "New tasks and unsure sorting" section's items; nil without it.
func toSort(v wire.View) []wire.Component {
	for _, s := range v.Sections {
		if s.Key == "confirm" {
			return s.Items
		}
	}
	return nil
}

// toSortCount is the card's To sort count, 0 without one.
func toSortCount(v wire.View) int {
	for _, c := range v.Counts {
		if c.Color == "purple" {
			return c.Count
		}
	}
	return 0
}

// sortItems reads the sort's items as workspace_sorting_items answers them, by title.
func (w *world) sortItems() map[string]map[string]any {
	w.t.Helper()
	text, err := w.p.SortItems(w.t.Context(), main)
	if err != nil {
		w.t.Fatal(err)
	}
	var data struct {
		Items []map[string]any `json:"items"`
		Tasks []map[string]any `json:"open_tasks"`
	}
	if err := json.Unmarshal([]byte(text), &data); err != nil {
		w.t.Fatalf("workspace_sorting_items is not JSON: %v\n%s", err, text)
	}
	out := map[string]map[string]any{}
	for _, it := range data.Items {
		out[it["title"].(string)] = it
	}
	for _, t := range data.Tasks {
		out["task:"+t["title"].(string)] = t
	}
	return out
}

// sortWorld is a world whose card waits on a sort: a task the triage opened, two suggestions (one with a line that
// joins it), and eight unsure lines, more than the confirm page offers.
func sortWorld(t *testing.T) (w *world, key string, lines map[string]int64) {
	w = newWorld(t)
	w.task("todo_login", "Fix the login page", nil, "fix the redirect")
	opened := w.task("todo_new", "Rename the repo", nil, "rename the repo to persona")
	w.st.Link(opened[0], "todo_new", true, time.Now())
	lines = map[string]int64{}
	put := func(item, text, triage string) int64 {
		id := w.st.Put(db.OwnerUtteranceRow{At: time.Now().UTC().Add(-time.Duration(len(lines)) * time.Minute), Channel: db.UtteranceChannelPersona,
			MachineID: "mac-hub", SessionID: "main-1", ItemID: item, Text: text, Source: db.UtteranceSourceOwnerApp, TriageReason: "not sure",
			TriageModel: "triage-model", TriagePromptVersion: 3})
		w.st.SetTriage(id, triage)
		lines[text] = id
		return id
	}
	dentist := put("s1", "book a dentist for next week", "suggest:Book a dentist appointment")
	put("s2", "a morning slot", "joins:"+itoa(dentist))
	put("s3", "lunch at noon", "suggest:Lunch")
	put("u1", "and the logout too", "unsure")
	for i := range 7 {
		put(fmt.Sprintf("u%d", i+2), fmt.Sprintf("that one %d", i+2), "unsure")
	}
	w.run(2 * time.Hour)
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	w.started()
	return w, w.host.Cards()[0], lines
}

// The card's sort button (#25733): it heads the section and counts every item to sort, not only the ones the confirm
// page offers. Tapping it keeps the batch, draws the card as sorting (no buttons: the main chat is on it) and hands the
// batch to the main chat once, as the owner's request; the hub answers with no answer record, so a client keeps the
// card open for the next action. A second tap while it sorts changes nothing. Only the conversation it went to reads
// the batch.
func TestTheSortButtonHandsTheItemsToTheMainChat(t *testing.T) {
	w, key, _ := sortWorld(t)
	v := w.card()
	items := toSort(v)
	if len(items) == 0 || items[0].Type != "button" || items[0].Action == nil || items[0].Action.ID != "sort" || items[0].Title != "Let Persona sort these 11" {
		t.Fatalf("the section does not start with the sort button: %+v", items)
	}
	if n := toSortCount(v); n != 11 {
		t.Errorf("To sort counts %d, want all 11 (1 opened, 2 suggested, 8 unsure)", n)
	}
	if v.EntryCount != 11 {
		t.Errorf("entry_count %d, want 11", v.EntryCount)
	}
	rec := w.tap(key, "sort")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"action"`) {
		t.Fatalf("sort: %d %s (the answer must carry no answer record)", rec.Code, rec.Body)
	}
	handed := w.host.Handoffs()
	if len(handed) != 1 || handed[0].Conversation != "main-1" {
		t.Fatalf("handed %+v, want one hand-off to the main chat", handed)
	}
	text := handed[0].Text
	for _, want := range []string{`<persona-context kind="context" title="To sort · 11 items"`, "workspace_sorting_items", "Never create a task",
		"\nSort the 11 items waiting on my progress card: settle what you are sure of, and ask me about the rest."} {
		if !strings.Contains(text, want) {
			t.Errorf("the hand-off lacks %q:\n%s", want, text)
		}
	}
	v = w.card()
	items = toSort(v)
	if items[0].Type != "loading" || !strings.Contains(items[0].Title, "Persona is sorting these 11; see the chat") {
		t.Errorf("the section does not say Persona sorts: %+v", items[0])
	}
	if slices.ContainsFunc(items, func(c wire.Component) bool { return c.Type == "button" }) {
		t.Error("a button is offered while Persona sorts")
	}
	if rec := w.tap(key, "sort"); rec.Code != 200 || len(w.host.Handoffs()) != 1 {
		t.Errorf("a second tap: %d, %d hand-offs", rec.Code, len(w.host.Handoffs()))
	}
	other := modapi.ToolCall{Machine: "mac-hub", Session: "other-1"}
	if _, err := w.p.SortItems(t.Context(), other); !errors.Is(err, modapi.ErrOwnerWordsNotSorting) {
		t.Errorf("another conversation read the batch: %v", err)
	}
	got := w.sortItems()
	if len(got) < 11 || got["Rename the repo"]["kind"] != "opened" || got["Book a dentist appointment"]["kind"] != "suggested" ||
		got["task:Fix the login page"] == nil {
		t.Errorf("the batch: %+v", got)
	}
	if ls, _ := got["Book a dentist appointment"]["lines"].([]any); len(ls) != 2 {
		t.Errorf("the suggestion's lines: %+v", got["Book a dentist appointment"])
	}
	progress.SortQuiet(w.p, 31*time.Minute)
	if items := toSort(w.card()); items[0].Type != "button" || items[0].Action.ID != "sort" {
		t.Errorf("a quiet sort did not give the button back: %+v", items[0])
	}
}

// A hand-off that fails takes the sort back: the hub says so, and the button stays.
func TestAFailedHandOffKeepsTheButton(t *testing.T) {
	w, key, _ := sortWorld(t)
	w.host.HandErr = errors.New("the assistant's computer is offline")
	if rec := w.tap(key, "sort"); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "main chat") {
		t.Fatalf("a failed hand-off: %d %s", rec.Code, rec.Body)
	}
	if items := toSort(w.card()); items[0].Type != "button" || items[0].Action.ID != "sort" {
		t.Errorf("the button is gone after a failed hand-off: %+v", items[0])
	}
	if _, err := w.p.SortItems(t.Context(), main); !errors.Is(err, modapi.ErrOwnerWordsNotSorting) {
		t.Errorf("the batch answers after a failed hand-off: %v", err)
	}
}

// What the main chat may do on its own and what only on the owner's answer (#25733, K3): it attaches, calls not a
// task and keeps on its own, written as its verdict (never the owner's correction, so the triage never learns from it,
// K7); it creates a task only on an ask_user card the owner answered in that conversation since the sort began, and
// that is the owner's correction. Each settled item leaves the To sort count; one put to the owner says so on its row.
// The record lists each with Undo: undone, an item waits again as it was; a task it created is closed with it unless
// someone has started on it.
func TestWhatTheMainChatSettlesAndUndo(t *testing.T) {
	w, key, lines := sortWorld(t)
	w.tap(key, "sort")
	got := w.sortItems()
	id := func(title string) string { return got[title]["id"].(string) }
	login := got["task:Fix the login page"]["id"].(string)
	apply := func(steps ...modapi.OwnerWordsSortStep) string {
		t.Helper()
		text, err := w.p.SortApply(t.Context(), main, modapi.OwnerWordsSortApply{Items: steps})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	out := apply(
		modapi.OwnerWordsSortStep{Item: id("“and the logout too”"), Do: "attach", Task: login, Why: "the same login work"},
		modapi.OwnerWordsSortStep{Item: id("Lunch"), Do: "not_task", Why: "settled at the time"},
		modapi.OwnerWordsSortStep{Item: id("Rename the repo"), Do: "keep", Why: "the owner asked for it"},
		modapi.OwnerWordsSortStep{Item: id("Book a dentist appointment"), Do: "create", Why: "new work"},
		modapi.OwnerWordsSortStep{Item: id("“that one 2”"), Do: "attach", Task: "t99", Why: "x"},
		modapi.OwnerWordsSortStep{Item: id("“that one 3”"), Do: "not_task"},
	)
	for _, want := range []string{"put on \"Fix the login page\"", "not a task", "kept", "only on the owner's answer", "one of the open tasks offered", "why:"} {
		if !strings.Contains(out, want) {
			t.Errorf("the answer lacks %q:\n%s", want, out)
		}
	}
	rows := map[int64]db.OwnerUtteranceRow{}
	for _, r := range w.st.Rows() {
		rows[r.ID] = r
	}
	if r := rows[lines["and the logout too"]]; r.Triage != "task:todo_login" || r.TriageModel != "persona-sort" || r.Corrected != "" ||
		w.st.Links()[r.ID].By != db.TaskWordsByTriage {
		t.Errorf("attached on its own: %+v, link %+v", r, w.st.Links()[r.ID])
	}
	if r := rows[lines["lunch at noon"]]; r.Triage != "not_task" || r.TriageReason != "settled at the time" || r.Corrected != "" {
		t.Errorf("not a task on its own: %+v", r)
	}
	if !w.st.Opened()["todo_new"] {
		t.Error("the kept task is still new")
	}
	if len(w.host.Created()) != 0 {
		t.Fatalf("a task was created with no answer of the owner's: %+v", w.host.Created())
	}
	v := w.card()
	if n := toSortCount(v); n != 8 {
		t.Errorf("To sort counts %d after three were settled, want 8", n)
	}
	// put to the owner, then answered
	q := "Create a task for the dentist?"
	apply(modapi.OwnerWordsSortStep{Item: id("Book a dentist appointment"), Do: "asked"})
	if !slices.ContainsFunc(toSort(w.card()), func(c wire.Component) bool {
		return c.Title == "Book a dentist appointment" && c.Subtitle == "Persona asked you in the chat"
	}) {
		t.Errorf("the asked row does not say so: %+v", toSort(w.card()))
	}
	// the button offers only what no sort asked about; a new sort hands those over and keeps the asked one asked
	if items := toSort(w.card()); items[0].Type != "loading" {
		t.Fatalf("the sort under way is not shown: %+v", items[0])
	}
	w.p.SortDone(t.Context(), main)
	if items := toSort(w.card()); items[0].Title != "Let Persona sort these 7" {
		t.Errorf("after done, the button offers %q, want the 7 not asked about", items[0].Title)
	}
	if rec := w.tap(key, "sort"); rec.Code != 200 || len(w.host.Handoffs()) != 2 || !strings.Contains(w.host.Handoffs()[1].Text, "the 7 items") {
		t.Fatalf("a second sort: %d %+v", rec.Code, w.host.Handoffs())
	}
	if again := w.sortItems(); again["Book a dentist appointment"]["asked"] != true {
		t.Errorf("the asked item is not asked in the new sort: %+v", again["Book a dentist appointment"])
	}
	got = w.sortItems()
	w.st.Ask("mac-hub", "main-1", time.Now().Add(-2*time.Hour), map[string]string{q: "Yes"}, q) // before the sort
	w.st.Ask("other", "main-1", time.Now(), map[string]string{q: "Yes"}, q)                     // same name on another machine
	if out := apply(modapi.OwnerWordsSortStep{Item: id("Book a dentist appointment"), Do: "create", Question: q, Why: "you said yes"}); !strings.Contains(out, "no ask_user card") {
		t.Errorf("an answer from before the sort created a task: %s", out)
	}
	w.st.Ask("mac-hub", "main-1", time.Now(), map[string]string{q: "Yes"}, q)
	if out := apply(modapi.OwnerWordsSortStep{Item: id("Book a dentist appointment"), Do: "create", Question: q, Title: "Dentist", Why: "you said yes"}); !strings.Contains(out, "created \"Dentist\"") {
		t.Fatalf("create on the owner's answer: %s", out)
	}
	created := w.host.Created()
	if len(created) != 1 || created[0].Title != "Dentist" {
		t.Fatalf("created %+v", created)
	}
	for _, r := range w.st.Rows() {
		if (r.ID == lines["book a dentist for next week"] || r.ID == lines["a morning slot"]) && (r.Corrected == "" || w.st.Links()[r.ID].TaskID != created[0].ID) {
			t.Errorf("a line of the dentist task is not the owner's correction onto it: %+v", r)
		}
	}
	// the record and Undo
	v = w.card()
	record, ok := v.Pages["sort_record"]
	if !ok {
		t.Fatalf("no record page: %+v", toSort(v))
	}
	undoOf := map[string]string{}
	for _, c := range record.Sections[0].Items {
		if c.Type == "row" {
			if len(c.Actions) != 1 || !strings.HasPrefix(c.Actions[0].Action.ID, "undo:") || c.Actions[0].Action.Reply == "" {
				t.Errorf("a record row without Undo: %+v", c)
				continue
			}
			undoOf[c.Title] = c.Actions[0].Action.ID
		}
	}
	if len(undoOf) != 4 {
		t.Fatalf("the record lists %v, want the four settled", undoOf)
	}
	if rec := w.tap(key, undoOf["“and the logout too”"]); rec.Code != 200 {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
	for _, r := range w.st.Rows() {
		if r.ID == lines["and the logout too"] && (r.Triage != "unsure" || r.TriageModel != "triage-model" || w.st.Links()[r.ID].TaskID != "") {
			t.Errorf("the undone line is not as the triage left it: %+v", r)
		}
	}
	if n := toSortCount(w.card()); n != 8 {
		t.Errorf("To sort counts %d after an undo, want 8", n)
	}
	w.host.SetView(created[0].ID, assistantwire.TodoPhaseWorking, assistantwire.TodoListSectionWorking)
	if rec := w.tap(key, undoOf["Book a dentist appointment"]); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "started") {
		t.Errorf("undo of a task someone works on: %d %s", rec.Code, rec.Body)
	}
	w.host.SetView(created[0].ID, assistantwire.TodoPhaseTodo, assistantwire.TodoListSectionTodo)
	if rec := w.tap(key, undoOf["Book a dentist appointment"]); rec.Code != 200 {
		t.Fatalf("undo of the created task: %d %s", rec.Code, rec.Body)
	}
	if !slices.Contains(w.host.Closed(), created[0].ID) {
		t.Errorf("the created task was not closed: %v", w.host.Closed())
	}
	for _, r := range w.st.Rows() {
		if r.ID == lines["book a dentist for next week"] && (r.Corrected != "" || r.Triage != "suggest:Book a dentist appointment") {
			t.Errorf("the dentist line is not a suggestion again: %+v", r)
		}
	}
	if rec := w.tap(key, undoOf["Rename the repo"]); rec.Code != 200 || w.st.Opened()["todo_new"] {
		t.Errorf("undo of keep: %d, still seen %v", rec.Code, w.st.Opened()["todo_new"])
	}
	if rec := w.tap(key, "undo:nothing"); rec.Code != http.StatusConflict {
		t.Errorf("undo of no entry: %d", rec.Code)
	}
	if n := toSortCount(w.card()); n != 10 {
		t.Errorf("To sort counts %d after the undos, want 10", n)
	}
	if text, err := w.p.SortDone(t.Context(), main); err != nil || !strings.Contains(text, "still wait") {
		t.Errorf("done: %q %v", text, err)
	}
	if items := toSort(w.card()); items[0].Type != "button" {
		t.Errorf("the button is not back after done: %+v", items[0])
	}
}

// The hand-off as the main chat reads it, in each of the owner's languages: the instructions stay English inside the
// context block, the block's title, the button's words and the request follow the owner's language, and so does the
// language Persona is told to write in (UPDATE_GOLDEN=1 rewrites the goldens).
func TestTheHandOffInEachLanguage(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			w, key, _ := sortWorld(t)
			w.base.SetHello(assistantwire.Hello{Locale: string(lang)})
			if rec := w.tap(key, "sort"); rec.Code != 200 {
				t.Fatalf("sort: %d %s", rec.Code, rec.Body)
			}
			got := w.host.Handoffs()[0].Text
			path := filepath.Join("testdata", "prompts", "owner_words_sort."+string(lang)+".golden")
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

// The same session id on another computer is not the conversation the owner chose.
func TestOwnerWordsSortAuthority(t *testing.T) {
	w, key, _ := sortWorld(t)
	if r := w.tap(key, "sort"); r.Code != http.StatusOK {
		t.Fatal(r.Code)
	}
	ctx := t.Context()
	other := modapi.ToolCall{Machine: "other", Session: main.Session}
	if text, err := w.p.SortItems(ctx, other); text != "" || !errors.Is(err, modapi.ErrOwnerWordsNotSorting) {
		t.Errorf("another computer read the sort (bytes=%d, err=%v)", len(text), err)
	}
	step := modapi.OwnerWordsSortStep{Item: "i1", Do: modapi.OwnerWordsSortKeep, Why: "Keep this task"}
	if _, err := w.p.SortApply(ctx, other, modapi.OwnerWordsSortApply{Items: []modapi.OwnerWordsSortStep{step}}); !errors.Is(err, modapi.ErrOwnerWordsNotSorting) {
		t.Errorf("another computer settled the sort: %v", err)
	}
	if _, err := w.p.SortDone(ctx, other); !errors.Is(err, modapi.ErrOwnerWordsNotSorting) {
		t.Errorf("another computer ended the sort: %v", err)
	}
	if got := w.sortItems()["Rename the repo"]; got["settled"] != nil {
		t.Error("a refused sort changed the task")
	}
	w.cancel()
	w.waitFor("progress shutdown", func() bool { return !progress.Running(w.p) })
	if text, err := w.p.SortItems(ctx, main); text != "" || !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
		t.Errorf("stale tool read after shutdown (bytes=%d, err=%v)", len(text), err)
	}
	if r := w.tap(key, "sort"); r.Code != http.StatusServiceUnavailable {
		t.Errorf("stale card after shutdown: %d", r.Code)
	}

	// Changing the main chat revokes the old chat without transferring
	// its previously authorized batch to the new one.
	w.host.Main = [2]string{"mac-hub", "replacement"}
	w.run(time.Hour)
	for _, caller := range []modapi.ToolCall{main, {Machine: "mac-hub", Session: "replacement"}} {
		if text, err := w.p.SortItems(ctx, caller); text != "" || !errors.Is(err, modapi.ErrOwnerWordsNotSorting) {
			t.Errorf("sort after main chat replacement (bytes=%d, err=%v)", len(text), err)
		}
	}
}

func TestOwnerWordsSortForgetsDeletedLines(t *testing.T) {
	w, key, _ := sortWorld(t)
	if r := w.tap(key, "sort"); r.Code != http.StatusOK {
		t.Fatal(r.Code)
	}
	ctx := t.Context()
	if err := w.st.DropOwnerUtterances(ctx, "mac-hub", "main-1"); err != nil {
		t.Fatal(err)
	}
	text, err := w.p.SortItems(ctx, main)
	if err != nil || !strings.Contains(text, "Rename the repo") || strings.Contains(text, "logout") || strings.Contains(text, "dentist") {
		t.Errorf("sort did not respect source deletion: %s, %v", text, err)
	}
}

func TestOwnerWordsProgressForgetsDeletedLines(t *testing.T) {
	w := newWorld(t)
	w.task("todo_test", "Check the result", []string{"agent-1"}, "private instruction")
	w.sessions("agent-1")
	w.run(time.Hour)
	ctx := t.Context()
	if _, err := w.p.Start(ctx, nil); err != nil {
		t.Fatal(err)
	}
	caller := call(w.started())
	if err := w.st.DropOwnerUtterances(ctx, "mac-1", "agent-1"); err != nil {
		t.Fatal(err)
	}
	text, err := w.p.Read(ctx, caller, modapi.OwnerWordsProgressRead{Task: "todo_test"})
	if text != "" || !errors.Is(err, db.ErrUtteranceMissing) {
		t.Errorf("the active run returned a deleted line: %v", err)
	}
}
