package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestKBRPCReadsAndUpdates(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	c := &kb.Chat{ID: "example-chat", Source: "example", Name: "Example"}
	if err := e.Store.PutChat(c); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, e.Store.Zone())
	if err := e.Store.AppendMessages(c, []kb.Line{{At: at, Sender: "Example", Text: "a searchable line\ncontinued"},
		{At: at.Add(time.Minute), Sender: "Example", Text: "second"}}); err != nil {
		t.Fatal(err)
	}
	ask := func(method, raw string) string {
		t.Helper()
		out, ok, err := s.Request(context.Background(), method, json.RawMessage(raw))
		if !ok || err != nil {
			t.Fatalf("%s: handled=%v err=%v", method, ok, err)
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := ask(assistantwire.MethodKBUpdate, `{"kind":"projects","id":"example","name":"Example","summary":"confirmed context","tags":["work"],"chats":["example-chat"]}`); got != `{"id":"example"}` {
		t.Fatal(got)
	}
	if got := ask(assistantwire.MethodKBList, `{"kind":"projects","tag":"work","limit":1}`); !strings.Contains(got, `"id":"example"`) || !strings.Contains(got, `"tags":["work"]`) {
		t.Fatal(got)
	}
	if got := ask(assistantwire.MethodKBGet, `{"kind":"projects","id":"example"}`); !strings.Contains(got, "confirmed context") || !strings.Contains(got, "example-chat") || strings.Contains(got, `"agents"`) {
		t.Fatal(got)
	}
	if got := ask(assistantwire.MethodKBDay, `{"id":"example-chat","day":"2026-01-02"}`); !strings.Contains(got, `"n":3`) || !strings.Contains(got, `"n":5`) || !strings.Contains(got, `\ncontinued`) {
		t.Fatal(got)
	}
	if got := ask(assistantwire.MethodKBSearch, `{"query":"searchable","messages":true,"limit":1}`); !strings.Contains(got, "messages/2026-01-02.md") {
		t.Fatal(got)
	}
	if got := ask(assistantwire.MethodKBSearch, `{"query":"searchable","messages":false}`); got != `{"hits":[]}` {
		t.Fatal(got)
	}
	if got := ask(assistantwire.MethodKBList, `{"kind":"people"}`); got != `{"items":[],"tags":[],"total":0}` {
		t.Fatal(got)
	}
	if err := e.Store.AppendMessages(c, []kb.Line{{At: time.Now(), Sender: "Example", Text: "recent content"}}); err != nil {
		t.Fatal(err)
	}
	if got := ask(assistantwire.MethodKBGet, `{"kind":"chats","id":"example-chat","recent_chars":0}`); strings.Contains(got, `"recent"`) {
		t.Fatalf("explicit zero must omit recent messages: %s", got)
	}
	if got := ask(assistantwire.MethodKBGet, `{"kind":"chats","id":"example-chat"}`); !strings.Contains(got, "recent content") {
		t.Fatalf("default recent messages: %s", got)
	}
}

func TestKBRPCBodylessItems(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	t1 := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	for _, it := range []*kb.Item{
		{Kind: kb.KindDoc, ID: "untitled-stub", Source: "lark", URL: "https://tenant.feishu.cn/docx/doxStub", At: t2},
		{Kind: kb.KindMeeting, ID: "min-stub", Source: "extchat", Title: "Weekly", URL: "https://tenant.feishu.cn/minutes/obcnStub", At: t1},
		{Kind: kb.KindDoc, ID: "has-body", Source: "lark", Title: "Filled", URL: "https://tenant.feishu.cn/docx/doxFilled", Content: "body", At: t2},
		{Kind: kb.KindDoc, ID: "own-source", Source: "larksync", URL: "https://tenant.feishu.cn/docx/doxOwn", At: t2},
		{Kind: kb.KindDoc, ID: "no-url", Source: "lark", Title: "Local", At: t2},
	} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	out, ok, err := s.Request(context.Background(), assistantwire.MethodKBBodylessItems,
		json.RawMessage(`{"kinds":["docs","meetings"],"exclude_source":"larksync","limit":10}`))
	if !ok || err != nil {
		t.Fatalf("kb.bodyless_items: handled=%v err=%v", ok, err)
	}
	res, ok := out.(assistantwire.KBBodylessItemsResult)
	if !ok {
		t.Fatalf("unexpected type %T", out)
	}
	if len(res.Items) != 2 {
		t.Fatalf("items = %+v, want 2 bodyless external items", res.Items)
	}
	if res.Items[0].ID != "untitled-stub" || res.Items[1].ID != "min-stub" {
		t.Fatalf("order/ids = %+v, want untitled-stub then min-stub", res.Items)
	}
}

func TestKBRPCPeopleListSkipsIgnoredBeforePaging(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	for i, status := range []string{"ignored", "", "self", "active"} {
		id := fmt.Sprintf("person-%d", i)
		if err := e.Store.PutPerson(&kb.Person{ID: id, Name: id, Status: status,
			Tagging: kb.Tagging{Relevance: 100 - i, Tags: []string{"work"}}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tag := range []string{"", "work"} {
		for offset := 0; offset <= 3; offset++ {
			raw, err := json.Marshal(assistantwire.KBListParams{Kind: kb.KindPerson, Tag: tag, Limit: 1, Offset: offset})
			if err != nil {
				t.Fatal(err)
			}
			out, handled, err := s.Request(context.Background(), assistantwire.MethodKBList, raw)
			if !handled || err != nil {
				t.Fatalf("tag %q offset %d: handled=%v err=%v", tag, offset, handled, err)
			}
			page := out.(assistantwire.KBListResult)
			if page.Total != 3 || len(page.Items) != min(1, 3-offset) {
				t.Fatalf("tag %q offset %d: %+v", tag, offset, page)
			}
			if offset < 3 && page.Items[0].ID != fmt.Sprintf("person-%d", offset+1) {
				t.Fatalf("tag %q offset %d: wrong person %+v", tag, offset, page)
			}
			if offset < 2 {
				if page.NextOffset == nil || *page.NextOffset != offset+1 {
					t.Fatalf("tag %q offset %d: wrong next offset %+v", tag, offset, page)
				}
			} else if page.NextOffset != nil {
				t.Fatalf("tag %q offset %d: unexpected next offset %+v", tag, offset, page)
			}
		}
	}
}

func TestKBRPCRejectsInvalidParamsBeforeWriting(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	for _, tc := range []struct{ method, raw string }{
		{assistantwire.MethodKBUpdate, `{"kind":"projects","id":"bad","summmary":"lost correction"}`},
		{assistantwire.MethodKBUpdate, `{"kind":"projects","id":" "}`},
		{assistantwire.MethodKBUpdate, `{"kind":"unknown","id":"bad"}`},
		{assistantwire.MethodKBUpdate, `{"kind":"projects","id":"bad"} {}`},
		{assistantwire.MethodKBUpdate, `null`},
		{assistantwire.MethodKBUpdate, `[]`},
		{assistantwire.MethodKBList, `{"kind":"unknown"}`},
		{assistantwire.MethodKBList, `{"kind":"projects","limit":201}`},
		{assistantwire.MethodKBList, `{"kind":"projects","limit":-1}`},
		{assistantwire.MethodKBList, `{"kind":"projects","offset":-1}`},
		{assistantwire.MethodKBGet, `{"kind":"people"}`},
		{assistantwire.MethodKBGet, `{"kind":"people","id":"x","recent_chars":20001}`},
		{assistantwire.MethodKBGet, `{"kind":"people","id":"x","recent_chars":-1}`},
		{assistantwire.MethodKBDay, `{"id":"example","day":"2026-02-30"}`},
		{assistantwire.MethodKBDay, `{"day":"2026-01-02"}`},
		{assistantwire.MethodKBSearch, `{"query":" "}`},
		{assistantwire.MethodKBSearch, `{"query":"x","limit":201}`},
		{assistantwire.MethodKBSearch, `{"query":"x","limit":-1}`},
		{assistantwire.MethodKBSearch, `{"query":"x","messages":"false"}`},
		{assistantwire.MethodKBUpdate, `{"kind":"projects","id":"bad","summary":"` + strings.Repeat("x", 1<<20) + `"}`},
	} {
		_, handled, err := s.Request(context.Background(), tc.method, json.RawMessage(tc.raw))
		var re *rpc.Error
		if !handled || !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
			t.Fatalf("%s %s: handled=%v err=%v", tc.method, tc.raw, handled, err)
		}
	}
	if projects := kbEng(t, s).Store.Projects(); len(projects) != 0 {
		t.Fatalf("invalid calls wrote projects: %+v", projects)
	}
	for _, method := range []string{assistantwire.MethodKBGet, assistantwire.MethodKBDay, assistantwire.MethodKBUpdate} {
		raw := `{"kind":"people","id":"missing"}`
		if method == assistantwire.MethodKBDay {
			raw = `{"id":"missing","day":"2026-01-02"}`
		}
		_, _, err := s.Request(context.Background(), method, json.RawMessage(raw))
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != "not_found" {
			t.Fatalf("%s missing: %v", method, err)
		}
	}
	if _, handled, _ := s.RPCRequest(context.Background(), "kb.forget", json.RawMessage(`{}`)); handled {
		t.Fatal("public RPC took an internal method")
	}
}

func TestKBRPCListPagesEveryEntity(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	for i := range 205 {
		id := fmt.Sprintf("example-%03d", i)
		if err := e.Store.PutProject(&kb.Project{Slug: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for offset := 0; ; {
		raw, _ := json.Marshal(assistantwire.KBListParams{Kind: kb.KindProject, Limit: 200, Offset: offset})
		out, handled, err := s.Request(context.Background(), assistantwire.MethodKBList, raw)
		if !handled || err != nil {
			t.Fatalf("offset %d: %v", offset, err)
		}
		page := out.(assistantwire.KBListResult)
		if page.Total != 205 || len(page.Items) != min(200, 205-offset) {
			t.Fatalf("offset %d: %+v", offset, page)
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate entity %s", item.ID)
			}
			seen[item.ID] = true
		}
		if page.NextOffset == nil {
			break
		}
		if *page.NextOffset != offset+len(page.Items) {
			t.Fatalf("next offset: %d", *page.NextOffset)
		}
		offset = *page.NextOffset
	}
	if len(seen) != 205 {
		t.Fatalf("listed %d of 205 entities", len(seen))
	}
	out, _, err := s.Request(context.Background(), assistantwire.MethodKBList, json.RawMessage(`{"kind":"projects","offset":999999999}`))
	if err != nil {
		t.Fatal(err)
	}
	page := out.(assistantwire.KBListResult)
	if page.Total != 205 || len(page.Items) != 0 || page.NextOffset != nil {
		t.Fatalf("past the end: %+v", page)
	}
}

// An extension's kb.update (as the manager hands it over, #6100): attributed, with evidence and the replaced values;
// refused with conflict on what the user holds; evidence and unlock only for extensions; kb.list since.
func TestKBRPCExtensionWrites(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	if err := e.Store.PutChat(&kb.Chat{ID: "example-chat", Source: "example", Name: "Example"}); err != nil {
		t.Fatal(err)
	}
	ask := func(method, raw string) (string, error) {
		t.Helper()
		out, ok, err := s.Request(context.Background(), method, json.RawMessage(raw))
		if !ok {
			t.Fatalf("%s not handled", method)
		}
		b, _ := json.Marshal(out)
		return string(b), err
	}
	ext := func(params string) (string, error) {
		return ask(assistantwire.MethodKBExtensionUpdate, `{"extension":"curator","params":`+params+`}`)
	}
	got, err := ext(`{"kind":"chats","id":"example-chat","summary":"reviewed","evidence":[{"chat":"example-chat","day":"2026-01-02","n":3}]}`)
	if err != nil || got != `{"id":"example-chat","before":{"summary":""}}` {
		t.Fatalf("%s %v", got, err)
	}
	got, _ = ask(assistantwire.MethodKBGet, `{"kind":"chats","id":"example-chat","recent_chars":0}`)
	if !strings.Contains(got, `\"by\":\"ext:curator\"`) && !strings.Contains(got, `"by":"ext:curator"`) {
		t.Fatalf("provenance not in kb.get: %s", got)
	}
	if _, err := ask(assistantwire.MethodKBExtensionUpdate, `{"extension":"renamed-curator","storage_id":"curator","params":{"kind":"chats","id":"example-chat","summary":"reviewed again"}}`); err != nil {
		t.Fatalf("renamed installation lost its own field: %v", err)
	}
	got, _ = ask(assistantwire.MethodKBGet, `{"kind":"chats","id":"example-chat","recent_chars":0}`)
	if !strings.Contains(got, "ext:curator") || strings.Contains(got, "ext:renamed-curator") {
		t.Fatalf("stored field ownership moved: %s", got)
	}
	if _, err := e.Apply(kb.KindChat, "example-chat", kb.Update{Name: "the user's name"}); err != nil {
		t.Fatal(err)
	}
	_, err = ext(`{"kind":"chats","id":"example-chat","name":"extension name"}`)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != assistantwire.CodeKBConflict || string(re.Data) != `{"owners":{"name":"user"}}` {
		t.Fatalf("conflict: %v", err)
	}
	for _, bad := range []string{
		`{"kind":"chats","id":"example-chat","evidence":[{"chat":"","day":"2026-01-02"}]}`,
		`{"kind":"chats","id":"example-chat","evidence":[{"chat":"c","day":"Jan 2"}]}`,
		`{"kind":"chats","id":"example-chat","unlock":["nope"]}`,
	} {
		if _, err := ext(bad); !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	if _, err := ask(assistantwire.MethodKBUpdate, `{"kind":"chats","id":"example-chat","unlock":["summary"]}`); !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
		t.Fatalf("unlock without an extension: %v", err)
	}
	if _, err := ask(assistantwire.MethodKBExtensionUpdate, `{"params":{"kind":"chats","id":"example-chat"}}`); !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
		t.Fatalf("no extension: %v", err)
	}
	if got, err := ask(assistantwire.MethodKBList, `{"kind":"chats","since":"2999-01-01T00:00:00Z"}`); err != nil || got != `{"items":[],"tags":[],"total":0}` {
		t.Fatalf("since: %s %v", got, err)
	}
	if _, err := ask(assistantwire.MethodKBList, `{"kind":"chats","since":"yesterday"}`); !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
		t.Fatalf("bad since: %v", err)
	}
}

// A person's profile through kb.update (an extension's own), with what the update carried that a person does not use
// named in ignored; kb.get gives it back structured, summary.md shows it labelled; a profile that breaks a rule is
// invalid_params and nothing is written.
func TestKBRPCPersonProfile(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	if err := e.Store.PutPerson(&kb.Person{ID: "example-person", Name: "Example Person"}); err != nil {
		t.Fatal(err)
	}
	ask := func(method, raw string) (string, error) {
		t.Helper()
		out, ok, err := s.Request(context.Background(), method, json.RawMessage(raw))
		if !ok {
			t.Fatalf("%s not handled", method)
		}
		b, _ := json.Marshal(out)
		return string(b), err
	}
	ext := func(params string) (string, error) {
		return ask(assistantwire.MethodKBExtensionUpdate, `{"extension":"people-notes","params":`+params+`}`)
	}
	got, err := ext(`{"kind":"people","id":"example-person","summary":"hand-written","log":"x","profile":{` +
		`"facts":[{"text":"runs the example team","sources":["chats/dm-1"]}],` +
		`"inferences":[{"text":"busy on Mondays","basis":"slow replies on Mondays","sources":["chats/dm-1"]}],` +
		`"commitments":[{"text":"share the slides","owes":"them","sources":["chats/dm-1"]}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	var res assistantwire.KBUpdateResult
	if err := json.Unmarshal([]byte(got), &res); err != nil || res.ID != "example-person" || string(res.Before["profile"]) != "null" ||
		len(res.Ignored) != 2 || res.Ignored[0].Field != "log" || res.Ignored[1].Field != "summary" || !strings.Contains(res.Ignored[1].Reason, "profile") {
		t.Fatalf("result %s", got)
	}
	got, _ = ask(assistantwire.MethodKBGet, `{"kind":"people","id":"example-person","recent_chars":0}`)
	var d assistantwire.KBGetResult
	if err := json.Unmarshal([]byte(got), &d); err != nil || d.Detail == nil {
		t.Fatalf("get %s", got)
	}
	rec, ok := d.Detail.Profiles["ext:people-notes"]
	if !ok || rec.Profile.Commitments[0].Owes != "them" || !strings.Contains(d.Detail.Summary, "[推断·仅供参考] busy on Mondays（依据：slow replies on Mondays）") ||
		strings.Contains(d.Detail.Summary, "hand-written") {
		t.Fatalf("detail %+v\n%s", d.Detail.Profiles, d.Detail.Summary)
	}
	var re *rpc.Error
	if _, err := ext(`{"kind":"people","id":"example-person","note":"n","profile":{"inferences":[{"text":"t","sources":["s"]}]}}`); !errors.As(err, &re) ||
		re.Code != bus.CodeInvalidParams || !strings.Contains(re.Message, "basis") {
		t.Fatalf("invalid profile: %v", err)
	}
	if p, _ := e.Store.Person("example-person"); p.Note != "" {
		t.Fatalf("a refused update wrote the note: %q", p.Note)
	}
	if _, err := ext(`{"kind":"people","id":"example-person","profile":{"facts":[{"text":"t","sources":["s"],"source_url":"x"}]}}`); !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
		t.Fatalf("an unknown key is still refused: %v", err)
	}
	// The user's path (no extension) says what it did not use too.
	if got, err := ask(assistantwire.MethodKBUpdate, `{"kind":"people","id":"example-person","summary":"x"}`); err != nil || !strings.Contains(got, `"ignored":[{"field":"summary"`) {
		t.Fatalf("user update: %s %v", got, err)
	}
}

// kb.recent is one feed over every source: chats of any source (with it), documents, meetings, events, recordings.
func TestKBRPCRecentAcrossSources(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	now := time.Now().UTC()
	for _, c := range []*kb.Chat{
		{ID: "lark-a", Source: "lark", Name: "A", LastAt: now.Add(-time.Hour)},
		{ID: "mail-b", Source: "mail", Name: "B", LastAt: now.Add(-2 * time.Hour)},
		{ID: "wechat-c", Source: "wechat", Name: "C", LastAt: now.Add(-72 * time.Hour)},
	} {
		if err := e.Store.PutChat(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Store.PutItem(&kb.Item{Kind: kb.KindEvent, ID: "ev", Title: "Standup", At: now.Add(-30 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	since := now.Add(-24 * time.Hour).Format(time.RFC3339)
	out, ok, err := s.Request(context.Background(), assistantwire.MethodKBRecent, json.RawMessage(`{"since":"`+since+`"}`))
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	r := out.(assistantwire.KBRecentResult)
	var got []string
	for _, en := range r.Items {
		got = append(got, en.Kind+"/"+en.ID+"/"+en.Source)
	}
	if strings.Join(got, ",") != "events/ev/,chats/lark-a/lark,chats/mail-b/mail" || r.Total != 3 {
		t.Fatalf("recent: %v", got)
	}
	out, _, _ = s.Request(context.Background(), assistantwire.MethodKBRecent, json.RawMessage(`{"since":"`+since+`","kinds":["chats"],"limit":1}`))
	if r := out.(assistantwire.KBRecentResult); len(r.Items) != 1 || r.NextOffset == nil || *r.NextOffset != 1 {
		t.Fatalf("page: %+v", r)
	}
	var re *rpc.Error
	for _, bad := range []string{`{}`, `{"since":"x"}`, `{"since":"` + since + `","kinds":["nope"]}`} {
		if _, _, err := s.Request(context.Background(), assistantwire.MethodKBRecent, json.RawMessage(bad)); !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}

// Disabled, starting and successfully empty are different responses on both read transports.
func TestKBAvailabilityCodes(t *testing.T) {
	f := newFakeHub()
	f.hello.KB = &assistantwire.KBSettings{Off: true}
	off := newComponent(t, f, nil, Options{Dir: t.TempDir()})
	for _, method := range []string{assistantwire.MethodKBList, assistantwire.MethodKBGet, assistantwire.MethodKBSearch} {
		raw := json.RawMessage(`{"kind":"projects"}`)
		if method == assistantwire.MethodKBGet {
			raw = json.RawMessage(`{"kind":"projects","id":"example"}`)
		}
		if method == assistantwire.MethodKBSearch {
			raw = json.RawMessage(`{"query":"example"}`)
		}
		_, handled, err := off.Request(context.Background(), method, raw)
		var coded *rpc.Error
		if !handled || !errors.As(err, &coded) || coded.Code != assistantwire.CodeKBDisabled {
			t.Fatalf("%s: handled=%v err=%v", method, handled, err)
		}
	}
	var coded *rpc.Error
	if !errors.As(kbError(ErrKBNotOpen), &coded) || coded.Code != assistantwire.CodeKBUnavailable {
		t.Fatal("starting lost its code")
	}
	ready := newKBService(t, newFakeHub())
	rec := httptest.NewRecorder()
	serveHTTP(ready, rec, httptest.NewRequest("GET", "/api/v1/kb/projects", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty: %d %s", rec.Code, rec.Body)
	}
}

func TestKBRPCBodyStateBeforePaging(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	for _, it := range []*kb.Item{{Kind: kb.KindDoc, ID: "one", BodyState: "pending_sync"}, {Kind: kb.KindDoc, ID: "two", Title: "Two", BodyState: "truncated"}, {Kind: kb.KindDoc, ID: "three", Title: "Three", Content: "body"}} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	if len(e.List(kb.KindDoc, "")) != 2 || len(e.List(kb.KindDoc, "", true)) != 3 {
		t.Fatal("untitled visibility")
	}
	out, ok, err := s.Request(context.Background(), assistantwire.MethodKBList, json.RawMessage(`{"kind":"docs","include_untitled":true,"body_state":["pending_sync","truncated"],"limit":1}`))
	if !ok || err != nil {
		t.Fatal(err)
	}
	page := out.(assistantwire.KBListResult)
	if page.Total != 2 || len(page.Items) != 1 || page.NextOffset == nil || *page.NextOffset != 1 || page.Items[0].BodyState == "" || page.Items[0].BodyState == "complete" {
		t.Fatal(page)
	}
}

func TestKBRPCBodyValidation(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	ctx := context.Background()
	bad := func(err error) {
		t.Helper()
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != bus.CodeInvalidParams {
			t.Fatalf("expected invalid params, got %v", err)
		}
	}
	for _, input := range []string{`{"body_state":"FULL"}`, `{"body_bytes":-5}`, `{"body_state":"complete","content":""}`} {
		var p assistantwire.KBItemsPutParams
		if err := json.Unmarshal([]byte(`{"items":[`+input+`]}`), &p); err != nil {
			t.Fatal(err)
		}
		_, err := s.PutItems(ctx, p)
		bad(err)
	}
	_, _, err := s.Request(ctx, assistantwire.MethodKBList, json.RawMessage(`{"kind":"docs","body_state":["invalid"]}`))
	bad(err)
	if _, _, err := s.Request(ctx, assistantwire.MethodKBList, json.RawMessage(`{"kind":"docs","body_state":[""]}`)); err != nil {
		t.Fatal(err)
	}
}
