package federation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func checkFailure(t *testing.T, reply *httptest.ResponseRecorder, status int) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(reply.Body.Bytes(), &fields); err != nil || reply.Code != status || fields["code"] == nil ||
		fields["next_cursor"] != nil || fields["tasks"] != nil || fields["revision"] != nil ||
		reply.Header().Get("ETag") != "" || reply.Header().Get(assistantwire.TaskRevisionHeader) != "" {
		t.Fatalf("expected failure %d without a window or validators; got %d %v %s", status, reply.Code, reply.Header(), reply.Body)
	}
}

func checkUnavailableRevision(t *testing.T, readers []Reader) {
	t.Helper()
	reply := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/revision", nil)
	request.Header.Set("If-None-Match", "*")
	Revision(reply, request, readers)
	checkFailure(t, reply, http.StatusConflict)
	var failure struct{ Code string }
	if err := json.Unmarshal(reply.Body.Bytes(), &failure); err != nil || failure.Code != assistantwire.CodeTaskRevisionUnavailable {
		t.Fatalf("revision error: %s (%v)", reply.Body, err)
	}
}

func TestIncompleteWindowRetriesFromSameCursor(t *testing.T) {
	query := url.Values{"limit": {"1"}}
	row := func(id assistantwire.TaskID, stamp int64) assistantwire.TaskSummary {
		return assistantwire.TaskSummary{ID: id, UpdatedAt: time.Unix(stamp, 0).UTC()}
	}
	team := healthy(t, "team", assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{row("missing", 20)}})
	first, _ := readList(t, query, healthy(t, "personal", assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{row("first", 30)}}), team)
	query.Set("cursor", first.NextCursor.String())
	page, err := assistantwire.ReadTaskPage(query)
	if err != nil {
		t.Fatal(err)
	}
	older := healthy(t, "personal", assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{row("older", 10)}, NextCursor: "more"})
	offline := assistantwire.HTTPResponse{
		Status: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": {"7"}}, Body: []byte(`{"code":"read_unavailable"}`),
	}
	failed := manager("team", offline)
	timeout := manager("other", assistantwire.HTTPResponse{Status: http.StatusGatewayTimeout, Body: []byte(`{"code":"timeout"}`)})
	for _, test := range []struct {
		name    string
		readers []Reader
		status  int
	}{
		{"one failed", []Reader{older, failed}, http.StatusServiceUnavailable},
		{"one timed out", []Reader{older, timeout}, http.StatusGatewayTimeout},
		{"two failed", []Reader{older, failed, timeout}, http.StatusServiceUnavailable},
		{"all failed", []Reader{failed, timeout}, http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?"+query.Encode(), nil)
			request.Header.Set("If-None-Match", "*")
			reply := httptest.NewRecorder()
			List(reply, request, page, test.readers)
			checkFailure(t, reply, test.status)
			if test.status == offline.Status && (reply.Body.String() != string(offline.Body) || reply.Header().Get("Retry-After") != "7") {
				t.Fatalf("lost first manager failure: %v %s", reply.Header(), reply.Body)
			}
			checkUnavailableRevision(t, test.readers)
		})
	}
	retry, _ := readList(t, query, older, team)
	if len(retry.Tasks) != 1 || retry.Tasks[0].ID != "missing" || retry.NextCursor == "" || retry.NextCursor == first.NextCursor {
		t.Fatalf("retry skipped the recovered manager: %+v", retry)
	}
}

func TestInvalidParticipantNeverContributesACursor(t *testing.T) {
	page, err := assistantwire.ReadTaskPage(nil)
	if err != nil {
		t.Fatal(err)
	}
	complete := healthy(t, "personal", assistantwire.TaskList{
		Tasks: []assistantwire.TaskSummary{{ID: "older", UpdatedAt: time.Unix(10, 0).UTC()}}, NextCursor: "more",
	})
	for _, test := range []struct {
		status int
		body   string
	}{
		{http.StatusOK, `{"tasks":`},
		{http.StatusOK, `{"tasks":null}`},
		{http.StatusPartialContent, `{"tasks":[],"next_cursor":"unsafe"}`},
		{http.StatusNotModified, `{"tasks":[]}`},
	} {
		readers := []Reader{complete, manager("team", assistantwire.HTTPResponse{
			Status: test.status, Body: []byte(test.body), Header: http.Header{assistantwire.TaskRevisionHeader: {`"rev"`}},
		})}
		reply := httptest.NewRecorder()
		List(reply, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), page, readers)
		checkFailure(t, reply, http.StatusBadGateway)
		if test.status != http.StatusOK {
			checkUnavailableRevision(t, readers)
		}
	}
}

func TestManagerDeadlinesPreserveRosterOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		timeout := func(id assistantwire.TaskManagerID, after time.Duration) Reader {
			return func(ctx context.Context) (assistantwire.TaskManagerID, assistantwire.HTTPResponse) {
				call, cancel := context.WithTimeout(ctx, after)
				defer cancel()
				<-call.Done()
				if call.Err() != context.DeadlineExceeded {
					t.Errorf("%s: %v", id, call.Err())
				}
				return id, assistantwire.HTTPResponse{
					Status: http.StatusBadGateway, Body: []byte(`{"code":"timeout","manager":"` + id.String() + `"}`),
				}
			}
		}
		page, err := assistantwire.ReadTaskPage(nil)
		if err != nil {
			t.Fatal(err)
		}
		complete := healthy(t, "personal", assistantwire.TaskList{
			Tasks: []assistantwire.TaskSummary{{ID: "older", UpdatedAt: time.Unix(10, 0).UTC()}}, NextCursor: "more",
		})
		readers := []Reader{complete, timeout("first", 2*time.Second), timeout("last", time.Second)}
		reply := httptest.NewRecorder()
		List(reply, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), page, readers)
		checkFailure(t, reply, http.StatusBadGateway)
		if reply.Body.String() != `{"code":"timeout","manager":"first"}` {
			t.Fatalf("failure depended on completion order: %s", reply.Body)
		}
		checkUnavailableRevision(t, readers)
	})
}

func TestFanOutCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan struct{}, 3)
		finished := make(chan struct{}, 3)
		blocked := func(ctx context.Context) (assistantwire.TaskManagerID, assistantwire.HTTPResponse) {
			started <- struct{}{}
			<-ctx.Done()
			finished <- struct{}{}
			return "", assistantwire.HTTPResponse{Status: 499}
		}
		page, err := assistantwire.ReadTaskPage(nil)
		if err != nil {
			t.Fatal(err)
		}
		reply := httptest.NewRecorder()
		go List(reply, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil), page, []Reader{blocked, blocked, blocked})
		synctest.Wait()
		if len(started) != 3 {
			t.Fatalf("only %d reads started before cancellation", len(started))
		}
		cancel()
		synctest.Wait()
		if len(finished) != 3 || reply.Code != 499 || reply.Body.Len() != 0 {
			t.Fatalf("%d reads stopped, reply %d %s", len(finished), reply.Code, reply.Body)
		}
	})
}
