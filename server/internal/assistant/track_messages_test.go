//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// trackMessagesService is trackConversationsService with a transcript of four messages and two tool items.
func trackMessagesService(t *testing.T) (*Service, *fakeHub, *trustMemStore) {
	t.Helper()
	s, st := trackConversationsService(t)
	f := s.hub.(*fakeHub)
	at := func(m int) time.Time { return convDay.Add(time.Duration(m) * time.Minute) }
	f.items = []proto.Item{
		{Seq: 1, TS: at(1), Kind: proto.KindText, Role: "user", Text: "first question", ClientMsgID: "c-1"},
		{Seq: 2, TS: at(2), Kind: proto.KindToolUse, Role: "assistant", Text: "tool call"},
		{Seq: 3, TS: at(3), Kind: proto.KindText, Role: "assistant", Text: "first answer"},
		{Seq: 4, TS: at(4), Kind: proto.KindText, Role: "user", Text: "second question", ClientMsgID: "c-2"},
		{Seq: 5, TS: at(5), Kind: proto.KindText, Role: "assistant", Text: strings.Repeat("a", assistantwire.TrackMessageTextMax+10)},
	}
	return s, f, st
}

func serveTrackAs(s *Service, ext, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if ext != "" {
		r.Header.Set(RoleHeader, roleExtension)
		r.Header.Set(ExtensionHeader, ext)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func decodeTrackMessages(t *testing.T, w *httptest.ResponseRecorder) (assistantwire.TrackMessages, string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var out assistantwire.TrackMessages
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var seqs []string
	for _, m := range out.Messages {
		seqs = append(seqs, fmt.Sprintf("%d:%s", m.Seq, m.Role))
	}
	return out, strings.Join(seqs, ",")
}

// Reading a space conversation's words: only the user's and the assistant's, the latest within the limit, long text
// clipped, with the conversation's row.
func TestTrackMessagesReadsTheLatestWords(t *testing.T) {
	s, _, _ := trackMessagesService(t)
	const path = "/api/v1/assistant/tracks/qa-plain/conversations/plain-02-0000/messages"
	for _, ext := range []string{"", "qa-ext"} {
		out, seqs := decodeTrackMessages(t, serveTrackAs(s, ext, http.MethodGet, path, ""))
		if seqs != "1:user,3:assistant,4:user,5:assistant" {
			t.Fatalf("%q: %s", ext, seqs)
		}
		last := out.Messages[3]
		if n := len([]rune(last.Text)); n != assistantwire.TrackMessageTextMax || !last.Truncated {
			t.Errorf("%q: last text %d runes, truncated %v", ext, n, last.Truncated)
		}
		if c := out.Conversation; c.SessionID != "plain-02-0000" || c.MachineID != "server" || c.Space != "qa-plain" || c.Title != "Plain plain-02-0000" {
			t.Errorf("%q: conversation %+v", ext, c)
		}
	}
	if _, seqs := decodeTrackMessages(t, serveTrackAs(s, "qa-ext", http.MethodGet, path+"?limit=2", "")); seqs != "4:user,5:assistant" {
		t.Fatalf("limit 2: %s", seqs)
	}
	for _, limit := range []string{"0", "51", "-1", "x", "05"} {
		if w := serveTrackAs(s, "qa-ext", http.MethodGet, path+"?limit="+limit, ""); w.Code != http.StatusBadRequest {
			t.Errorf("limit %q: %d", limit, w.Code)
		}
	}
}

// Only an open conversation of that very space the caller is shown: another space's, an archived one, the main
// conversation, a space hidden from extensions and a row its policy hides all answer 404, to reads and sends alike.
func TestTrackMessagesStayInTheSpace(t *testing.T) {
	ctx := context.Background()
	s, f, _ := trackMessagesService(t)
	cases := []struct{ ext, slug, id string }{
		{"", "qa-plain", "fin-00-0000"},     // another space's conversation
		{"", "qa-finance", "plain-00-0000"}, // likewise, the other way round
		{"", "qa-plain", "plain-03-0000"},   // archived
		{"", "qa-plain", "main-0000-0000"},  // the main conversation
		{"", "qa-unknown", "plain-00-0000"}, // no such space
		{"", SpaceHealth, "sleep-000-0000"}, // the health space
		{"qa-ext", "qa-finance", "fin-00-0000"},
	}
	if err := s.tagConversation(ctx, "plain-01-0000", []string{categoryFinance}, infoTaggedByModel, ""); err != nil {
		t.Fatal(err)
	}
	cases = append(cases, struct{ ext, slug, id string }{"qa-ext", "qa-plain", "plain-01-0000"})
	for _, c := range cases {
		path := "/api/v1/assistant/tracks/" + c.slug + "/conversations/" + c.id + "/messages"
		if w := serveTrackAs(s, c.ext, http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("GET %q %s: %d", c.ext, path, w.Code)
		}
		if w := serveTrackAs(s, c.ext, http.MethodPost, path, `{"text":"hello"}`); w.Code != http.StatusNotFound {
			t.Errorf("POST %q %s: %d", c.ext, path, w.Code)
		}
	}
	if len(f.sentOnce) != 0 {
		t.Fatalf("a refused send reached a computer: %v", f.sentOnce)
	}
	// The user still reads the tagged row; the extension does not.
	if w := serveTrackAs(s, "", http.MethodGet, "/api/v1/assistant/tracks/qa-plain/conversations/plain-01-0000/messages", ""); w.Code != http.StatusOK {
		t.Fatalf("the user, a tagged row: %d", w.Code)
	}
}

// Sending is the owner's message to that conversation, once per client_msg_id; bad bodies send nothing.
func TestTrackSendDeliversOnce(t *testing.T) {
	s, f, _ := trackMessagesService(t)
	const path = "/api/v1/assistant/tracks/qa-plain/conversations/plain-02-0000/messages"
	w := serveTrackAs(s, "qa-ext", http.MethodPost, path, `{"text":"  next step?  ","client_msg_id":"space-op-1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("send: %d %s", w.Code, w.Body.String())
	}
	var sent assistantwire.TrackSent
	if err := json.Unmarshal(w.Body.Bytes(), &sent); err != nil || !sent.OK || sent.ClientMsgID != "space-op-1" {
		t.Fatalf("answer %s (%v)", w.Body.String(), err)
	}
	if len(f.sentOnce) != 1 {
		t.Fatalf("sends: %v", f.sentOnce)
	}
	got := f.sentOnce[0]
	if got["session_id"] != "plain-02-0000" || got["client_msg_id"] != "space-op-1" || !strings.Contains(fmt.Sprint(got["text"]), "next step?") {
		t.Fatalf("sent %v", got)
	}

	w = serveTrackAs(s, "", http.MethodPost, path, `{"text":"no id"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"client_msg_id":"space-`) {
		t.Fatalf("generated id: %d %s", w.Code, w.Body.String())
	}
	before := len(f.sentOnce)
	for _, body := range []string{``, `{}`, `{"text":"   "}`, `{"text":"` + strings.Repeat("x", assistantwire.TrackSendTextMax+1) + `"}`,
		`{"text":"ok","client_msg_id":"has space"}`, `{"text":"ok","client_msg_id":"` + strings.Repeat("i", assistantwire.TrackSendIDMax+1) + `"}`} {
		if w := serveTrackAs(s, "qa-ext", http.MethodPost, path, body); w.Code != http.StatusBadRequest {
			t.Errorf("body %.40q: %d", body, w.Code)
		}
	}
	if len(f.sentOnce) != before {
		t.Fatalf("a bad body was sent: %v", f.sentOnce[before:])
	}
}
