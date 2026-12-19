package aggregatecursor_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extmgr/aggregatecursor"
)

// pagedSource answers a full snapshot of two changes, then the second one again after the first page's revision. The
// values are large enough that one page holds only one change.
type pagedSource struct{}

func (pagedSource) ReadAggregateCursor(_ context.Context, request assistantwire.AggregateCursorSourceRequest) (assistantwire.AggregateCursorSourceResponse, error) {
	value := strings.Repeat("x", 20<<10)
	first := assistantwire.AggregateCursorChange{ID: "item-a", Kind: assistantwire.AggregateCursorAdd, Revision: "revision-1", Value: value}
	second := assistantwire.AggregateCursorChange{ID: "item-b", Kind: assistantwire.AggregateCursorAdd, Revision: "revision-2", Value: value}
	switch request.AfterRevision {
	case "":
		return assistantwire.AggregateCursorSourceResponse{Revision: "revision-2", Changes: []assistantwire.AggregateCursorChange{first, second}}, nil
	case "revision-1":
		return assistantwire.AggregateCursorSourceResponse{Revision: "revision-2", Changes: []assistantwire.AggregateCursorChange{second}}, nil
	default:
		return assistantwire.AggregateCursorSourceResponse{Revision: "revision-2", Changes: []assistantwire.AggregateCursorChange{}}, nil
	}
}

// A page too large for one response ends with more=true and a cursor; the next poll returns the rest. The route is
// registered at the wire path and served over a real HTTP connection.
func TestAggregateCursorRoutePagesThroughHTTP(t *testing.T) {
	codec, err := aggregatecursor.NewCursorCodec([]byte(strings.Repeat("k", 32)), 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	registry := aggregatecursor.NewRegistry()
	if err := registry.Register("source-a", pagedSource{}); err != nil {
		t.Fatal(err)
	}
	handler := aggregatecursor.NewHandler(registry, codec, func() bool { return true }, nil)
	mux := http.NewServeMux()
	mux.Handle(assistantwire.AggregateCursorPath, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	fetch := func(cursor string) (*http.Response, assistantwire.AggregateCursorPage) {
		t.Helper()
		target := server.URL + assistantwire.AggregateCursorPath
		if cursor != "" {
			target += "?cursor=" + url.QueryEscape(cursor)
		}
		resp, err := server.Client().Get(target)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d", target, resp.StatusCode)
		}
		var page assistantwire.AggregateCursorPage
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
			t.Fatal(err)
		}
		return resp, page
	}

	first, page := fetch("")
	if len(page.Changes) != 1 || page.Changes[0].ID != "item-a" || !page.More || page.NextCursor == "" {
		t.Fatalf("first page %+v", page)
	}
	firstTag := first.Header.Get("ETag")
	if firstTag == "" {
		t.Fatal("first page has no ETag")
	}
	second, page := fetch(string(page.NextCursor))
	if len(page.Changes) != 1 || page.Changes[0].ID != "item-b" || page.More {
		t.Fatalf("second page %+v", page)
	}
	if second.Header.Get("ETag") == firstTag {
		t.Fatal("a different page kept the first ETag")
	}
}
