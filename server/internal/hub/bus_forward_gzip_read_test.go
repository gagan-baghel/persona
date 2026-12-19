package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hub/inboxdelta"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type readGzipExchange struct {
	accept   bool
	encoding string
}

// connectReadGzipManager lets the same manager serve an old identity reply or a negotiated gzip reply.
func connectReadGzipManager(t *testing.T, h *Hub, srv *httptest.Server, id string,
	replies map[string]assistantwire.HTTPResponse, corrupt bool,
) <-chan readGzipExchange {
	t.Helper()
	seen := make(chan readGzipExchange, 8)
	connectGuardManager(t, h, srv.URL, id, func(method string, params json.RawMessage) (any, error) {
		if method != assistantwire.MethodHTTP {
			return map[string]any{}, nil
		}
		var req assistantwire.HTTPRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		res, ok := replies[req.Path]
		if !ok {
			return assistantwire.HTTPResponse{Status: http.StatusNotFound}, nil
		}
		query, err := url.ParseQuery(req.Query)
		if err != nil {
			return nil, err
		}
		mode := query.Get("fixture")
		since := query.Get("since")
		if corrupt && mode == "truncated-retry" && since != "" {
			res.Body = []byte(strings.TrimSuffix(string(res.Body), "}") + `,"delta":true}`)
		}
		res = res.WithBodyGzip(req.AcceptBodyGzip && mode != "identity")
		encoding := http.Header(res.Header).Get("Content-Encoding")
		if corrupt && encoding == "gzip" && (mode == "truncated" || mode == "truncated-retry" && since == "") {
			res.Body = res.Body[:len(res.Body)-1]
		}
		seen <- readGzipExchange{req.AcceptBodyGzip, encoding}
		return res, nil
	})
	return seen
}

func requireReadGzipExchange(t *testing.T, seen <-chan readGzipExchange, encoding string) {
	t.Helper()
	select {
	case got := <-seen:
		if !got.accept || got.encoding != encoding {
			t.Fatalf("manager got accept_body_gzip=%v and answered %q, want true and %q", got.accept, got.encoding, encoding)
		}
	default:
		t.Fatal("the request did not reach the manager")
	}
}

func jsonGzipReadReply(body string) assistantwire.HTTPResponse {
	return assistantwire.HTTPResponse{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(body)}
}

func TestBusReadGzipMergedInbox(t *testing.T) {
	h, srv := bodyHub(t)
	const other = "m-gzip"
	const path = "/api/v1/inbox"
	const query = path + "?sources=all&folded=omit"
	inbox := func(id, cursor string) map[string]assistantwire.HTTPResponse {
		body := `{"as_of":"2026-12-05T00:00:00Z","cursor":` + strconv.Quote(cursor) +
			`,"items":[{"id":` + strconv.Quote(id) + `,"title":"` + strings.Repeat("Example inbox item. ", 500) + `"}]}`
		return map[string]assistantwire.HTTPResponse{path: jsonGzipReadReply(body)}
	}
	first := connectReadGzipManager(t, h, srv, busAssistant, inbox("inbox-first", "first-cursor"), false)
	second := connectReadGzipManager(t, h, srv, other, inbox("inbox-second", "second-cursor"), true)
	routes := srv.Config.Handler
	read := func(t *testing.T, suffix, mode string, appGzip bool) *httptest.ResponseRecorder {
		t.Helper()
		rec := getInbox(t.Context(), h, routes, query+suffix+"&fixture="+mode, i18n.En, appGzip, "If-None-Match", `"stale"`)
		encoding := "gzip"
		if mode == "identity" {
			encoding = ""
		}
		requireReadGzipExchange(t, first, encoding)
		requireReadGzipExchange(t, second, encoding)
		if len(first) != 0 || len(second) != 0 {
			t.Fatal("an inbox manager was asked again")
		}
		return rec
	}
	t.Run("body and validator", func(t *testing.T) {
		plain := read(t, "", "identity", false)
		packed := read(t, "", "packed", false)
		tag := plain.Header().Get("ETag")
		if plain.Code != http.StatusOK || packed.Code != http.StatusOK || packed.Header().Get("Content-Encoding") != "" ||
			!strings.HasPrefix(tag, `W/"i1-`) || packed.Header().Get("ETag") != tag || !bytes.Equal(plain.Body.Bytes(), packed.Body.Bytes()) ||
			!strings.Contains(packed.Body.String(), `"id":"inbox-first"`) || !strings.Contains(packed.Body.String(), `"id":"inbox-second"`) {
			t.Fatalf("merged identity: %d %v; merged gzip: %d %v", plain.Code, plain.Header(), packed.Code, packed.Header())
		}
		appGzip := read(t, "", "packed-for-app", true)
		if appGzip.Code != http.StatusOK || appGzip.Header().Get("Content-Encoding") != "gzip" ||
			appGzip.Header().Get("ETag") != tag || !bytes.Equal(unzipBusReply(t, appGzip.Body.Bytes()), plain.Body.Bytes()) {
			t.Fatalf("app gzip: %d %v", appGzip.Code, appGzip.Header())
		}
	})
	t.Run("merged cursor", func(t *testing.T) {
		plain := read(t, "&since=", "identity", false)
		packed := read(t, "&since=", "packed", false)
		var reply assistantwire.InboxSinceHead
		if plain.Code != http.StatusOK || packed.Code != http.StatusOK || !bytes.Equal(plain.Body.Bytes(), packed.Body.Bytes()) ||
			json.Unmarshal(packed.Body.Bytes(), &reply) != nil {
			t.Fatalf("merged cursor: identity %d, gzip %d", plain.Code, packed.Code)
		}
		cursors := inboxdelta.Split(reply.Cursor, true, []string{busAssistant, other})
		if cursors[busAssistant] != "first-cursor" || cursors[other] != "second-cursor" {
			t.Fatalf("merged cursor: %+v", cursors)
		}
	})
	t.Run("one corrupt manager fails the merge", func(t *testing.T) {
		for _, suffix := range []string{"", "&since="} {
			bad := read(t, suffix, "truncated", true)
			if bad.Code != http.StatusBadGateway || bad.Header().Get("Content-Encoding") != "" ||
				bad.Header().Get("ETag") != "" || !strings.Contains(bad.Body.String(), "decode manager gzip response") {
				t.Fatalf("corrupt inbox %q: %d %v %s", suffix, bad.Code, bad.Header(), bad.Body)
			}
		}
	})
	t.Run("corrupt full reply after a delta", func(t *testing.T) {
		cursor := inboxdelta.Join([]string{busAssistant, other}, []string{"first-cursor", "second-cursor"}, true)
		rec := getInbox(t.Context(), h, routes, query+"&fixture=truncated-retry&since="+url.QueryEscape(cursor), i18n.En, true)
		requireReadGzipExchange(t, first, "gzip")
		requireReadGzipExchange(t, second, "gzip")
		requireReadGzipExchange(t, second, "gzip")
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "decode manager gzip response") ||
			len(first) != 0 || len(second) != 0 {
			t.Fatalf("retry after delta: %d, %d and %d extra calls", rec.Code, len(first), len(second))
		}
	})
	t.Run("uncached merge also fails", func(t *testing.T) {
		h.inboxAnswers.off = true
		defer func() { h.inboxAnswers.off = false }()
		bad := read(t, "", "truncated", false)
		if bad.Code != http.StatusBadGateway || !strings.Contains(bad.Body.String(), "decode manager gzip response") {
			t.Fatalf("corrupt uncached inbox: %d %v %s", bad.Code, bad.Header(), bad.Body)
		}
	})
}

func TestBusReadGzipTodosList(t *testing.T) {
	h, srv := bodyHub(t)
	const path = "/api/v1/todos"
	res := jsonGzipReadReply(`{"todos":[{"id":"todo-fixture","title":"` + strings.Repeat("Example to-do. ", 650) + `"}]}`)
	http.Header(res.Header).Set(assistantwire.TodoRevisionHeader, `W/"tr1-manager"`)
	seen := connectReadGzipManager(t, h, srv, busAssistant, map[string]assistantwire.HTTPResponse{path: res}, false)
	routes := srv.Config.Handler
	plain := getInbox(t.Context(), h, routes, path+"?closed_limit=50&fields=list&fixture=identity", i18n.En, false)
	requireReadGzipExchange(t, seen, "")
	packed := getInbox(t.Context(), h, routes, path+"?closed_limit=50&fields=list", i18n.En, false)
	requireReadGzipExchange(t, seen, "gzip")
	tag, rev := plain.Header().Get("ETag"), plain.Header().Get(assistantwire.TodoRevisionHeader)
	if plain.Code != http.StatusOK || packed.Code != http.StatusOK || packed.Header().Get("Content-Encoding") != "" ||
		!strings.HasPrefix(tag, `W/"t1-`) || !strings.HasPrefix(rev, `W/"tr1-hub-`) ||
		packed.Header().Get("ETag") != tag || packed.Header().Get(assistantwire.TodoRevisionHeader) != rev ||
		!bytes.Equal(plain.Body.Bytes(), packed.Body.Bytes()) || !strings.Contains(packed.Body.String(), `"id":"todo-fixture"`) {
		t.Fatalf("to-dos identity: %d %v; to-dos gzip: %d %v", plain.Code, plain.Header(), packed.Code, packed.Header())
	}
	appGzip := getInbox(t.Context(), h, routes, path+"?closed_limit=50&fields=list", i18n.En, true)
	requireReadGzipExchange(t, seen, "gzip")
	if appGzip.Code != http.StatusOK || appGzip.Header().Get("Content-Encoding") != "gzip" ||
		appGzip.Header().Get("ETag") != tag || appGzip.Header().Get(assistantwire.TodoRevisionHeader) != rev ||
		!bytes.Equal(unzipBusReply(t, appGzip.Body.Bytes()), plain.Body.Bytes()) {
		t.Fatalf("to-dos app gzip: %d %v", appGzip.Code, appGzip.Header())
	}
}

func TestBusReadGzipConversationReplies(t *testing.T) {
	h, srv := bodyHub(t)
	m := boardNode(t, h, "server", func(context.Context, string, json.RawMessage) (any, error) { return nil, nil })
	m.setSessionList([]proto.Session{{MachineID: "server", SessionID: "trip", Assistant: true}, {MachineID: "server", SessionID: "control", Assistant: true}})
	const search = "/api/v1/assistant/search"
	const aiSearch = assistantwire.AiSearchPath
	const deletion = "/api/v1/assistant/conversations/trip"
	// Pad JSON documents above the manager's compression threshold.
	padding := `,"padding":"` + strings.Repeat("Example response. ", 500) + `"}`
	aiSearchReply := `{"engine":"llm","took_ms":12,"matches":[{"id":"j:trip","machine_id":"server","session_id":"trip","score":0.95,"confidence":95}]}`
	seen := connectReadGzipManager(t, h, srv, busAssistant, map[string]assistantwire.HTTPResponse{
		search:   jsonGzipReadReply(strings.TrimSuffix(deletedSearchReply, "}") + padding),
		aiSearch: jsonGzipReadReply(strings.TrimSuffix(aiSearchReply, "}") + padding),
		deletion: jsonGzipReadReply(`{"ok":true,"deleted":true` + padding),
	}, false)
	request := func(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(t.Context())
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.relayHTTP(w, r, busAssistant, false, false)
		requireReadGzipExchange(t, seen, "gzip")
		return w
	}
	if w := request(t, http.MethodGet, search, ""); w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" ||
		!strings.Contains(w.Body.String(), `"session_id":"trip"`) {
		t.Fatalf("search response: %d %v", w.Code, w.Header())
	}
	if w := request(t, http.MethodPost, aiSearch, `{"query":"trip","candidates":[]}`); w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" ||
		!strings.Contains(w.Body.String(), `"session_id":"trip"`) {
		t.Fatalf("ai-search response: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	if w := request(t, http.MethodDelete, deletion, `{"machine_id":"server"}`); w.Code != http.StatusOK ||
		w.Header().Get("Content-Encoding") != "" || !m.conversationDeleted("trip") {
		t.Fatalf("deletion receipt: %d %v, deleted %v", w.Code, w.Header(), m.conversationDeleted("trip"))
	}
	if w := request(t, http.MethodGet, search, ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"search_changed"`) {
		t.Fatalf("stale search response: %d %v", w.Code, w.Header())
	}
	if w := request(t, http.MethodPost, aiSearch, `{"query":"trip","candidates":[]}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"search_changed"`) {
		t.Fatalf("stale ai-search response: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
}

func TestBusReadGzipExclusions(t *testing.T) {
	for _, streams := range []bool{false, true} {
		t.Run("streams="+strconv.FormatBool(streams), func(t *testing.T) {
			h, srv := bodyHub(t)
			manager := &bodyManager{}
			connectBodyManager(t, h, srv, nil, streams, manager)
			for _, tc := range []struct {
				name           string
				admin, unknown bool
				size           int
				rangeHeader    string
			}{
				{name: "admin", admin: true},
				{name: "range", rangeHeader: "bytes=0-10"},
				{name: "known large body", size: bodyStreamMin},
				{name: "unknown large body", size: bodyStreamMin, unknown: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := httptest.NewRequest(http.MethodPost, "/api/v1/translate", strings.NewReader(strings.Repeat("a", tc.size))).WithContext(t.Context())
					r.Header.Set("Accept-Encoding", "gzip")
					r.Header.Set("Range", tc.rangeHeader)
					if tc.unknown {
						r.ContentLength = -1
					}
					w := httptest.NewRecorder()
					h.relayHTTP(w, r, busAssistant, false, tc.admin)
					how, got := manager.requests()
					want := assistantwire.MethodHTTP
					if streams && tc.size >= bodyStreamMin {
						want = assistantwire.MethodHTTPStreamed
					}
					if w.Code != http.StatusOK || len(got) == 0 || how[len(how)-1] != want || got[len(got)-1].AcceptBodyGzip {
						t.Fatalf("excluded request: %d %s, manager methods %v", w.Code, w.Body, how)
					}
				})
			}
		})
	}
}
