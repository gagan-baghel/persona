package triage_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

// standingAnswer attaches each line to the task its words name before a colon ("Ship the release: hold it"), else
// calls it not a task, and lists a line saying "[for <name>]" as the owner's standing instruction for the direction of
// that name (an id the batch did not offer when it offered none of that name), once for each such mark.
func standingAnswer(in prompts.OwnerWordsTriageInput) string {
	var lines, standing []string
	for _, l := range in.Lines {
		title, _, _ := strings.Cut(l.Text, ":")
		if task := taskShown(in, title); task != "" {
			lines = append(lines, `{"id":"`+l.ID+`","decision":"attach","task":"`+task+`","reason":"Its task."}`)
		} else {
			lines = append(lines, `{"id":"`+l.ID+`","decision":"not_task","reason":"Said then."}`)
		}
		for rest := l.Text; strings.Contains(rest, "[for "); {
			_, rest, _ = strings.Cut(rest, "[for ")
			name, _, _ := strings.Cut(rest, "]")
			id := "d9"
			for _, d := range in.Directions {
				if d.Name == name {
					id = d.ID
				}
			}
			standing = append(standing, `{"direction":"`+id+`","line":"`+l.ID+`","reason":"It pauses `+name+`'s work."}`)
		}
	}
	return strings.TrimSuffix(rows(lines...), "}") + `,"standing":[` + strings.Join(standing, ",") + `]}`
}

// standingSettings are the assistant's directions: "Search service" (its leader conversation lead-rs) and the
// "Approval desk" (lead-desk, named by its conversation's title) are led; "Old" ended, "Unled" is no leader's, the
// main conversation leads none and lead-gone has no record.
var standingSettings = map[string]json.RawMessage{
	"assistant": json.RawMessage(`{"main": "main-1", "leaders": ["lead-rs", "lead-desk", "main-1", "lead-old", "lead-gone"]}`),
	"assistant.directions": json.RawMessage(`{
		"lead-rs": {"by": "user", "at": "2026-11-12T07:29:18Z", "name": "Search service", "project": "search-rs"},
		"lead-desk": {"by": "user", "at": "2026-12-05T03:33:30Z", "told": {"title": "1205 | explore | Approval desk"}},
		"lead-old": {"by": "user", "at": "2026-11-01T00:00:00Z", "name": "Old", "ended_at": "2026-11-30T00:00:00Z"},
		"main-1": {"by": "user", "at": "2026-11-01T00:00:00Z", "name": "Main"},
		"unled": {"by": "user", "at": "2026-11-01T00:00:00Z", "name": "Unled"}}`),
}

// newStandingWorld is newWakeWorld with the directions of standingSettings, whose leaders can be told, and the model
// answering standingAnswer.
func newStandingWorld(t *testing.T) *world {
	t.Helper()
	w := newWakeWorld(t)
	w.model.answer = standingAnswer
	w.st.Settings = standingSettings
	w.host.Leaders = map[string]bool{"lead-rs": true, "lead-desk": true}
	return w
}

// A line that is the owner's standing instruction for a direction tells the direction's leader conversation, with the
// words, when and where they were written, and why; the line is sorted as it would be anyway, and a line that is also
// attached to a task waiting on the owner wakes that task's supervisor too. The batch offers only the directions a
// leader leads; a line written in the leader's own conversation, and one naming a direction not offered, tell nobody.
func TestAStandingInstructionTellsItsDirectionsLeader(t *testing.T) {
	w := newStandingWorld(t)
	w.run(t)
	pause := w.put(5*time.Minute, "lead-desk", "Pause MR review for now [for Search service]", chat)
	own := w.put(4*time.Minute, "lead-rs", "No deploys on Friday [for Search service]", chat)
	hold := w.put(3*time.Minute, "chat-1", "Ship the release: hold it until the freeze ends [for Approval desk]", chat)
	other := w.put(2*time.Minute, "chat-1", "Leave the old box alone [for Nobody]", chat)
	w.round(t)
	calls := w.model.calls()
	if len(calls) != 1 {
		t.Fatalf("%d calls, want 1", len(calls))
	}
	if want := []prompts.OwnerWordsTriageDirection{{ID: "d1", Name: "Approval desk"}, {ID: "d2", Name: "Search service", Project: "search-rs"}}; !reflect.DeepEqual(calls[0].in.Directions, want) {
		t.Errorf("directions offered = %+v, want %+v", calls[0].in.Directions, want)
	}
	for _, id := range []int64{pause, own, other} {
		if r := w.row(id); r.Triage != "not_task" {
			t.Errorf("line %d = %q, want not_task as answered", id, r.Triage)
		}
	}
	if links := w.st.Links(); len(links) != 1 || links[hold].TaskID != "todo_ship" {
		t.Errorf("links = %+v, want the hold on the release", links)
	}
	led := w.host.Led()
	if len(led) != 2 || led[0].Task != "lead-rs" || led[1].Task != "lead-desk" {
		t.Fatalf("led = %+v, want the search service's leader, then the desk's", led)
	}
	if want := w.at(pause) + ` in "tab lead-desk": "Pause MR review for now [for Search service]" (the triage: It pauses Search service's work.)`; led[0].Key != "line:"+lineID(pause) ||
		!strings.Contains(led[0].Detail, want) || strings.Contains(led[0].Detail, "No deploys") || strings.Contains(led[0].Detail, "old box") {
		t.Errorf("the search service's leader was told %+v, want %q only", led[0], want)
	}
	if !strings.Contains(led[1].Detail, "hold it until the freeze ends") || led[1].Key != "line:"+lineID(hold) {
		t.Errorf("the desk's leader was told %+v, want the hold", led[1])
	}
	if woken := w.host.Woken(); len(woken) != 1 || woken[0].Task != "todo_ship" {
		t.Errorf("woken = %+v, want the release's supervisor too", woken)
	}
}

// A line that governs several directions' work tells each of their leaders; the same direction listed twice for a
// line is told once, the dry run's row names both.
func TestAStandingInstructionForSeveralDirectionsTellsEachLeader(t *testing.T) {
	w := newStandingWorld(t)
	w.run(t)
	both := w.put(time.Minute, "chat-1", "No MR goes through review this week [for Search service][for Approval desk][for Search service]", chat)
	w.round(t)
	led := w.host.Led()
	if len(led) != 2 || led[0].Task == led[1].Task || led[0].Key != "line:"+lineID(both) || led[1].Key != "line:"+lineID(both) ||
		strings.Count(led[0].Detail, "No MR goes") != 1 {
		t.Fatalf("led = %+v, want each leader told the line once", led)
	}
}

// A direction's leader is told at most once in 15 minutes: what is found meanwhile is held and goes in one message once
// they have passed (the loop's tick). A direction whose leader conversation cannot be told (Host.TellLeader false) is
// not counted as told. Only new lines tell, and a window run tells nobody.
func TestALeaderIsToldOnceInFifteenMinutes(t *testing.T) {
	w := newStandingWorld(t)
	w.host.Leaders = map[string]bool{"lead-rs": true}
	var clock atomic.Int64
	start := time.Now()
	triage.SetNow(w.t, func() time.Time { return start.Add(time.Duration(clock.Load())) })
	w.run(t)
	next := func(after time.Duration, session, text string) int64 {
		clock.Store(int64(after))
		id := w.put(time.Minute-after, session, text, chat)
		w.round(t)
		return id
	}
	flush := func(after time.Duration) {
		clock.Store(int64(after))
		triage.Flush(w.t, t.Context())
	}
	next(0, "chat-1", "Freeze the desk's queue [for Approval desk]")
	next(time.Second, "chat-1", "Pause MR review [for Search service]")
	if led := w.host.Led(); len(led) != 1 || led[0].Task != "lead-rs" {
		t.Fatalf("led = %+v, want the search service's leader only (the desk's cannot be told)", led)
	}
	w.host.Leaders["lead-desk"] = true
	next(2*time.Minute, "chat-2", "Unfreeze the desk's queue [for Approval desk]")
	next(3*time.Minute, "removed", "Deleted instruction [for Search service]")
	if err := w.st.DropOwnerUtterances(t.Context(), "mac-1", "removed"); err != nil {
		t.Fatal(err)
	}
	b := next(5*time.Minute, "chat-3", "Not on Fridays either [for Search service]")
	flush(14 * time.Minute)
	if led := w.host.Led(); len(led) != 2 || led[1].Task != "lead-desk" {
		t.Fatalf("led = %+v, want the desk's leader told at once (never told before), the service's held", led)
	}
	c := next(12*time.Minute, "chat-4", "And no merges on Monday [for Search service]")
	flush(16 * time.Minute)
	led := w.host.Led()
	if len(led) != 3 || strings.Contains(led[2].Detail, "Deleted instruction") || led[2].Task != "lead-rs" || led[2].Key != "line:"+lineID(c) || !strings.Contains(led[2].Detail, "Fridays") ||
		!strings.Contains(led[2].Detail, "Monday") || strings.Index(led[2].Detail, "Fridays") > strings.Index(led[2].Detail, "Monday") {
		t.Fatalf("led = %+v, want a third message with lines %d and %d, oldest first", led, b, c)
	}

	clock.Store(int64(40 * time.Minute))
	old := w.put(61*time.Minute-40*time.Minute, "chat-5", "Stop the load tests [for Search service]", chat)
	filled := w.st.Put(db.OwnerUtteranceRow{At: start.Add(39 * time.Minute), Channel: db.UtteranceChannelPersona, MachineID: "mac-1",
		SessionID: "chat-6", ItemID: "item-filled", Text: "Stop the canary [for Search service]", Source: db.UtteranceSourceOwnerApp,
		Evidence: []byte(`{"rule":"` + chat + `","backfill":true}`)})
	w.round(t)
	if got := w.host.Led(); len(got) != 3 {
		t.Fatalf("led = %+v, want nobody told of an old line (%d) or a backfilled one (%d)", got, old, filled)
	}
	now := time.Now()
	window := w.put(-time.Second, "chat-7", "Stop the rollout [for Search service]", chat)
	if _, err := w.t.Window(t.Context(), modapi.OwnerUtteranceWindow{Since: now.Add(-30 * time.Minute), Until: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-triage.WindowDone(w.t):
	case <-time.After(10 * time.Second):
		t.Fatal("the window run did not end")
	}
	clock.Store(int64(time.Hour))
	triage.Flush(w.t, t.Context())
	if got := w.host.Led(); len(got) != 3 || w.row(window).Triage != "not_task" {
		t.Fatalf("led = %+v, line %q, want the window run to sort the line and tell nobody", got, w.row(window).Triage)
	}
}

// With no direction to offer, the batch shows none and its answer's schema has no "standing"; an answer that lists
// standing instructions anyway still sorts its lines, and tells nobody.
func TestNoDirectionsNoStandingInstructions(t *testing.T) {
	w := newWakeWorld(t)
	w.model.answer = standingAnswer
	w.host.Leaders = map[string]bool{"lead-rs": true}
	w.run(t)
	id := w.put(time.Minute, "chat-1", "Ship the release: hold it [for Search service]", chat)
	w.round(t)
	if in := w.model.calls()[0].in; len(in.Directions) != 0 {
		t.Errorf("directions = %+v, want none", in.Directions)
	}
	if schema := string(triage.AnswerSchema(w.model.calls()[0].in)); strings.Contains(schema, `"standing"`) {
		t.Errorf("the schema has standing instructions with no direction offered: %s", schema)
	}
	if links := w.st.Links(); links[id].TaskID != "todo_ship" || len(w.host.Led()) != 0 {
		t.Errorf("links = %+v, led = %+v, want the line on the release and nobody led", links, w.host.Led())
	}
}

// The answer's schema lists the standing instructions when the batch offers directions: each names a direction offered
// and a line of the batch, with a reason; the list is required, and may be empty.
func TestTheAnswerSchemaTakesStandingInstructions(t *testing.T) {
	in := schemaBatch
	in.Directions = []prompts.OwnerWordsTriageDirection{{ID: "d1", Name: "Search service"}, {ID: "d2", Name: "Approval desk"}}
	var root node
	if err := json.Unmarshal(triage.AnswerSchema(in), &root); err != nil {
		t.Fatal(err)
	}
	if got := root["required"]; !reflect.DeepEqual(got, []any{"lines", "standing"}) {
		t.Errorf("required = %v, want lines and standing", got)
	}
	standing := root["properties"].(node)["standing"].(node)
	item := standing["items"].(node)
	props := item["properties"].(node)
	if standing["type"] != "array" || !reflect.DeepEqual(item["required"], []any{"direction", "line", "reason"}) || item["additionalProperties"] != false ||
		!reflect.DeepEqual(props["direction"].(node)["enum"], []any{"d1", "d2"}) || !reflect.DeepEqual(props["line"].(node)["enum"], []any{"m7", "m9"}) ||
		props["reason"].(node)["type"] != "string" {
		t.Errorf("standing = %v", standing)
	}
}

// A dry run shows each line's standing instruction in its row and counts them, and tells nobody; an entry naming a
// direction the batch did not offer is left out.
func TestADryRunShowsStandingInstructions(t *testing.T) {
	_, client := newModel(t, standingAnswer)
	st := dryStore()
	st.Settings = standingSettings
	lines := windowLines()
	lines[1].Text = "Please pause the release notes until 2.5 [for Search service]."
	lines[3].Text = "Thanks! [for Nobody]"
	lines[2].Text = "No merges [for Search service][for Approval desk]"
	var out bytes.Buffer
	if err := triage.DryRun(t.Context(), st, client, i18n.En, lines, &out, true, 1); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "standing instructions for a direction: 2\n") {
		t.Errorf("the output does not count two lines of standing instructions:\n%s", text)
	}
	for _, l := range strings.Split(text, "\n") {
		var r struct {
			Line, Standing string
			StandingReason string `json:"standing_reason"`
		}
		if json.Unmarshal([]byte(l), &r) != nil || r.Line == "" {
			continue
		}
		want := map[string][2]string{"m2": {"Search service", "It pauses Search service's work."},
			"m3": {"Search service; Approval desk", "It pauses Search service's work.; It pauses Approval desk's work."}}[r.Line]
		if got := [2]string{r.Standing, r.StandingReason}; got != want {
			t.Errorf("row %s: standing %q, want %q", r.Line, got, want)
		}
	}
}

// What a direction's leader is told, in each of the owner's languages (UPDATE_GOLDEN=1 rewrites the goldens).
func TestTheStandingGolden(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			w := newStandingWorld(t)
			w.host.SetHello(assistantwire.Hello{Locale: string(lang)})
			w.run(t)
			w.st.Put(db.OwnerUtteranceRow{At: time.Now().Add(-2 * time.Minute), Channel: db.UtteranceChannelTerminal, MachineID: "mac-1",
				SessionID: "term-1", ItemID: "item-1", TabTitle: "release tab", Directory: "/work/app", Text: "No merges this week [for Search service]",
				Source: db.UtteranceSourceOwnerApp, Evidence: []byte(`{"rule":"` + input + `"}`)})
			w.st.Put(db.OwnerUtteranceRow{At: time.Now().Add(-time.Minute), Channel: db.UtteranceChannelPersona, MachineID: "mac-1",
				SessionID: "lead-desk", ItemID: "item-2", ConversationTitle: "Approval desk", TabTitle: "tab", Text: "MR review:\n  paused for now [for Search service]",
				Source: db.UtteranceSourceOwnerApp, Evidence: []byte(`{"rule":"` + chat + `"}`)})
			w.round(t)
			led := w.host.Led()
			if len(led) != 1 {
				t.Fatalf("led = %+v, want one message", led)
			}
			got := led[0].Detail
			for _, r := range w.st.Rows() {
				got = strings.ReplaceAll(got, r.At.In(time.FixedZone("UTC+8", 8*3600)).Format("01-02 15:04"), "MM-DD hh:mm")
			}
			path := filepath.Join("testdata", "prompts", "owner_words_standing."+string(lang)+".golden")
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
