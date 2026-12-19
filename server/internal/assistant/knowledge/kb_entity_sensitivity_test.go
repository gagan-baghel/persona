package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestKBAllEntityKindsSensitivityGatingRPCAndHTTP(t *testing.T) {
	plainGrant := &countingGrant{}
	f := newFakeHub()
	f.grants = map[string]DocGrant{
		"owner-ext":   docGrant{owner: true},
		"finance-ext": docGrant{categories: []string{"finance"}},
		"plain-ext":   plainGrant,
	}
	s := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
	ctx := context.Background()
	e, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	// Seed sensitive entities across every non-doc kind + a 3-step multi-category doc.
	if _, err := e.ApplyUser(kb.KindProject, "proj-health", kb.UserUpdate{
		Update:              kb.Update{Log: "SensProjHealthToken blood test", Tags: []string{"work"}},
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatalf("seed proj-health: %v", err)
	}
	// Replace user tags afterwards: add-only SensitiveCategories must remain intact.
	if _, err := e.ApplyUser(kb.KindProject, "proj-health", kb.UserUpdate{
		Update: kb.Update{Tags: []string{"ops"}},
	}); err != nil {
		t.Fatalf("replace proj-health tags: %v", err)
	}
	if _, err := e.ApplyUser(kb.KindProject, "proj-fin", kb.UserUpdate{
		Update:              kb.Update{Log: "SensProjFinToken personal tax"},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatalf("seed proj-fin: %v", err)
	}
	if err := e.Store.PutPerson(&kb.Person{ID: "person-rel", Name: "Jordan", Note: "Initial"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindPerson, "person-rel", kb.UserUpdate{
		Update:              kb.Update{Note: "SensPersonRelToken family conflict"},
		SensitiveCategories: []string{"relationships"},
	}); err != nil {
		t.Fatalf("seed person-rel: %v", err)
	}
	if err := e.Store.PutItem(&kb.Item{Kind: kb.KindMeeting, ID: "meet-health", Title: "Checkup Review", At: now, Seen: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindMeeting, "meet-health", kb.UserUpdate{
		Update:              kb.Update{Note: "SensMeetHealthToken medical summary"},
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatalf("seed meet-health: %v", err)
	}
	if err := e.Store.PutItem(&kb.Item{Kind: kb.KindEvent, ID: "event-fin", Title: "Tax Call", At: now, Seen: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindEvent, "event-fin", kb.UserUpdate{
		Update:              kb.Update{Note: "SensEventFinToken tax filing"},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatalf("seed event-fin: %v", err)
	}
	if err := e.Store.PutChat(&kb.Chat{ID: "chat-emo", Name: "Private Chat", Kind: "dm", Source: "lark", LastAt: now, Created: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindChat, "chat-emo", kb.UserUpdate{
		Update:              kb.Update{Summary: "SensChatEmoToken personal feelings"},
		SensitiveCategories: []string{"emotion"},
	}); err != nil {
		t.Fatalf("seed chat-emo: %v", err)
	}
	create := true
	topicPin := "SensTopicHealthToken private medical therapy"
	if _, err := e.ApplyUser(kb.KindTopic, "topic-health", kb.UserUpdate{
		Update:              kb.Update{Name: "Health Therapy", Pinned: &topicPin},
		Create:              &create,
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatalf("seed topic-health: %v", err)
	}
	recID := "55555555-5555-4555-8555-555555555555"
	recParams := `{"id":"` + recID + `","title":"Tax Call","started_at":"` + now.Format(time.RFC3339) + `","minutes":{"markdown":"# Tax Call\n\n- SensRecFinToken personal tax call","points":[{"text":"SensRecFinToken personal tax call","at":0}]}}`
	recEnv, _ := json.Marshal(assistantwire.KBExtensionUpdate{Extension: "owner-ext", Params: json.RawMessage(recParams)})
	if _, ok, err := s.Request(ctx, assistantwire.MethodKBExtensionPutRecording, recEnv); !ok || err != nil {
		t.Fatalf("seed rec-fin: ok=%v err=%v", ok, err)
	}
	recPin := "SensRecFinToken tax summary"
	if _, err := e.ApplyUser(kb.KindRecording, recID, kb.UserUpdate{
		Update:              kb.Update{Pinned: &recPin},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatalf("mark rec-fin: %v", err)
	}
	// Three-step monotonic doc: health -> finance -> finance again must keep Category="" (owner-only, denied to finance-ext).
	if _, err := e.PutUserDoc(kb.DocWrite{ID: "doc-multi", Title: "Multi Doc", Body: "SensDocMultiToken base"}, now); err != nil {
		t.Fatal(err)
	}
	for _, cat := range []string{"health", "finance", "finance"} {
		if _, err := e.ApplyUser(kb.KindDoc, "doc-multi", kb.UserUpdate{
			Update:              kb.Update{Note: "Updated " + cat},
			SensitiveCategories: []string{cat},
		}); err != nil {
			t.Fatalf("doc-multi step %s: %v", cat, err)
		}
	}

	callRPC := func(ext, method, raw string) (any, error) {
		c := ctx
		if ext != "" {
			c = assistantwire.WithEntriesReader(c, ext)
		}
		out, ok, err := s.Request(c, method, json.RawMessage(raw))
		if !ok {
			t.Fatalf("%s not handled", method)
		}
		return out, err
	}
	rpcNotFound := func(err error) bool {
		var re *rpc.Error
		return errors.As(err, &re) && re.Code == "not_found"
	}
	httpGet := func(ext, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if ext != "" {
			req.Header.Set(assistantwire.RoleHeader, roleExtension)
			req.Header.Set(assistantwire.ExtensionHeader, ext)
		}
		rec := httptest.NewRecorder()
		serveHTTP(s, rec, req)
		return rec
	}

	// 1. plain-ext (no grants) sees NONE of the sensitive entities across kb.get, kb.list, kb.recent, kb.search, or HTTP.
	for _, target := range []struct{ kind, id, token string }{
		{kb.KindProject, "proj-health", "SensProjHealthToken"},
		{kb.KindProject, "proj-fin", "SensProjFinToken"},
		{kb.KindPerson, "person-rel", "SensPersonRelToken"},
		{kb.KindMeeting, "meet-health", "SensMeetHealthToken"},
		{kb.KindEvent, "event-fin", "SensEventFinToken"},
		{kb.KindChat, "chat-emo", "SensChatEmoToken"},
		{kb.KindTopic, "topic-health", "SensTopicHealthToken"},
		{kb.KindRecording, recID, "SensRecFinToken"},
		{kb.KindDoc, "doc-multi", "SensDocMultiToken"},
	} {
		if _, err := callRPC("plain-ext", assistantwire.MethodKBGet, `{"kind":"`+target.kind+`","id":"`+target.id+`"}`); !rpcNotFound(err) {
			t.Fatalf("plain-ext kb.get %s/%s = %v, want not found", target.kind, target.id, err)
		}
		out, err := callRPC("plain-ext", assistantwire.MethodKBList, `{"kind":"`+target.kind+`"}`)
		if err != nil {
			t.Fatalf("plain-ext kb.list %s: %v", target.kind, err)
		}
		if len(out.(assistantwire.KBListResult).Items) != 0 {
			t.Fatalf("plain-ext kb.list %s leaked: %+v", target.kind, out)
		}
		listed := e.List(target.kind, "")
		var row *kb.Entry
		for i := range listed {
			if listed[i].ID == target.id {
				row = &listed[i]
			}
		}
		if row == nil && target.kind == kb.KindTopic {
			continue // a topic without points is intentionally absent from List
		}
		if row == nil || !row.Sensitive {
			t.Fatalf("real List %s/%s did not carry sensitivity: %+v", target.kind, target.id, row)
		}
		for _, tc := range []struct {
			name string
			h    *grantHider
			want int
		}{
			{name: "no grant", h: &grantHider{}, want: 0},
			{name: "matching category", h: &grantHider{grant: docGrant{categories: []string{row.Category}}}, want: map[bool]int{true: 1, false: 0}[row.Category != ""]},
			{name: "owner", h: &grantHider{grant: docGrant{owner: true}}, want: 1},
		} {
			visible := kb.FilterVisibleSensitive([]kb.Entry{*row}, tc.h.entryHidden)
			if len(visible) != tc.want {
				t.Fatalf("%s %s/%s visible=%d want %d (category %q)", tc.name, target.kind, target.id, len(visible), tc.want, row.Category)
			}
			if tc.h.memo.Len() != 0 {
				t.Fatalf("%s reread linked entities for %s/%s", tc.name, target.kind, target.id)
			}
		}
		srch, err := callRPC("plain-ext", assistantwire.MethodKBSearch, `{"query":"`+target.token+`"}`)
		if err != nil {
			t.Fatalf("plain-ext kb.search %s: %v", target.token, err)
		}
		if len(srch.(assistantwire.KBSearchResult).Hits) != 0 {
			t.Fatalf("plain-ext kb.search leaked %s: %+v", target.token, srch)
		}
		if rec := httpGet("plain-ext", "/api/v1/kb/"+target.kind+"/"+target.id); rec.Code != http.StatusNotFound {
			t.Fatalf("plain-ext HTTP GET %s/%s = %d, want 404", target.kind, target.id, rec.Code)
		}
		if rec := httpGet("plain-ext", "/api/v1/kb-search?results=1&q="+target.token); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), target.id) {
			t.Fatalf("plain-ext HTTP kb-search leaked %s: %d %s", target.id, rec.Code, rec.Body.String())
		}
	}
	plainGrant.hides = 0
	if rec := httpGet("plain-ext", "/api/v1/kb/docs"); rec.Code != http.StatusOK {
		t.Fatalf("plain-ext HTTP docs list = %d, want 200", rec.Code)
	}
	if plainGrant.hides != 1 {
		t.Fatalf("HTTP docs list grant decisions = %d, want 1 (one pass over the sensitive row)", plainGrant.hides)
	}
	recentOut, err := callRPC("plain-ext", assistantwire.MethodKBRecent, `{"since":"`+now.Add(-time.Hour).Format(time.RFC3339)+`"}`)
	if err != nil || len(recentOut.(assistantwire.KBRecentResult).Items) != 0 {
		t.Fatalf("plain-ext kb.recent leaked: err=%v out=%+v", err, recentOut)
	}
	if _, err := callRPC("plain-ext", assistantwire.MethodKBDay, `{"id":"chat-emo","day":"`+now.Format("2006-01-02")+`"}`); !rpcNotFound(err) {
		t.Fatalf("plain-ext kb.day sensitive chat = %v, want not found", err)
	}
	env, _ := json.Marshal(assistantwire.KBExtensionUpdate{Extension: "plain-ext", Params: json.RawMessage(`{"kind":"projects","id":"proj-health","note":"overwrite"}`)})
	if _, err := callRPC("plain-ext", assistantwire.MethodKBExtensionUpdate, string(env)); !rpcNotFound(err) {
		t.Fatalf("plain-ext kb.extension_update sensitive project = %v, want not found", err)
	}

	// 2. finance-ext CAN read single-category finance entities (proj-fin, event-fin), CANNOT read health/relationships/emotion
	// entities, and CANNOT read the 3-step multi-category doc (doc-multi stayed Category="" fail-closed!).
	if _, err := callRPC("finance-ext", assistantwire.MethodKBGet, `{"kind":"projects","id":"proj-fin"}`); err != nil {
		t.Fatalf("finance-ext kb.get proj-fin: %v", err)
	}
	if _, err := callRPC("finance-ext", assistantwire.MethodKBGet, `{"kind":"events","id":"event-fin"}`); err != nil {
		t.Fatalf("finance-ext kb.get event-fin: %v", err)
	}
	if _, err := callRPC("finance-ext", assistantwire.MethodKBGet, `{"kind":"recordings","id":"`+recID+`"}`); err != nil {
		t.Fatalf("finance-ext kb.get rec-fin: %v", err)
	}
	for _, denied := range []struct{ kind, id string }{
		{kb.KindProject, "proj-health"},
		{kb.KindPerson, "person-rel"},
		{kb.KindMeeting, "meet-health"},
		{kb.KindChat, "chat-emo"},
		{kb.KindTopic, "topic-health"},
		{kb.KindDoc, "doc-multi"},
	} {
		if _, err := callRPC("finance-ext", assistantwire.MethodKBGet, `{"kind":"`+denied.kind+`","id":"`+denied.id+`"}`); !rpcNotFound(err) {
			t.Fatalf("finance-ext kb.get %s/%s = %v, want not found", denied.kind, denied.id, err)
		}
	}
	// Tag filter "finance" does NOT index SensitiveCategories even for owner-ext.
	ownerTagged, err := callRPC("owner-ext", assistantwire.MethodKBList, `{"kind":"projects","tag":"finance"}`)
	if err != nil || len(ownerTagged.(assistantwire.KBListResult).Items) != 0 {
		t.Fatalf("kb.list tag=finance unexpectedly listed sensitive project: err=%v out=%+v", err, ownerTagged)
	}

	// 3. owner-ext CAN read every sensitive entity including topics, recordings, and 3-step multi-category doc-multi.
	for _, target := range []struct{ kind, id string }{
		{kb.KindProject, "proj-health"},
		{kb.KindPerson, "person-rel"},
		{kb.KindMeeting, "meet-health"},
		{kb.KindChat, "chat-emo"},
		{kb.KindTopic, "topic-health"},
		{kb.KindRecording, recID},
		{kb.KindDoc, "doc-multi"},
	} {
		if _, err := callRPC("owner-ext", assistantwire.MethodKBGet, `{"kind":"`+target.kind+`","id":"`+target.id+`"}`); err != nil {
			t.Fatalf("owner-ext kb.get %s/%s: %v", target.kind, target.id, err)
		}
	}
}

func TestKBGetFiltersSensitiveLinksRemovedAndTree(t *testing.T) {
	f := newFakeHub()
	f.grants = map[string]DocGrant{
		"owner-ext":   docGrant{owner: true},
		"finance-ext": docGrant{categories: []string{"finance"}},
		"plain-ext":   docGrant{},
	}
	s := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
	ctx := context.Background()
	e, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	// Seed linked and excluded entities: one public person + sensitive people, chats, docs, and a sensitive child project.
	for _, p := range []*kb.Person{
		{ID: "person-pub", Name: "Public Member", Note: "Engineering lead"},
		{ID: "person-rel", Name: "Sensitive Rel Person", Note: "Private family dispute"},
		{ID: "person-excl", Name: "Excluded Health Person", Note: "Private doctor"},
	} {
		if err := e.Store.PutPerson(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.ApplyUser(kb.KindPerson, "person-rel", kb.UserUpdate{
		Update:              kb.Update{Note: "Private family dispute"},
		SensitiveCategories: []string{"relationships"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindPerson, "person-excl", kb.UserUpdate{
		Update:              kb.Update{Note: "Private doctor"},
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutChat(&kb.Chat{ID: "chat-emo", Name: "Sensitive Emo Chat", Kind: "dm", Source: "lark", LastAt: now, Created: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindChat, "chat-emo", kb.UserUpdate{
		Update:              kb.Update{Summary: "Personal stress notes"},
		SensitiveCategories: []string{"emotion"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindProject, "proj-public", kb.UserUpdate{
		Update: kb.Update{
			Log:    "Public release tracker",
			People: []string{"person-pub", "person-rel", "person-excl"},
			Chats:  []string{"chat-emo"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PutUserDoc(kb.DocWrite{ID: "doc-fin", Title: "Tax Worksheet", Body: "Personal tax", Category: "finance", Projects: []string{"proj-public"}}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PutUserDoc(kb.DocWrite{ID: "doc-health", Title: "Lab Report", Body: "Blood test", Category: "health", Projects: []string{"proj-public"}}, now); err != nil {
		t.Fatal(err)
	}
	// Link docs onto proj-public's Items list as well.
	pr, _ := e.Store.Project("proj-public")
	pr.Items = []string{"docs/doc-fin", "docs/doc-health"}
	if err := e.Store.PutProject(pr); err != nil {
		t.Fatal(err)
	}
	// Remove person-excl from proj-public so it lands in Excluded -> Detail.Removed.
	lockLists := false
	if _, err := e.ApplyUser(kb.KindProject, "proj-public", kb.UserUpdate{
		Update:    kb.Update{RemovePeople: []string{"person-excl"}},
		LockLists: &lockLists,
	}); err != nil {
		t.Fatal(err)
	}
	// Add a sensitive child project under proj-public so HTTP tree.children can be verified too.
	parent := "proj-public"
	if _, err := e.ApplyUser(kb.KindProject, "proj-child-health", kb.UserUpdate{
		Update:              kb.Update{Log: "Child health log"},
		Parent:              &parent,
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatal(err)
	}

	// Verify e.Get itself sets Sensitive/Category on linked person and chat entries.
	rawDetail, err := e.Get(kb.KindProject, "proj-public", 2000)
	if err != nil {
		t.Fatal(err)
	}
	seenRel, seenChat, seenRemoved := false, false, false
	for _, l := range rawDetail.Links {
		if l.Kind == kb.KindPerson && l.ID == "person-rel" {
			seenRel = l.Sensitive && l.Category == "relationships"
		}
		if l.Kind == kb.KindChat && l.ID == "chat-emo" {
			seenChat = l.Sensitive && l.Category == "emotion"
		}
	}
	for _, r := range rawDetail.Removed {
		if r.Kind == kb.KindPerson && r.ID == "person-excl" {
			seenRemoved = r.Sensitive && r.Category == "health"
		}
	}
	if !seenRel || !seenChat || !seenRemoved {
		t.Fatalf("raw Detail entries missing sensitivity metadata: rel=%v chat=%v removed=%v links=%+v removedList=%+v",
			seenRel, seenChat, seenRemoved, rawDetail.Links, rawDetail.Removed)
	}

	callGet := func(ext string) *kb.Detail {
		out, ok, err := s.Request(assistantwire.WithEntriesReader(ctx, ext), assistantwire.MethodKBGet, json.RawMessage(`{"kind":"projects","id":"proj-public"}`))
		if !ok || err != nil {
			t.Fatalf("%s kb.get proj-public: ok=%v err=%v", ext, ok, err)
		}
		return out.(assistantwire.KBGetResult).Detail
	}
	idsOf := func(entries []kb.Entry) map[string]bool {
		m := map[string]bool{}
		for _, en := range entries {
			m[en.Kind+"/"+en.ID] = true
		}
		return m
	}

	// 1. plain-ext RPC kb.get sees only person-pub; all sensitive Links and Removed are filtered out.
	plain := callGet("plain-ext")
	plainLinks, plainRemoved := idsOf(plain.Links), idsOf(plain.Removed)
	if !plainLinks["people/person-pub"] || plainLinks["people/person-rel"] || plainLinks["chats/chat-emo"] || plainLinks["docs/doc-fin"] || plainLinks["docs/doc-health"] {
		t.Fatalf("plain-ext RPC Links leaked sensitive entities: %+v", plain.Links)
	}
	if len(plainRemoved) != 0 {
		t.Fatalf("plain-ext RPC Removed leaked sensitive entities: %+v", plain.Removed)
	}

	// 2. finance-ext RPC kb.get sees person-pub + doc-fin, but NOT relationships/emotion/health entities.
	fin := callGet("finance-ext")
	finLinks := idsOf(fin.Links)
	if !finLinks["people/person-pub"] || !finLinks["docs/doc-fin"] || finLinks["people/person-rel"] || finLinks["chats/chat-emo"] || finLinks["docs/doc-health"] {
		t.Fatalf("finance-ext RPC Links mismatch: %+v", fin.Links)
	}
	if len(fin.Removed) != 0 {
		t.Fatalf("finance-ext RPC Removed leaked health entity: %+v", fin.Removed)
	}

	// 3. owner-ext RPC kb.get sees every linked and removed entity.
	owner := callGet("owner-ext")
	ownerLinks, ownerRemoved := idsOf(owner.Links), idsOf(owner.Removed)
	for _, want := range []string{"people/person-pub", "people/person-rel", "chats/chat-emo", "docs/doc-fin", "docs/doc-health"} {
		if !ownerLinks[want] {
			t.Fatalf("owner-ext RPC Links missing %s: %+v", want, owner.Links)
		}
	}
	if !ownerRemoved["people/person-excl"] {
		t.Fatalf("owner-ext RPC Removed missing people/person-excl: %+v", owner.Removed)
	}

	// 4. HTTP GET /api/v1/kb/projects/proj-public filters Links, Removed, and tree.children for plain-ext,
	// while keeping them for owner-ext.
	httpDetail := func(ext string) (kb.Detail, kb.ProjectTree) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/projects/proj-public", nil)
		if ext != "" {
			req.Header.Set(assistantwire.RoleHeader, roleExtension)
			req.Header.Set(assistantwire.ExtensionHeader, ext)
		}
		rec := httptest.NewRecorder()
		serveHTTP(s, rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s HTTP GET proj-public = %d %s", ext, rec.Code, rec.Body.String())
		}
		var payload struct {
			Detail kb.Detail      `json:"detail"`
			Tree   kb.ProjectTree `json:"tree"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		return payload.Detail, payload.Tree
	}
	plainHTTP, plainTree := httpDetail("plain-ext")
	if idsOf(plainHTTP.Links)["people/person-rel"] || idsOf(plainHTTP.Links)["chats/chat-emo"] || idsOf(plainHTTP.Links)["docs/doc-fin"] || len(plainHTTP.Removed) != 0 || len(plainTree.Children) != 0 {
		t.Fatalf("plain-ext HTTP leaked sensitive links/removed/tree: links=%+v removed=%+v tree=%+v", plainHTTP.Links, plainHTTP.Removed, plainTree)
	}
	ownerHTTP, ownerTree := httpDetail("owner-ext")
	if !idsOf(ownerHTTP.Links)["people/person-rel"] || !idsOf(ownerHTTP.Removed)["people/person-excl"] || len(ownerTree.Children) != 1 {
		t.Fatalf("owner-ext HTTP missing expected data: links=%+v removed=%+v tree=%+v", ownerHTTP.Links, ownerHTTP.Removed, ownerTree)
	}
}

func TestKBProjectTreeOutwardRenderMetaSourcesAndChatContextGating(t *testing.T) {
	f := newFakeHub()
	f.grants = map[string]DocGrant{
		"owner-ext": docGrant{owner: true},
		"plain-ext": docGrant{},
	}
	s := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
	ctx := context.Background()
	e, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	// Hierarchy: proj-sens-parent (health) -> proj-pub-child (public) -> proj-sens-grandchild (health).
	if _, err := e.ApplyUser(kb.KindProject, "proj-sens-parent", kb.UserUpdate{
		Update:              kb.Update{Log: "Private health parent"},
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutSummary(kb.KindProject, "proj-sens-parent", "SensitiveHealthParentSummary"); err != nil {
		t.Fatal(err)
	}
	sensParent := "proj-sens-parent"
	if _, err := e.ApplyUser(kb.KindProject, "proj-pub-child", kb.UserUpdate{
		Update: kb.Update{Log: "Public child release"},
		Parent: &sensParent,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutSummary(kb.KindProject, "proj-pub-child", "PublicChildSummary"); err != nil {
		t.Fatal(err)
	}
	pubChild := "proj-pub-child"
	if _, err := e.ApplyUser(kb.KindProject, "proj-sens-grandchild", kb.UserUpdate{
		Update:              kb.Update{Log: "Private health grandchild"},
		Parent:              &pubChild,
		SensitiveCategories: []string{"health"},
	}); err != nil {
		t.Fatal(err)
	}

	// Attach a sensitive chat with a SourceURL and a sensitive doc onto proj-pub-child to verify Sources & Meta scrubbing,
	// and attach both proj-sens-parent & proj-pub-child onto a public chat to verify GET /api/v1/kb/chats/{id}/context.
	if err := e.Store.PutChat(&kb.Chat{
		ID: "chat-sens-src", Name: "Private PR Chat", Kind: "pr", Source: "github",
		SourceURL: "https://github.com/example/private/pull/42", State: "open", LastAt: now, Created: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindChat, "chat-sens-src", kb.UserUpdate{
		Update:              kb.Update{Summary: "Sensitive PR notes"},
		SensitiveCategories: []string{"finance"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutChat(&kb.Chat{
		ID: "chat-pub", Name: "Public Engineering Chat", Kind: "group", Source: "lark",
		Projects: []string{"proj-sens-parent", "proj-pub-child"}, LastAt: now, Created: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutSummary(kb.KindChat, "chat-pub", "PublicChatSummary"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(kb.KindProject, "proj-pub-child", kb.UserUpdate{
		Update:     kb.Update{Chats: []string{"chat-sens-src", "chat-pub"}},
		SourceURLs: []string{"https://github.com/example/public/pull/1"},
	}); err != nil {
		t.Fatal(err)
	}

	doHTTP := func(ext, method, path, body string) *httptest.ResponseRecorder {
		var rdr *strings.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		} else {
			rdr = strings.NewReader("")
		}
		req := httptest.NewRequest(method, path, rdr)
		if ext != "" {
			req.Header.Set(assistantwire.RoleHeader, roleExtension)
			req.Header.Set(assistantwire.ExtensionHeader, ext)
		}
		rec := httptest.NewRecorder()
		serveHTTP(s, rec, req)
		return rec
	}

	// 1. N1-1: HTTP GET /api/v1/kb/projects/proj-pub-child filters Parent, Ancestors, Children, Depth, Sources, and Meta.
	getRec := doHTTP("plain-ext", http.MethodGet, "/api/v1/kb/projects/proj-pub-child", "")
	if getRec.Code != http.StatusOK {
		t.Fatalf("plain-ext GET proj-pub-child = %d %s", getRec.Code, getRec.Body.String())
	}
	var getPayload struct {
		Detail kb.Detail      `json:"detail"`
		Tree   kb.ProjectTree `json:"tree"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &getPayload); err != nil {
		t.Fatal(err)
	}
	if getPayload.Tree.Parent != nil || len(getPayload.Tree.Ancestors) != 0 || len(getPayload.Tree.Children) != 0 || getPayload.Tree.Depth != 1 {
		t.Fatalf("plain-ext GET tree leaked sensitive relatives: %+v", getPayload.Tree)
	}
	for _, secret := range []string{"proj-sens-parent", "proj-sens-grandchild", "chat-sens-src", "private/pull/42"} {
		if strings.Contains(getRec.Body.String(), secret) {
			t.Fatalf("plain-ext GET proj-pub-child leaked %q: %s", secret, getRec.Body.String())
		}
	}
	if !strings.Contains(getRec.Body.String(), "public/pull/1") || !strings.Contains(getRec.Body.String(), "chat-pub") {
		t.Fatalf("plain-ext GET proj-pub-child dropped public source/chat: %s", getRec.Body.String())
	}

	// Also verify GET /api/v1/kb/projects clears hidden Parent slug on proj-pub-child for plain-ext.
	listRec := doHTTP("plain-ext", http.MethodGet, "/api/v1/kb/projects", "")
	if listRec.Code != http.StatusOK || strings.Contains(listRec.Body.String(), "proj-sens-parent") {
		t.Fatalf("plain-ext GET /api/v1/kb/projects leaked sensitive parent: %d %s", listRec.Code, listRec.Body.String())
	}

	// 2. N1-1: HTTP PUT /api/v1/kb/projects/proj-pub-child (milestone update) filters returned tree for plain-ext.
	putRec := doHTTP("plain-ext", http.MethodPut, "/api/v1/kb/projects/proj-pub-child", `{"milestone":{"title":"Ship v1"}}`)
	if putRec.Code != http.StatusOK {
		t.Fatalf("plain-ext PUT proj-pub-child = %d %s", putRec.Code, putRec.Body.String())
	}
	var putPayload struct {
		Tree kb.ProjectTree `json:"tree"`
	}
	if err := json.Unmarshal(putRec.Body.Bytes(), &putPayload); err != nil {
		t.Fatal(err)
	}
	if putPayload.Tree.Parent != nil || len(putPayload.Tree.Ancestors) != 0 || len(putPayload.Tree.Children) != 0 || putPayload.Tree.Depth != 1 {
		t.Fatalf("plain-ext PUT tree leaked sensitive relatives: %+v", putPayload.Tree)
	}
	for _, secret := range []string{"proj-sens-parent", "proj-sens-grandchild"} {
		if strings.Contains(putRec.Body.String(), secret) {
			t.Fatalf("plain-ext PUT proj-pub-child leaked %q: %s", secret, putRec.Body.String())
		}
	}
	// owner-ext still sees the full tree on GET.
	ownerGet := doHTTP("owner-ext", http.MethodGet, "/api/v1/kb/projects/proj-pub-child", "")
	var ownerPayload struct {
		Tree kb.ProjectTree `json:"tree"`
	}
	if err := json.Unmarshal(ownerGet.Body.Bytes(), &ownerPayload); err != nil {
		t.Fatal(err)
	}
	if ownerPayload.Tree.Parent == nil || ownerPayload.Tree.Parent.ID != "proj-sens-parent" || ownerPayload.Tree.Depth != 2 || len(ownerPayload.Tree.Children) != 1 {
		t.Fatalf("owner-ext GET tree missing expected hierarchy: %+v", ownerPayload.Tree)
	}

	// 3. N1-2: RenderKBGetTool with outward=true filters ProjectTree, Meta, and Sources across all, meta, and compact modes.
	for _, section := range []string{"all", "meta", "compact"} {
		rendered, err := RenderKBGetTool(e, kb.KindProject, "proj-pub-child", section, "", "", nil, 0, 0, 0, true, nil, time.UTC, i18n.En, nil, nil, nil)
		if err != nil {
			t.Fatalf("outward RenderKBGetTool(%s): %v", section, err)
		}
		for _, secret := range []string{"proj-sens-parent", "proj-sens-grandchild", "chat-sens-src", "private/pull/42"} {
			if strings.Contains(rendered, secret) {
				t.Fatalf("outward RenderKBGetTool(%s) leaked %q:\n%s", section, secret, rendered)
			}
		}
		if !strings.Contains(rendered, "Ship v1") {
			t.Fatalf("outward RenderKBGetTool(%s) missing visible milestone:\n%s", section, rendered)
		}
	}
	// Private RenderKBGetTool (outward=false) still includes the full tree.
	privRendered, err := RenderKBGetTool(e, kb.KindProject, "proj-pub-child", "all", "", "", nil, 0, 0, 0, false, nil, time.UTC, i18n.En, nil, nil, nil)
	if err != nil || !strings.Contains(privRendered, "proj-sens-parent") || !strings.Contains(privRendered, "proj-sens-grandchild") {
		t.Fatalf("private RenderKBGetTool missing expected tree: err=%v out=%s", err, privRendered)
	}

	// 4. N1-3: GET /api/v1/kb/chats/chat-pub/context omits sensitive projects for plain-ext, keeps them for owner-ext.
	ctxPlain := doHTTP("plain-ext", http.MethodGet, "/api/v1/kb/chats/chat-pub/context", "")
	if ctxPlain.Code != http.StatusOK {
		t.Fatalf("plain-ext GET chat context = %d %s", ctxPlain.Code, ctxPlain.Body.String())
	}
	if strings.Contains(ctxPlain.Body.String(), "proj-sens-parent") || strings.Contains(ctxPlain.Body.String(), "SensitiveHealthParentSummary") {
		t.Fatalf("plain-ext GET chat context leaked sensitive project: %s", ctxPlain.Body.String())
	}
	if !strings.Contains(ctxPlain.Body.String(), "PublicChildSummary") {
		t.Fatalf("plain-ext GET chat context missing public project: %s", ctxPlain.Body.String())
	}
	ctxOwner := doHTTP("owner-ext", http.MethodGet, "/api/v1/kb/chats/chat-pub/context", "")
	if ctxOwner.Code != http.StatusOK || !strings.Contains(ctxOwner.Body.String(), "SensitiveHealthParentSummary") || !strings.Contains(ctxOwner.Body.String(), "PublicChildSummary") {
		t.Fatalf("owner-ext GET chat context missing expected projects: %d %s", ctxOwner.Code, ctxOwner.Body.String())
	}
}
