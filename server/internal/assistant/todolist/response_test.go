package todolist_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/todolist"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestETagHashesTheEncodedBytes(t *testing.T) {
	const want = `W/"tm1-ba7816bf8f01cfea414140de5dae2223"`
	if got := todolist.ETag([]byte("abc")); got != want {
		t.Fatalf("ETag = %q, want %q", got, want)
	}
	if got := todolist.ETag([]byte("abc\n")); got == want {
		t.Fatal("a trailing newline did not change the byte tag")
	}
}

func TestWriteResponseRevalidatesOnlyTaggedLists(t *testing.T) {
	body := []byte("{\"todos\":[]}\n")
	tag := todolist.ETag(body)
	for _, tc := range []struct {
		name     string
		tag      string
		match    []string
		wantCode int
	}{
		{"unconditional", tag, nil, http.StatusOK},
		{"different", tag, []string{`"a"`}, http.StatusOK},
		{"exact", tag, []string{tag}, http.StatusNotModified},
		{"strong form", tag, []string{strings.TrimPrefix(tag, "W/")}, http.StatusNotModified},
		{"wildcard", tag, []string{"*"}, http.StatusNotModified},
		{"list", tag, []string{`"a", ` + tag}, http.StatusNotModified},
		{"repeated header", tag, []string{`"a"`, tag}, http.StatusNotModified},
		{"untagged", "", []string{"*"}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := make(http.Header)
			header.Set("Content-Type", "application/json; charset=utf-8")
			header.Set(assistantwire.TodoRevisionHeader, "revision-1")
			if tc.tag != "" {
				header.Set("ETag", tc.tag)
			}
			r := httptest.NewRequest(http.MethodGet, "/api/v1/todos", nil)
			for _, value := range tc.match {
				r.Header.Add("If-None-Match", value)
			}
			w := httptest.NewRecorder()
			todolist.WriteResponse(w, r, header, 0, body)
			wantBody := string(body)
			if tc.wantCode == http.StatusNotModified {
				wantBody = ""
			}
			if w.Code != tc.wantCode || w.Body.String() != wantBody || !reflect.DeepEqual(w.Header(), header) {
				t.Fatalf("response = %d %q %v, want %d %q %v", w.Code, w.Body.String(), w.Header(), tc.wantCode, wantBody, header)
			}
		})
	}
}

func TestTodoCountRevisionFingerprintStableAndDistinct(t *testing.T) {
	c1 := assistantwire.TodoBoardCounts{PendingReview: 1, Todo: 1, OpenTotal: 2}
	c2 := assistantwire.TodoBoardCounts{Todo: 2, OpenTotal: 2}
	rA := todolist.CountRevision("instance", 7, "settings", c1)
	rA2 := todolist.CountRevision("instance", 7, "settings", c1)
	rB := todolist.CountRevision("instance", 7, "settings", c2)
	rWrite := todolist.CountRevision("instance", 8, "settings", c2)
	if rA != rA2 {
		t.Fatalf("same counts must be stable: %q vs %q", rA, rA2)
	}
	if rA == rB {
		t.Fatalf("different counts must differ: %q", rA)
	}
	if rB == rWrite {
		t.Fatalf("different write counters must differ: %q", rB)
	}
	if parts := strings.Split(rA, "."); len(parts) != 4 || strings.Join(parts[:3], ".") != "instance.7.settings" {
		t.Fatalf("revision %q must have four segments and preserve the instance, writes, and settings", rA)
	}
}
