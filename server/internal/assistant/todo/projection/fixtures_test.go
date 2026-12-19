package projection

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/jsonsubset"
	"github.com/nwverse/persona/server/internal/proto"
)

// The shared cases also serve old clients. Pin the manager's SLA and ranking differences here, without
// rewriting the cross-client corpus. Every projected view still has to hold to schema/wire/todo-view.schema.json.

const fixtures = "../../../../../spec/fixtures/"

// viewInput is a case's input: one to-do as the list carries it, its runs' sessions and pending cards, and what the
// row does not carry.
type viewInput struct {
	Now          time.Time           `json:"now"`
	Todo         json.RawMessage     `json:"todo"`
	Sessions     []proto.Session     `json:"sessions"`
	Interactions []proto.Interaction `json:"interactions"`
	RestoredAt   *time.Time          `json:"restored_at"`
	SomedayUntil *time.Time          `json:"someday_until"`
	Loc          string              `json:"loc"`
	Steps        []json.RawMessage   `json:"steps"`
	Superseded   bool                `json:"superseded"`
}

// countsInput is a list case's input: the list as GET /api/v1/todos carries it, and the marks by to-do id.
type countsInput struct {
	Now          time.Time            `json:"now"`
	Todos        []json.RawMessage    `json:"todos"`
	Sessions     []proto.Session      `json:"sessions"`
	RestoredAt   map[string]time.Time `json:"restored_at"`
	SomedayUntil map[string]time.Time `json:"someday_until"`
	Loc          string               `json:"loc"`
	Projects     map[string]string    `json:"projects"`
}

type fixtureCase[I any] struct {
	Name     string `json:"name"`
	Input    I      `json:"input"`
	Expected struct {
		View   json.RawMessage     `json:"view"`
		Counts json.RawMessage     `json:"counts"`
		Places json.RawMessage     `json:"places"`
		Order  map[string][]string `json:"order"`
	} `json:"expected"`
}

func readCases[I any](t *testing.T, file string) []fixtureCase[I] {
	t.Helper()
	data, err := os.ReadFile(fixtures + file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version int              `json:"version"`
		Cases   []fixtureCase[I] `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Version != 1 || len(doc.Cases) == 0 {
		t.Fatalf("%s: %v (version %d, %d cases)", file, err, doc.Version, len(doc.Cases))
	}
	return doc.Cases
}

// location is the case's zone; UTC when it names none.
func location(t *testing.T, name string) *time.Location {
	t.Helper()
	if name == "" {
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// decodeFacts reads a listed row into Facts, refusing nothing: a row carries many fields the rules do not read.
func decodeFacts(t *testing.T, raw json.RawMessage, sessions []proto.Session, loc *time.Location) Facts {
	t.Helper()
	var f Facts
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	f.Sessions, f.Loc = sessions, loc
	return f
}

// viewList is a view case's to-do, with its marks, then its steps: the list it is read in. Each holds the case's
// pending cards, as each holds its sessions: a run reads its own.
func viewList(t *testing.T, in viewInput) []Facts {
	t.Helper()
	loc := location(t, in.Loc)
	f := decodeFacts(t, in.Todo, in.Sessions, loc)
	f.RestoredAt, f.SomedayUntil, f.Superseded = in.RestoredAt, in.SomedayUntil, in.Superseded
	list := []Facts{f}
	for _, raw := range in.Steps {
		list = append(list, decodeFacts(t, raw, in.Sessions, loc))
	}
	for i := range list {
		list[i].Interactions = in.Interactions
	}
	return list
}

// listFacts are a list case's facts, its marks put on each to-do they name.
func listFacts(t *testing.T, in countsInput) []Facts {
	t.Helper()
	loc := location(t, in.Loc)
	var list []Facts
	for _, raw := range in.Todos {
		f := decodeFacts(t, raw, in.Sessions, loc)
		if at, ok := in.RestoredAt[f.ID]; ok {
			f.RestoredAt = &at
		}
		if at, ok := in.SomedayUntil[f.ID]; ok {
			f.SomedayUntil = &at
		}
		list = append(list, f)
	}
	return list
}

// sameJSON fails unless got, written as JSON, is the same JSON value as want, and holds to the schema's def.
func sameJSON(t *testing.T, def string, got any, want json.RawMessage) {
	t.Helper()
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if err := json.Unmarshal(out, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\n got  %s\n want %s", def, out, compact(t, want))
	}
	if p := holdsTo(t, def, out); p != "" {
		t.Errorf("%s does not hold to the schema: %s", def, p)
	}
}

func compact(t *testing.T, raw json.RawMessage) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(v)
	return out
}

// viewSchema is schema/wire/todo-view.schema.json, compiled once.
var viewSchema = sync.OnceValues(func() (map[string]any, error) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "schema", "wire", "todo-view.schema.json"))
	if err != nil {
		return nil, err
	}
	return jsonsubset.Compile(data)
})

// holdsTo says what in raw does not hold to the schema's definition def, "" when it all does.
func holdsTo(t *testing.T, def string, raw []byte) string {
	t.Helper()
	root, err := viewSchema()
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonsubset.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return jsonsubset.ValidateAt(root, root["$defs"].(map[string]any)[def].(map[string]any), v, "$", 0)
}

func TestProjectionFollowsTheViewCases(t *testing.T) {
	nextChange := map[string]string{
		"can_wait_decision":                          "2026-11-12T10:00:00Z",
		"step_and_parent_both_ask":                   "2026-11-12T09:00:00Z",
		"can_wait_with_agent_asks":                   "2026-11-12T10:00:00Z",
		"stopped_unfinished_closeout_needs_followup": "2026-11-19T10:00:00Z",
	}
	for _, c := range readCases[viewInput](t, "todo-view/todo_view.json") {
		t.Run(c.Name, func(t *testing.T) {
			list := viewList(t, c.Input)
			v := View(relate(list)[0], c.Input.Now)
			want := c.Expected.View
			switch c.Name {
			case "review_pending":
				want = json.RawMessage(`{"phase":"working","section":"working","reason":"persona_working","line":{"key":"persona_working"},"since":"2026-11-10T11:30:00Z","next_change_at":"2026-11-11T11:30:00Z","rank":0}`)
			case "reported_done_seen_awaits_acceptance":
				want = json.RawMessage(`{"phase":"working","section":"working","reason":"persona_working","line":{"key":"persona_working"},"since":"2026-11-18T10:00:00Z","next_change_at":"2026-11-19T10:00:00Z","rank":0}`)
			}
			if at := nextChange[c.Name]; at != "" {
				var fields map[string]any
				if err := json.Unmarshal(want, &fields); err != nil {
					t.Fatal(err)
				}
				fields["next_change_at"] = at
				updated, err := json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				want = updated
			}
			sameJSON(t, "TodoSummary", v, want)
			wantInList := v
			if c.Name == "step_decision_rolls_up" || c.Name == "step_and_parent_both_ask" {
				wantInList.Rank = 1
			}
			if all := Views(list, c.Input.Now); !reflect.DeepEqual(all[0], wantInList) {
				t.Errorf("in its list: %+v, want %+v", all[0], wantInList)
			}
		})
	}
}

func TestProjectionFollowsTheCountsCases(t *testing.T) {
	needsYouOrder := map[string][]string{
		"mixed_list":                          {"todo_a1", "todo_b1", "todo_e1"},
		"step_counted_once":                   {"todo_ad2", "todo_ad1"},
		"ranked_list":                         {"todo_rk_n1", "todo_rk_n3", "todo_rk_n2", "todo_rk_n4", "todo_rk_c2", "todo_rk_c1"},
		"can_wait_and_supervisor_held_counts": {"todo_cw_real", "todo_cw_wait"},
	}
	for _, c := range readCases[countsInput](t, "todo-counts/todo_counts.json") {
		t.Run(c.Name, func(t *testing.T) {
			list := listFacts(t, c.Input)
			views := Views(list, c.Input.Now)
			for i, v := range views {
				out, _ := json.Marshal(v)
				if p := holdsTo(t, "TodoSummary", out); p != "" {
					t.Errorf("%s's view: %s", list[i].ID, p)
				}
			}
			sameJSON(t, "TodoCounts", Counts(list, views), c.Expected.Counts)
			sameJSON(t, "TodoPlaces", Places(list, views, c.Input.Projects), c.Expected.Places)
			if c.Expected.Order == nil {
				return
			}
			if order := needsYouOrder[c.Name]; order != nil {
				c.Expected.Order["needs_you"] = order
			}
			got, rankOf := map[string][]string{}, map[string]int{}
			for i, v := range views {
				got[string(v.Section)] = append(got[string(v.Section)], list[i].ID)
				rankOf[list[i].ID] = v.Rank
			}
			for _, ids := range got {
				slices.SortFunc(ids, func(a, b string) int { return rankOf[a] - rankOf[b] })
			}
			if !reflect.DeepEqual(got, c.Expected.Order) {
				t.Errorf("order by rank:\n got  %v\n want %v", got, c.Expected.Order)
			}
		})
	}
}

// Every documented line key has a fixture that produces it. Both standalone and list projections use known reasons and keys.
func TestProjectionCasesUseKnownNames(t *testing.T) {
	keys, documented := assistantwire.TodoLineKeys, readmeLineKeys(t)
	seen := map[assistantwire.TodoLineKey]bool{}
	for _, k := range keys {
		if !slices.Contains(documented, k) {
			t.Errorf("line key %s is not in spec/fixtures/todo-view/README.md's \"Line keys\"", k)
		}
	}
	for _, k := range documented {
		if !slices.Contains(keys, k) {
			t.Errorf("spec/fixtures/todo-view/README.md's \"Line keys\" lists %s, which the projection never writes", k)
		}
	}
	known := func(where string, v assistantwire.TodoSummary) {
		if !slices.Contains(assistantwire.TodoReasons, v.Reason) {
			t.Errorf("%s: reason %s", where, v.Reason)
		}
		if v.Line != nil {
			key := assistantwire.TodoLineKey(v.Line.Key)
			seen[key] = true
			if !key.Valid() {
				t.Errorf("%s: line key %s", where, v.Line.Key)
			}
		}
	}
	for _, c := range readCases[viewInput](t, "todo-view/todo_view.json") {
		list := viewList(t, c.Input)
		known(c.Name, View(relate(list)[0], c.Input.Now))
	}
	for _, c := range readCases[countsInput](t, "todo-counts/todo_counts.json") {
		list := listFacts(t, c.Input)
		for i, v := range Views(list, c.Input.Now) {
			known(c.Name+"/"+list[i].ID, v)
		}
	}
	for _, key := range keys {
		if !seen[key] {
			t.Errorf("no projection fixture produces line key %s", key)
		}
	}
}

// readmeLineKeys are the keys of the "### Line keys" table of spec/fixtures/todo-view/README.md.
func readmeLineKeys(t *testing.T) []assistantwire.TodoLineKey {
	t.Helper()
	readme, err := os.ReadFile(fixtures + "todo-view/README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(readme), "\n### Line keys\n")
	if !ok {
		t.Fatal(`spec/fixtures/todo-view/README.md has no "### Line keys"`)
	}
	if end := strings.Index(section, "\n#"); end >= 0 {
		section = section[:end]
	}
	var out []assistantwire.TodoLineKey
	for line := range strings.Lines(section) {
		if cell, ok := strings.CutPrefix(line, "| `"); ok {
			if key, _, ok := strings.Cut(cell, "`"); ok {
				out = append(out, assistantwire.TodoLineKey(key))
			}
		}
	}
	return out
}

// next_change_at is the first moment time alone changes the view, and windows are half open: just before it the view
// reads as it does now, at it the view reads differently, and a view without one reads the same a week on. Every view
// case, and every row of every list case.
func TestNextChangeAtOfEveryCase(t *testing.T) {
	check := func(t *testing.T, where string, now time.Time, at func(time.Time) assistantwire.TodoSummary) {
		v := at(now)
		if v.NextChangeAt.IsZero() {
			if later := at(now.Add(7 * 24 * time.Hour)); !sameView(later, v) {
				t.Errorf("%s has no next_change_at, but a week on it reads %+v", where, later)
			}
			return
		}
		if before := at(v.NextChangeAt.Add(-time.Nanosecond)); !sameView(before, v) || !before.NextChangeAt.Equal(v.NextChangeAt) {
			t.Errorf("%s: just before next_change_at %v it reads %+v, not %+v", where, v.NextChangeAt, before, v)
		}
		if after := at(v.NextChangeAt); sameView(after, v) {
			t.Errorf("%s: at next_change_at %v it still reads %+v", where, v.NextChangeAt, after)
		}
	}
	for _, c := range readCases[viewInput](t, "todo-view/todo_view.json") {
		list := viewList(t, c.Input)
		check(t, c.Name, c.Input.Now, func(at time.Time) assistantwire.TodoSummary { return Views(list, at)[0] })
	}
	for _, c := range readCases[countsInput](t, "todo-counts/todo_counts.json") {
		list := listFacts(t, c.Input)
		for i := range list {
			check(t, c.Name+"/"+list[i].ID, c.Input.Now,
				func(at time.Time) assistantwire.TodoSummary { return Views(list, at)[i] })
		}
	}
}
