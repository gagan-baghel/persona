//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/agentprefs"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The Agents list's grouping and sort in display-settings (#18750).
func TestAgentsListViewSettings(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	call := func(method, body, role string) (int, assistantwire.AgentsDisplay) {
		t.Helper()
		w := boardCall(s, method, "/api/v1/agents/display-settings", body, role)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	if code, got := call("GET", "", roleAnswer); code != 200 || got.Grouping != "" || got.Sort != "" || got.SortByActivity {
		t.Fatalf("fresh hub: %d %+v", code, got)
	}
	for _, g := range []string{"repo", "space", "todo", "state", "machine", "app", "recent", "direction"} {
		if code, got := call("PUT", `{"grouping":"`+g+`"}`, roleFull); code != 200 || string(got.Grouping) != g {
			t.Fatalf("grouping %s: %d %+v", g, code, got)
		}
	}
	// in this order, so structural is the last one saved
	for _, c := range []struct {
		sort     string
		activity bool
	}{{"priority", false}, {"updated", true}, {"structural", false}} {
		if code, got := call("PUT", `{"sort":"`+c.sort+`"}`, roleFull); code != 200 || string(got.Sort) != c.sort || got.SortByActivity != c.activity {
			t.Fatalf("sort %s: %d %+v", c.sort, code, got)
		}
	}
	for _, body := range []string{`{"grouping":"project"}`, `{"grouping":""}`, `{"grouping":"Machine"}`, `{"grouping":5}`, `{"grouping":null}`,
		`{"sort":"state"}`, `{"sort":""}`, `{"sort":true}`, `{"grouping":"machine","sort":"priority"}`, `{"sort":"priority","sort_by_activity":true}`} {
		if code, _ := call("PUT", body, roleFull); code != http.StatusBadRequest {
			t.Fatalf("%s: %d, want 400", body, code)
		}
	}
	if code, _ := call("PUT", `{"grouping":"machine"}`, roleAnswer); code != http.StatusForbidden {
		t.Fatalf("answer-only grouping: %d", code)
	}
	if code, _ := call("PUT", `{"sort":"priority"}`, roleAnswer); code != http.StatusForbidden {
		t.Fatalf("answer-only sort: %d", code)
	}
	// refusals saved nothing
	if code, got := call("GET", "", roleFull); code != 200 || got.Grouping != "direction" || got.Sort != "structural" {
		t.Fatalf("after refusals: %d %+v", code, got)
	}
}

// An older client sends only the fields it knows: none of them clears a saved grouping or sort.
func TestAgentsListViewSurvivesOlderFields(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	path := "/api/v1/agents/display-settings"
	for _, body := range []string{`{"grouping":"machine"}`, `{"sort":"priority"}`} {
		if w := boardCall(s, "PUT", path, body, roleFull); w.Code != 200 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{"show_filter":true}`, `{"show_botmux":false}`, `{"show_botmux":true,"only_if_unset":true}`,
		`{"use_herdr_tab_name":true}`, `{"botmux_owner_union_id":""}`, `{"show_filter":false}`} {
		w := boardCall(s, "PUT", path, body, roleFull)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != 200 || got.Grouping != "machine" || got.Sort != "priority" || got.SortByActivity {
			t.Fatalf("%s changed the list view: %d %+v", body, w.Code, got)
		}
	}
}

// sort_by_activity and sort convert both ways: the switch on is updated, off is the default priority (#21940), never
// structural; updated alone reads as on.
func TestAgentsListViewSortConvertsWithTheActivitySwitch(t *testing.T) {
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	put := func(body string) assistantwire.AgentsDisplay {
		t.Helper()
		w := boardCall(s, "PUT", "/api/v1/agents/display-settings", body, roleFull)
		var got assistantwire.AgentsDisplay
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		return got
	}
	if got := put(`{"sort_by_activity":true}`); got.Sort != "updated" || !got.SortByActivity {
		t.Fatalf("switch on: %+v", got)
	}
	if got := put(`{"sort":"structural"}`); got.Sort != "structural" || got.SortByActivity {
		t.Fatalf("sort structural: %+v", got)
	}
	if got := put(`{"sort_by_activity":false}`); got.Sort != "priority" || got.SortByActivity {
		t.Fatalf("switch off: %+v", got)
	}
	if got := put(`{"sort":"updated"}`); got.Sort != "updated" || !got.SortByActivity {
		t.Fatalf("sort updated: %+v", got)
	}
	if got := put(`{"sort":"priority"}`); got.Sort != "priority" || got.SortByActivity {
		t.Fatalf("sort priority: %+v", got)
	}
	// what the store holds agrees, so a reader of either key sees the same choice
	var activity bool
	var sort string
	if _, err := st.Setting(context.Background(), agentprefs.AgentsSortByActivityKeyForTest, &activity); err != nil || activity {
		t.Fatalf("stored switch: %v %v", activity, err)
	}
	if _, err := st.Setting(context.Background(), agentprefs.AgentsSortKeyForTest, &sort); err != nil || sort != "priority" {
		t.Fatalf("stored sort: %q %v", sort, err)
	}
}

// A hub that saved only the older switch answers the sort it stands for; a saved word this version does not know reads
// as unset.
func TestAgentsListViewReadsOlderAndUnknownSavedValues(t *testing.T) {
	ctx := context.Background()
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	if err := st.PutSetting(ctx, agentprefs.AgentsSortByActivityKeyForTest, true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.agentPrefs().ReadDisplay(ctx); err != nil || got.Sort != "updated" || !got.SortByActivity || got.Grouping != "" {
		t.Fatalf("switch only: %+v %v", got, err)
	}
	if err := st.PutSetting(ctx, agentprefs.AgentsSortByActivityKeyForTest, false); err != nil {
		t.Fatal(err)
	}
	// off alone is the default order, as a hub that saved it before #18767 had it from a web that picked Priority (#21940)
	if got, err := s.agentPrefs().ReadDisplay(ctx); err != nil || got.Sort != "priority" || got.SortByActivity {
		t.Fatalf("switch off only: %+v %v", got, err)
	}
	for key, word := range map[string]string{agentprefs.AgentsGroupingKeyForTest: "kanban", agentprefs.AgentsSortKeyForTest: "random"} {
		if err := st.PutSetting(ctx, key, word); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.agentPrefs().ReadDisplay(ctx); err != nil || got.Grouping != "" || got.Sort != "priority" || got.SortByActivity {
		t.Fatalf("unknown saved words: %+v %v", got, err)
	}
	// an explicit structural is kept over the switch
	if err := st.PutSetting(ctx, agentprefs.AgentsSortKeyForTest, "structural"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.agentPrefs().ReadDisplay(ctx); err != nil || got.Sort != "structural" || got.SortByActivity {
		t.Fatalf("saved structural: %+v %v", got, err)
	}
}

// The row style (#18851): every word round-trips, others are refused, and it and the other fields leave each other be.
func TestAgentsListViewRowStyle(t *testing.T) {
	ctx := context.Background()
	st := &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()}
	s, _ := navigationService(t, st)
	call := func(body, role string) (int, assistantwire.AgentsDisplay) {
		t.Helper()
		w := boardCall(s, "PUT", "/api/v1/agents/display-settings", body, role)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	if got, err := s.agentPrefs().ReadDisplay(ctx); err != nil || got.RowStyle != "" {
		t.Fatalf("fresh hub: %+v %v", got, err)
	}
	for _, body := range []string{`{"grouping":"machine"}`, `{"sort":"priority"}`} {
		if code, _ := call(body, roleFull); code != 200 {
			t.Fatalf("%s: %d", body, code)
		}
	}
	for _, style := range []string{"avatar", "compact", "cards", "list"} {
		code, got := call(`{"row_style":"`+style+`"}`, roleFull)
		if code != 200 || string(got.RowStyle) != style || got.Grouping != "machine" || got.Sort != "priority" {
			t.Fatalf("row_style %s: %d %+v", style, code, got)
		}
	}
	for _, body := range []string{`{"row_style":"thin"}`, `{"row_style":""}`, `{"row_style":"List"}`, `{"row_style":2}`, `{"row_style":null}`,
		`{"row_style":"cards","grouping":"machine"}`, `{"row_style":"cards","sort_by_activity":true}`} {
		if code, _ := call(body, roleFull); code != http.StatusBadRequest {
			t.Fatalf("%s: %d, want 400", body, code)
		}
	}
	if code, _ := call(`{"row_style":"cards"}`, roleAnswer); code != http.StatusForbidden {
		t.Fatalf("answer-only: %d", code)
	}
	for _, body := range []string{`{"show_filter":true}`, `{"show_botmux":false}`, `{"use_herdr_tab_name":true}`, `{"sort_by_activity":true}`, `{"grouping":"state"}`, `{"sort":"updated"}`} {
		if code, got := call(body, roleFull); code != 200 || got.RowStyle != "list" {
			t.Fatalf("%s changed the row style: %d %+v", body, code, got)
		}
	}
	if err := st.PutSetting(ctx, agentprefs.AgentsRowStyleKeyForTest, "mosaic"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.agentPrefs().ReadDisplay(ctx); err != nil || got.RowStyle != "" {
		t.Fatalf("unknown saved word: %+v %v", got, err)
	}
}
