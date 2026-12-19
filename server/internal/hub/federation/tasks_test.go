package federation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func manager(id assistantwire.TaskManagerID, response assistantwire.HTTPResponse) Reader {
	return func(context.Context) (assistantwire.TaskManagerID, assistantwire.HTTPResponse) {
		return id, response
	}
}

func healthy(t *testing.T, id assistantwire.TaskManagerID, list assistantwire.TaskList) Reader {
	t.Helper()
	body, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return manager(id, assistantwire.HTTPResponse{Status: http.StatusOK, Body: body, Header: http.Header{
		assistantwire.TaskRevisionHeader: {`W/"` + id.String() + `-rev"`},
	}})
}

func readList(t *testing.T, query url.Values, readers ...Reader) (assistantwire.TaskList, http.Header) {
	t.Helper()
	page, err := assistantwire.ReadTaskPage(query)
	if err != nil {
		t.Fatal(err)
	}
	reply := httptest.NewRecorder()
	List(reply, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?"+query.Encode(), nil), page, readers)
	var list assistantwire.TaskList
	if err := json.Unmarshal(reply.Body.Bytes(), &list); err != nil || reply.Code != http.StatusOK || list.Tasks == nil {
		t.Fatalf("list: %d %s (%v)", reply.Code, reply.Body, err)
	}
	if reply.Header().Get("ETag") != assistantwire.TaskListETag(reply.Body.Bytes()) {
		t.Fatalf("wrong page validator: %v", reply.Header())
	}
	return list, reply.Header()
}

func TestOrderedWindows(t *testing.T) {
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	counts := assistantwire.TaskListCounts{Open: 2, NeedsYou: 1, Closed: 1}
	personal := assistantwire.TaskList{Counts: counts, Tasks: []assistantwire.TaskSummary{
		{ID: "same", Phase: assistantwire.CoreTaskPhaseWorking, UpdatedAt: at},
		{ID: "decision", Phase: assistantwire.CoreTaskPhaseNeedsYou, UpdatedAt: at.Add(-time.Minute)},
		{ID: "older", Phase: assistantwire.CoreTaskPhaseDone, UpdatedAt: at.Add(-time.Hour)},
	}}
	team := assistantwire.TaskList{Counts: counts, Tasks: slices.Clone(personal.Tasks)}
	team.Tasks[1].Phase = assistantwire.CoreTaskPhasePendingReview
	team.Tasks[2].Phase = assistantwire.CoreTaskPhaseCancelled
	all := []string{"personal/same", "team/same", "personal/decision", "team/decision", "personal/older", "team/older"}
	var revision string
	for _, test := range []struct {
		filter string
		pairs  []string
	}{
		{"", all}, {"active", all[:4]}, {"needs_you", all[2:4]}, {"closed", all[4:]},
	} {
		query := url.Values{"limit": {"1"}, "filter": {test.filter}}
		for index, want := range test.pairs {
			page, err := assistantwire.ReadTaskPage(query)
			if err != nil {
				t.Fatal(err)
			}
			participant := func(id assistantwire.TaskManagerID, list assistantwire.TaskList) Reader {
				rows := slices.DeleteFunc(slices.Clone(list.Tasks), func(row assistantwire.TaskSummary) bool {
					return !page.Matches(row.Phase)
				})
				for index := range rows {
					rows[index].Manager = id
				}
				list.Tasks, list.NextCursor = page.Slice(rows, false)
				return healthy(t, id, list)
			}
			list, headers := readList(t, query, participant("team", team), participant("personal", personal))
			if len(list.Tasks) != 1 || list.Counts != (assistantwire.TaskListCounts{Open: 4, NeedsYou: 2, Closed: 2}) {
				t.Fatalf("merged page %v = %+v", query, list)
			}
			row := list.Tasks[0]
			if row.Manager.String()+"/"+row.ID.String() != want || (list.NextCursor != "") != (index < len(test.pairs)-1) {
				t.Fatalf("merged page %v = %+v, want %s", query, list, want)
			}
			tag := headers.Get(assistantwire.TaskRevisionHeader)
			if tag == "" || revision != "" && tag != revision {
				t.Fatalf("revision changed across windows: %q, %q", revision, tag)
			}
			revision = tag
			query.Set("cursor", list.NextCursor.String())
		}
	}
}

func TestDeduplicateBeforeWindowByManagerAndID(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	personal := healthy(t, "personal", assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{
		{ID: "b", Manager: "wrong", UpdatedAt: at},
		{ID: "a", UpdatedAt: at.Add(-time.Hour)},
		{ID: "a", UpdatedAt: at},
		{ID: "a", UpdatedAt: at},
	}})
	team := healthy(t, "team", assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{{ID: "a", Manager: "personal", UpdatedAt: at}}})
	for _, readers := range [][]Reader{{personal, team}, {team, personal}} {
		list, _ := readList(t, url.Values{"limit": {"3"}}, readers...)
		var pairs []string
		for _, row := range list.Tasks {
			pairs = append(pairs, row.Manager.String()+"/"+row.ID.String())
		}
		if !slices.Equal(pairs, []string{"personal/a", "personal/b", "team/a"}) || list.NextCursor != "" {
			t.Fatalf("unexpected identities or extra page: %+v", list)
		}
	}
}

func TestLegacyUnfilteredWindow(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	query := url.Values{"limit": {"1"}, "filter": {"needs_you"}}
	personal := healthy(t, "personal", assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{}, Counts: assistantwire.TaskListCounts{Open: 1}})
	for index, row := range []assistantwire.TaskSummary{
		{ID: "legacy-done", Phase: assistantwire.CoreTaskPhaseDone, UpdatedAt: at.Add(time.Hour)},
		{ID: "legacy-decision", Phase: assistantwire.CoreTaskPhaseNeedsYou, UpdatedAt: at},
		{ID: "legacy-verification", Phase: assistantwire.CoreTaskPhasePendingReview, UpdatedAt: at.Add(-time.Minute)},
	} {
		legacy := assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{row}, Counts: assistantwire.TaskListCounts{Open: 2, NeedsYou: 1, Closed: 1}}
		if index < 2 {
			legacy.NextCursor = "manager-only"
		}
		list, _ := readList(t, query, personal, healthy(t, "team", legacy))
		if list.Counts != (assistantwire.TaskListCounts{Open: 3, NeedsYou: 1, Closed: 1}) || (list.NextCursor != "") != (index < 2) {
			t.Fatalf("legacy window %d: %+v", index, list)
		}
		if index == 0 && len(list.Tasks) != 0 || index != 0 && (len(list.Tasks) != 1 || list.Tasks[0].ID != row.ID || list.Tasks[0].Manager != "team") {
			t.Fatalf("filter must follow windowing: %+v", list)
		}
		query.Set("cursor", list.NextCursor.String())
	}
}

func TestListAndRevisionShareSnapshot(t *testing.T) {
	empty := assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{}}
	readers := []Reader{healthy(t, "personal", empty), healthy(t, "team", empty)}
	_, headers := readList(t, nil, readers...)
	tag := headers.Get(assistantwire.TaskRevisionHeader)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/revision", nil)
	reply := httptest.NewRecorder()
	Revision(reply, request, readers)
	var snapshot assistantwire.TaskRevision
	if err := json.Unmarshal(reply.Body.Bytes(), &snapshot); err != nil || reply.Code != http.StatusOK ||
		tag == "" || snapshot.Revision != tag || reply.Header().Get("ETag") != tag || reply.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("revision does not validate the list: %v %s (%v)", reply.Header(), reply.Body, err)
	}
	request.Header.Set("If-None-Match", tag)
	reply = httptest.NewRecorder()
	Revision(reply, request, readers)
	if reply.Code != http.StatusNotModified || reply.Body.Len() != 0 {
		t.Fatalf("conditional revision: %d %s", reply.Code, reply.Body)
	}
}

func TestEmptyAndUnversionedLists(t *testing.T) {
	empty := healthy(t, "personal", assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{}})
	legacy := manager("team", assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"tasks":[]}`)})
	list, headers := readList(t, nil, empty, legacy)
	if len(list.Tasks) != 0 || list.NextCursor != "" || list.Counts != (assistantwire.TaskListCounts{}) ||
		headers.Get(assistantwire.TaskRevisionHeader) != "" {
		t.Fatalf("empty list: %+v, %v", list, headers)
	}
	checkUnavailableRevision(t, []Reader{empty, legacy})
}
