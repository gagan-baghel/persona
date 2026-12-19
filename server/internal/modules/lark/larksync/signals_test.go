package larksync

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/larksyncwire"
)

func searchUnitWithMeta(entity, token, docTypes, url, ownerID string, edited time.Time) map[string]any {
	meta := map[string]any{
		"token":       token,
		"doc_types":   docTypes,
		"url":         url,
		"update_time": secs(edited),
	}
	if ownerID != "" {
		meta["owner_id"] = ownerID
	}
	return map[string]any{
		"entity_type":       entity,
		"title_highlighted": "<h>" + token + "</h>",
		"result_meta":       meta,
	}
}

// Each discovery path maps to the expected native kbwire.Item.Signals, and meetings (minutes) carry no document
// signals.
func TestDocSignalsByDiscoverySource(t *testing.T) {
	clk := &fakeClock{t: testNow}
	f := newFakeOpen(t, clk)
	edited := testNow.Add(-10 * time.Minute)
	otherOwner := "ou_other"

	f.handle("/open-apis/drive/v1/files", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("folder_token") {
		case "":
			writeData(w, map[string]any{"files": []any{
				map[string]any{"token": "doxDrive", "name": "Drive Doc", "type": "docx", "url": "https://tenant.feishu.cn/docx/doxDrive", "modified_time": secs(edited)},
			}})
		case "fldShared":
			writeData(w, map[string]any{"files": []any{
				map[string]any{"token": "doxFldOther", "name": "Folder Other", "type": "docx", "url": "https://tenant.feishu.cn/docx/doxFldOther", "owner_id": otherOwner, "modified_time": secs(edited)},
				map[string]any{"token": "doxFldMine", "name": "Folder Mine", "type": "docx", "url": "https://tenant.feishu.cn/docx/doxFldMine", "owner_id": testOwner, "modified_time": secs(edited)},
			}})
		default:
			writeData(w, map[string]any{"files": []any{}})
		}
	})
	f.data("/open-apis/wiki/v2/spaces", map[string]any{"items": []any{
		map[string]any{"space_id": "spPersonal", "space_type": "my_library"},
	}})
	f.data("/open-apis/wiki/v2/spaces/spPersonal/nodes", map[string]any{"items": []any{
		map[string]any{"node_token": "wikPersonal", "obj_token": "doxWiki", "obj_type": "docx", "title": "Personal Wiki", "obj_edit_time": secs(edited)},
	}})
	f.handle("/open-apis/wiki/v2/spaces/get_node", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("token") {
		case "wikViewed":
			writeData(w, map[string]any{"node": map[string]any{
				"node_token": "wikViewed", "obj_token": "doxWikiViewed", "obj_type": "docx",
				"title": "Team Wiki Viewed", "owner": otherOwner, "obj_edit_time": secs(edited),
			}})
		case "wikOwned":
			writeData(w, map[string]any{"node": map[string]any{
				"node_token": "wikOwned", "obj_token": "doxWikiOwned", "obj_type": "docx",
				"title": "Team Wiki Owned", "owner": testOwner, "obj_edit_time": secs(edited),
			}})
		default:
			t.Errorf("unexpected get_node token %q", r.URL.Query().Get("token"))
			writeData(w, map[string]any{})
		}
	})
	w0Start := testNow.Add(-docSearchWindow).Unix()
	f.handle(docSearchPath, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		ws, _, mode := docSearchRange(t, body)
		if ws != w0Start {
			writeData(w, map[string]any{"res_units": []any{}})
			return
		}
		if mode == "creator" {
			writeData(w, map[string]any{"res_units": []any{
				searchUnitWithMeta("DOC", "doxCreated", "DOCX", "https://tenant.feishu.cn/docx/doxCreated", testOwner, edited),
			}})
			return
		}
		writeData(w, map[string]any{"res_units": []any{
			searchUnitWithMeta("DOC", "doxViewed", "DOCX", "https://tenant.feishu.cn/docx/doxViewed", otherOwner, edited),
			searchUnitWithMeta("DOC", "doxOwnedOpen", "DOCX", "https://tenant.feishu.cn/docx/doxOwnedOpen", testOwner, edited),
			searchUnitWithMeta("WIKI", "wikViewed", "", "https://tenant.feishu.cn/wiki/wikViewed", otherOwner, edited),
			searchUnitWithMeta("WIKI", "wikOwned", "", "https://tenant.feishu.cn/wiki/wikOwned", "", edited),
			searchUnitWithMeta("DOC", "fldShared", "FOLDER", "", otherOwner, edited),
		}})
	})
	f.handle("/open-apis/drive/v1/metas/batch_query", func(w http.ResponseWriter, r *http.Request) {
		writeData(w, map[string]any{"metas": []any{
			map[string]any{"doc_token": "doxLinkedOther", "doc_type": "docx", "title": "Linked Other", "owner_id": otherOwner, "latest_modify_time": secs(edited), "url": "https://tenant.feishu.cn/docx/doxLinkedOther"},
			map[string]any{"doc_token": "doxLinkedMine", "doc_type": "docx", "title": "Linked Mine", "owner_id": testOwner, "latest_modify_time": secs(edited), "url": "https://tenant.feishu.cn/docx/doxLinkedMine"},
		}})
	})
	f.handle(minuteSearchPath, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Filter map[string]any `json:"filter"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		ct, _ := body.Filter["create_time"].(map[string]any)
		if ct["start_time"] == testNow.Add(-minuteSearchWindow).UTC().Format(time.RFC3339) && body.Filter["owner_ids"] == nil && body.Filter["participant_ids"] == nil {
			writeData(w, map[string]any{"items": []any{
				map[string]any{"token": "obcnM1", "meta_data": map[string]any{"app_link": "https://tenant.feishu.cn/minutes/obcnM1"}},
			}})
			return
		}
		writeData(w, map[string]any{"items": []any{}})
	})
	f.data("/open-apis/minutes/v1/minutes/obcnM1", map[string]any{"minute": map[string]any{
		"title": "Weekly Sync", "create_time": strconv.FormatInt(edited.UnixMilli(), 10), "url": "https://tenant.feishu.cn/minutes/obcnM1",
	}})
	f.handle("/open-apis/minutes/v1/minutes/obcnM1/transcript", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("transcript text"))
	})
	for _, tok := range []string{
		"doxDrive", "doxWiki", "doxCreated", "doxViewed", "doxOwnedOpen",
		"doxWikiViewed", "doxWikiOwned", "doxFldOther", "doxFldMine",
		"doxLinkedOther", "doxLinkedMine",
	} {
		docxDoc(f, tok, 2, "body "+tok)
	}

	s := newTestSyncer(t, clk)
	b := binding(f, "primary~a1", larksyncwire.TierDocs)
	queueRaw, _ := marshalPendingLinksState("", []pendingLink{
		{Token: "doxLinkedOther", ObjType: "docx", URL: "https://tenant.feishu.cn/docx/doxLinkedOther"},
		{Token: "doxLinkedMine", ObjType: "docx", URL: "https://tenant.feishu.cn/docx/doxLinkedMine"},
	})
	res, err := s.Run(t.Context(), b, staticToken("tok"), map[string]string{larksyncwire.PendingLinksCursor: queueRaw}, newMemIndex())
	if err != nil || len(res.Errors) != 0 {
		t.Fatalf("run: err=%v errors=%+v", err, res.Errors)
	}

	want := map[string][]string{
		larksyncwire.KeyDoc + "doxDrive":       {kbwire.SignalAuthored},
		larksyncwire.KeyDoc + "doxWiki":        {kbwire.SignalAuthored},
		larksyncwire.KeyDoc + "doxCreated":     {kbwire.SignalAuthored},
		larksyncwire.KeyDoc + "doxViewed":      {kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxOwnedOpen":   {kbwire.SignalAuthored, kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxWikiViewed":  {kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxWikiOwned":   {kbwire.SignalAuthored, kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxFldOther":    {kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxFldMine":     {kbwire.SignalAuthored, kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxLinkedOther": {kbwire.SignalMentions},
		larksyncwire.KeyDoc + "doxLinkedMine":  {kbwire.SignalMentions, kbwire.SignalAuthored},
		larksyncwire.KeyMinute + "obcnM1":      nil,
	}
	for key, wantSigs := range want {
		d, ok := docByKey(res.Docs, key)
		if !ok {
			t.Errorf("missing %s in res.Docs", key)
			continue
		}
		if !slices.Equal(d.Signals, wantSigs) {
			t.Errorf("%s signals = %v, want %v", key, d.Signals, wantSigs)
		}
	}
}

// Within a single run, a document sighted across multiple stages carries the canonical union of every valid sighting's
// signals; scope-deferred documents preserve their originating signals across runs instead of turning into mentions.
func TestDocSignalsSingleRunMultiPhaseUnionAndScopeDeferral(t *testing.T) {
	clk := &fakeClock{t: testNow}
	f := newFakeOpen(t, clk)
	edited := testNow.Add(-10 * time.Minute)
	otherOwner := "ou_other"

	f.data("/open-apis/drive/v1/files", map[string]any{"files": []any{
		map[string]any{"token": "doxDriveAndOpen", "name": "Drive+Open", "type": "docx", "url": "https://tenant.feishu.cn/docx/doxDriveAndOpen", "modified_time": secs(edited)},
		map[string]any{"token": "doxDriveAndLink", "name": "Drive+Link", "type": "docx", "url": "https://tenant.feishu.cn/docx/doxDriveAndLink", "modified_time": secs(edited)},
	}})
	f.data("/open-apis/wiki/v2/spaces", map[string]any{"items": []any{}})
	w0Start := testNow.Add(-docSearchWindow).Unix()
	allowSheets := false
	f.handle(docSearchPath, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		ws, _, mode := docSearchRange(t, body)
		if ws != w0Start {
			writeData(w, map[string]any{"res_units": []any{}})
			return
		}
		if mode == "creator" {
			writeData(w, map[string]any{"res_units": []any{
				searchUnitWithMeta("DOC", "doxOpenAndCreator", "DOCX", "https://tenant.feishu.cn/docx/doxOpenAndCreator", testOwner, edited),
			}})
			return
		}
		writeData(w, map[string]any{"res_units": []any{
			searchUnitWithMeta("DOC", "doxDriveAndOpen", "DOCX", "https://tenant.feishu.cn/docx/doxDriveAndOpen", otherOwner, edited),
			searchUnitWithMeta("DOC", "doxOpenAndLink", "DOCX", "https://tenant.feishu.cn/docx/doxOpenAndLink", otherOwner, edited),
			searchUnitWithMeta("DOC", "doxOpenAndCreator", "DOCX", "https://tenant.feishu.cn/docx/doxOpenAndCreator", "", edited),
			searchUnitWithMeta("DOC", "shtViewedDeferred", "SHEET", "https://tenant.feishu.cn/sheets/shtViewedDeferred", otherOwner, edited),
		}})
	})
	f.handle("/open-apis/sheets/v3/spreadsheets/shtViewedDeferred/sheets/query", func(w http.ResponseWriter, _ *http.Request) {
		if !allowSheets {
			writeCode(w, http.StatusForbidden, 99991672, "missing scope sheets:spreadsheet:readonly")
			return
		}
		writeData(w, map[string]any{"sheets": []any{map[string]any{"sheet_id": "s1", "title": "S1", "resource_type": "sheet"}}})
	})
	f.data("/open-apis/sheets/v2/spreadsheets/shtViewedDeferred/values/s1!A1:T200", map[string]any{
		"valueRange": map[string]any{"values": [][]any{{"A"}, {"1"}}},
	})
	f.handle("/open-apis/drive/v1/metas/batch_query", func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, map[string]any{"metas": []any{}})
	})
	for _, tok := range []string{"doxDriveAndOpen", "doxDriveAndLink", "doxOpenAndLink", "doxOpenAndCreator"} {
		docxDoc(f, tok, 3, "body "+tok)
	}

	s := newTestSyncer(t, clk)
	b := binding(f, "primary~a1", larksyncwire.TierDocs)
	b.AuthorizedAt = testNow.Add(-time.Hour)
	idx := newMemIndex()
	queueRaw, _ := marshalPendingLinksState(authEpoch(b), []pendingLink{
		{Token: "doxDriveAndLink", ObjType: "docx", URL: "https://tenant.feishu.cn/docx/doxDriveAndLink"},
		{Token: "doxOpenAndLink", ObjType: "docx", URL: "https://tenant.feishu.cn/docx/doxOpenAndLink"},
	})
	res, err := s.Run(t.Context(), b, staticToken("tok"), map[string]string{larksyncwire.PendingLinksCursor: queueRaw}, idx)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string][]string{
		larksyncwire.KeyDoc + "doxDriveAndOpen":   {kbwire.SignalAuthored, kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxDriveAndLink":   {kbwire.SignalMentions, kbwire.SignalAuthored},
		larksyncwire.KeyDoc + "doxOpenAndLink":    {kbwire.SignalMentions, kbwire.SignalViewed},
		larksyncwire.KeyDoc + "doxOpenAndCreator": {kbwire.SignalAuthored, kbwire.SignalViewed},
	}
	for key, wantSigs := range want {
		d, ok := docByKey(res.Docs, key)
		if !ok {
			t.Fatalf("missing %s", key)
		}
		if !slices.Equal(d.Signals, wantSigs) {
			t.Errorf("%s signals = %v, want %v", key, d.Signals, wantSigs)
		}
	}

	// The viewed sheet deferred for missing sheets scope stays tagged as viewed when the scope is later granted,
	// rather than being promoted to mentions just because it waited in links_queue.
	allowSheets = true
	b.AuthorizedAt = testNow.Add(time.Minute)
	clk.advance(2 * time.Minute)
	res2, err := s.Run(t.Context(), b, staticToken("tok"), res.Cursors, idx)
	if err != nil {
		t.Fatal(err)
	}
	sht, ok := docByKey(res2.Docs, larksyncwire.KeyDoc+"shtViewedDeferred")
	if !ok {
		t.Fatalf("expected shtViewedDeferred after scope grant, got %+v", res2.Docs)
	}
	if !slices.Equal(sht.Signals, []string{kbwire.SignalViewed}) {
		t.Errorf("deferred viewed sheet signals = %v, want [viewed]", sht.Signals)
	}
	if entries := sourceEntries(sht.Sources); !slices.Equal(entries, []string{larksyncwire.EntryDocSearch}) {
		t.Errorf("deferred viewed sheet source entries = %v, want [doc_search]", entries)
	}
}

func sourceEntries(refs []larksyncwire.SourceRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Entry)
	}
	return out
}

// Regression test for scope-deferred non-message documents across later revisions:
//  1. A viewed-only sheet discovered via open_time doc_search and deferred for a missing scope keeps EntryDocSearch
//     (not EntryMessage) in the persisted index once recovered, so a later revision still emits [viewed] without a
//     spurious mentions signal, and a subsequent real message link at the same revision promotes it to [mentions].
//  2. An authored sheet discovered via personal Drive and deferred for a missing scope keeps EntryDrive in the index
//     once recovered, so a later open_time revision preserves [authored viewed] without adding mentions.
//  3. A scope-deferred doc_search sheet that is also referenced in a chat message while waiting keeps both entries
//     and preserves [mentions viewed] on later revisions.
func TestDocSignalsScopeDeferredPreservesSignalsAcrossRevisions(t *testing.T) {
	clk := &fakeClock{t: testNow}
	f := newFakeOpen(t, clk)
	otherOwner := "ou_other"
	edited1 := testNow.Add(-10 * time.Minute)
	edited2 := testNow.Add(15 * time.Minute)
	allowSheets := false
	driveEnabled := true
	searchRev := 1
	sheetVal := "v1"

	f.handle("/open-apis/drive/v1/files", func(w http.ResponseWriter, r *http.Request) {
		if !driveEnabled || r.URL.Query().Get("folder_token") != "" {
			writeData(w, map[string]any{"files": []any{}})
			return
		}
		writeData(w, map[string]any{"files": []any{
			map[string]any{
				"token": "shtDriveDeferred", "name": "My Deferred Sheet", "type": "sheet",
				"url": "https://tenant.feishu.cn/sheets/shtDriveDeferred", "modified_time": secs(edited1),
			},
		}})
	})
	f.data("/open-apis/wiki/v2/spaces", map[string]any{"items": []any{}})
	f.handle(minuteSearchPath, func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, map[string]any{"items": []any{}})
	})
	w0Start := testNow.Add(-docSearchWindow).Unix()
	f.handle(docSearchPath, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		ws, _, mode := docSearchRange(t, body)
		if mode == "creator" {
			writeData(w, map[string]any{"res_units": []any{}})
			return
		}
		if searchRev == 1 {
			if ws != w0Start {
				writeData(w, map[string]any{"res_units": []any{}})
				return
			}
			writeData(w, map[string]any{"res_units": []any{
				searchUnitWithMeta("DOC", "shtViewedDeferred", "SHEET", "https://tenant.feishu.cn/sheets/shtViewedDeferred", otherOwner, edited1),
				searchUnitWithMeta("DOC", "shtDeferredAndLinked", "SHEET", "https://tenant.feishu.cn/sheets/shtDeferredAndLinked", otherOwner, edited1),
			}})
			return
		}
		if searchRev != 2 {
			writeData(w, map[string]any{"res_units": []any{}})
			return
		}
		// Incremental revision 2 discovered via open_time doc_search for all three sheets.
		writeData(w, map[string]any{"res_units": []any{
			searchUnitWithMeta("DOC", "shtViewedDeferred", "SHEET", "https://tenant.feishu.cn/sheets/shtViewedDeferred", otherOwner, edited2),
			searchUnitWithMeta("DOC", "shtDriveDeferred", "SHEET", "https://tenant.feishu.cn/sheets/shtDriveDeferred", otherOwner, edited2),
			searchUnitWithMeta("DOC", "shtDeferredAndLinked", "SHEET", "https://tenant.feishu.cn/sheets/shtDeferredAndLinked", otherOwner, edited2),
		}})
	})
	f.handle("/open-apis/drive/v1/metas/batch_query", func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, map[string]any{"metas": []any{
			map[string]any{
				"doc_token": "shtViewedDeferred", "doc_type": "sheet", "title": "shtViewedDeferred",
				"owner_id": otherOwner, "latest_modify_time": secs(edited2),
				"url": "https://tenant.feishu.cn/sheets/shtViewedDeferred",
			},
			map[string]any{
				"doc_token": "shtDeferredAndLinked", "doc_type": "sheet", "title": "shtDeferredAndLinked",
				"owner_id": otherOwner, "latest_modify_time": secs(edited1),
				"url": "https://tenant.feishu.cn/sheets/shtDeferredAndLinked",
			},
		}})
	})
	for _, tok := range []string{"shtViewedDeferred", "shtDriveDeferred", "shtDeferredAndLinked"} {
		tok := tok
		f.handle("/open-apis/sheets/v3/spreadsheets/"+tok+"/sheets/query", func(w http.ResponseWriter, _ *http.Request) {
			if !allowSheets {
				writeCode(w, http.StatusForbidden, 99991672, "missing scope sheets:spreadsheet:readonly")
				return
			}
			writeData(w, map[string]any{"sheets": []any{map[string]any{"sheet_id": "s1", "title": "S1", "resource_type": "sheet"}}})
		})
		f.handle("/open-apis/sheets/v2/spreadsheets/"+tok+"/values/s1!A1:T200", func(w http.ResponseWriter, _ *http.Request) {
			writeData(w, map[string]any{"valueRange": map[string]any{"values": [][]any{{"Col"}, {sheetVal}}}})
		})
	}

	s := newTestSyncer(t, clk)
	b := binding(f, "primary~a1", larksyncwire.TierDocs)
	b.AuthorizedAt = testNow.Add(-time.Hour)
	idx := newMemIndex()

	// Run 1: sheets scope missing -> all three sheets are deferred via deferForScope; shtDeferredAndLinked is also
	// queued from a message link before recovery.
	seedQueue, _ := marshalPendingLinksState(authEpoch(b), []pendingLink{
		{Token: "shtDeferredAndLinked", ObjType: "sheet", URL: "https://tenant.feishu.cn/sheets/shtDeferredAndLinked", Status: linkStatusScopeMissing, RetryAfter: testNow.Add(time.Hour).Unix()},
	})
	res1, err := s.Run(t.Context(), b, staticToken("tok"), map[string]string{larksyncwire.PendingLinksCursor: seedQueue}, idx)
	if err != nil {
		t.Fatal(err)
	}
	q1 := parsePendingLinksState(res1.Cursors[larksyncwire.PendingLinksCursor])
	byTok := map[string]pendingLink{}
	for _, it := range q1.Items {
		byTok[it.Token] = it
	}
	if got := pendingLinkEntries(ptr(byTok["shtViewedDeferred"])); !slices.Equal(got, []string{larksyncwire.EntryDocSearch}) {
		t.Fatalf("run 1 shtViewedDeferred entries = %v, want [doc_search]", got)
	}
	if got := pendingLinkEntries(ptr(byTok["shtDriveDeferred"])); !slices.Equal(got, []string{larksyncwire.EntryDrive}) {
		t.Fatalf("run 1 shtDriveDeferred entries = %v, want [drive]", got)
	}
	if got := pendingLinkEntries(ptr(byTok["shtDeferredAndLinked"])); !slices.Equal(got, []string{larksyncwire.EntryMessage, larksyncwire.EntryDocSearch}) {
		t.Fatalf("run 1 shtDeferredAndLinked entries = %v, want [message_link doc_search]", got)
	}

	// Run 2: sheets scope granted -> queue drains and recovers all three sheets with their originating entries/signals.
	allowSheets = true
	driveEnabled = false // drive cursor already passed edited1; ensure recovery comes from links_queue
	b.AuthorizedAt = testNow.Add(time.Minute)
	clk.advance(2 * time.Minute)
	cursors := mergeTestCursors(map[string]string{larksyncwire.PendingLinksCursor: seedQueue}, res1.Cursors)
	res2, err := s.Run(t.Context(), b, staticToken("tok"), cursors, idx)
	if err != nil || len(res2.Errors) != 0 {
		t.Fatalf("run 2: err=%v errors=%+v", err, res2.Errors)
	}
	if d, ok := docByKey(res2.Docs, larksyncwire.KeyDoc+"shtViewedDeferred"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalViewed}) {
		t.Fatalf("run 2 shtViewedDeferred = %+v (ok=%v), want signals [viewed]", d, ok)
	}
	if got := sourceEntries(idx.recs[larksyncwire.KeyDoc+"shtViewedDeferred"].Sources); !slices.Equal(got, []string{larksyncwire.EntryDocSearch}) {
		t.Fatalf("run 2 index shtViewedDeferred sources = %v, want [doc_search]", got)
	}
	if d, ok := docByKey(res2.Docs, larksyncwire.KeyDoc+"shtDriveDeferred"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalAuthored}) {
		t.Fatalf("run 2 shtDriveDeferred = %+v (ok=%v), want signals [authored]", d, ok)
	}
	if got := sourceEntries(idx.recs[larksyncwire.KeyDoc+"shtDriveDeferred"].Sources); !slices.Equal(got, []string{larksyncwire.EntryDrive}) {
		t.Fatalf("run 2 index shtDriveDeferred sources = %v, want [drive]", got)
	}
	if d, ok := docByKey(res2.Docs, larksyncwire.KeyDoc+"shtDeferredAndLinked"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalMentions, kbwire.SignalViewed}) {
		t.Fatalf("run 2 shtDeferredAndLinked = %+v (ok=%v), want signals [mentions viewed]", d, ok)
	}

	// Run 3: a later revision arrives via incremental open_time doc_search.
	// shtViewedDeferred must stay [viewed] (no spurious mentions);
	// shtDriveDeferred must preserve [authored viewed] (no spurious mentions);
	// shtDeferredAndLinked must preserve [mentions viewed].
	searchRev = 2
	sheetVal = "v2"
	clk.advance(20 * time.Minute)
	cursors = mergeTestCursors(cursors, res2.Cursors)
	res3, err := s.Run(t.Context(), b, staticToken("tok"), cursors, idx)
	if err != nil || len(res3.Errors) != 0 {
		t.Fatalf("run 3: err=%v errors=%+v", err, res3.Errors)
	}
	if d, ok := docByKey(res3.Docs, larksyncwire.KeyDoc+"shtViewedDeferred"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalViewed}) {
		t.Errorf("run 3 shtViewedDeferred = %+v (ok=%v), want signals [viewed] (no spurious mentions)", d, ok)
	}
	if got := sourceEntries(idx.recs[larksyncwire.KeyDoc+"shtViewedDeferred"].Sources); slices.Contains(got, larksyncwire.EntryMessage) {
		t.Errorf("run 3 index shtViewedDeferred unexpectedly carries message_link: %v", got)
	}
	if d, ok := docByKey(res3.Docs, larksyncwire.KeyDoc+"shtDriveDeferred"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalAuthored, kbwire.SignalViewed}) {
		t.Errorf("run 3 shtDriveDeferred = %+v (ok=%v), want signals [authored viewed]", d, ok)
	}
	if d, ok := docByKey(res3.Docs, larksyncwire.KeyDoc+"shtDeferredAndLinked"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalMentions, kbwire.SignalViewed}) {
		t.Errorf("run 3 shtDeferredAndLinked = %+v (ok=%v), want signals [mentions viewed]", d, ok)
	}

	// Run 4: shtViewedDeferred is now genuinely linked in a chat message at the same revision (edited2) and promotes
	// once to [mentions].
	searchRev = 3
	clk.advance(5 * time.Minute)
	cursors = mergeTestCursors(cursors, res3.Cursors)
	msgQueue, _ := marshalPendingLinksState(authEpoch(b), []pendingLink{
		{Token: "shtViewedDeferred", ObjType: "sheet", URL: "https://tenant.feishu.cn/sheets/shtViewedDeferred"},
	})
	cursors[larksyncwire.PendingLinksCursor] = msgQueue
	res4, err := s.Run(t.Context(), b, staticToken("tok"), cursors, idx)
	if err != nil || len(res4.Errors) != 0 {
		t.Fatalf("run 4: err=%v errors=%+v", err, res4.Errors)
	}
	if d, ok := docByKey(res4.Docs, larksyncwire.KeyDoc+"shtViewedDeferred"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalMentions}) {
		t.Errorf("run 4 shtViewedDeferred = %+v (ok=%v), want promoted signals [mentions]", d, ok)
	}

	// Verify savePendingLinks prunes a scope-deferred doc already fetched in the same run without injecting
	// EntryMessage, and legacy cursors carrying non-mentions Signals without Entries default to EntryDocSearch.
	sameRunQueue, _ := marshalPendingLinksState(authEpoch(b), []pendingLink{
		{Token: "shtSameRun", ObjType: "sheet", Entries: []string{larksyncwire.EntryDocSearch}, Signals: []string{kbwire.SignalViewed}},
	})
	rSame := newRun(s.Syncer, b, staticToken("tok"), map[string]string{larksyncwire.PendingLinksCursor: sameRunQueue}, idx, testNow.Add(time.Minute))
	rSame.docs[larksyncwire.KeyDoc+"shtSameRun"] = &docState{
		kind:    recDoc,
		fetched: true,
		doc:     larksyncwire.Doc{Key: larksyncwire.KeyDoc + "shtSameRun", Revision: 2, Body: "body"},
		sightings: []sighting{{
			resource: larksyncwire.ResDocSearch,
			ref:      rSame.ref(larksyncwire.EntryDocSearch),
			revision: 2,
			signals:  []string{kbwire.SignalViewed},
		}},
	}
	rSame.savePendingLinks()
	if got := sourceEntries(refsOf(rSame.docs[larksyncwire.KeyDoc+"shtSameRun"].sightings)); !slices.Equal(got, []string{larksyncwire.EntryDocSearch}) {
		t.Errorf("savePendingLinks same-run pruned source entries = %v, want [doc_search]", got)
	}

	legacyViewed := &pendingLink{Token: "shtLegacy", ObjType: "sheet", Signals: []string{kbwire.SignalViewed}}
	if got := pendingLinkEntries(legacyViewed); !slices.Equal(got, []string{larksyncwire.EntryDocSearch}) {
		t.Errorf("legacy viewed pendingLink entries = %v, want [doc_search]", got)
	}
	legacyMsg := &pendingLink{Token: "doxMsg", ObjType: "docx"}
	if got := pendingLinkEntries(legacyMsg); !slices.Equal(got, []string{larksyncwire.EntryMessage}) {
		t.Errorf("legacy message pendingLink entries = %v, want [message_link]", got)
	}
}

func ptr[T any](v T) *T { return &v }

// Across runs:
//  1. Updating a document previously seen in Drive or message_link via an incremental open_time search keeps the
//     stronger authored/mentions signal alongside viewed.
//  2. A document previously indexed only via doc_search (viewed) is promoted once at the same revision when later
//     sighted via links_queue (mentions), and is not re-fetched on subsequent runs.
func TestDocSignalsMultiRunPreservationAndPromotion(t *testing.T) {
	clk := &fakeClock{t: testNow}
	f := newFakeOpen(t, clk)
	emptyDocs(f)
	edited := testNow.Add(-5 * time.Minute)
	otherOwner := "ou_other"

	docxDoc(f, "doxAuthoredBefore", 5, "authored rev 5")
	docxDoc(f, "doxLinkedBefore", 5, "linked rev 5")
	docxDoc(f, "doxViewedThenLinked", 4, "viewed rev 4")
	f.handle(docSearchPath, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _, mode := docSearchRange(t, body)
		if mode == "creator" {
			writeData(w, map[string]any{"res_units": []any{}})
			return
		}
		writeData(w, map[string]any{"res_units": []any{
			searchUnitWithMeta("DOC", "doxAuthoredBefore", "DOCX", "https://tenant.feishu.cn/docx/doxAuthoredBefore", otherOwner, edited),
			searchUnitWithMeta("DOC", "doxLinkedBefore", "DOCX", "https://tenant.feishu.cn/docx/doxLinkedBefore", otherOwner, edited),
		}})
	})
	f.handle("/open-apis/drive/v1/metas/batch_query", func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, map[string]any{"metas": []any{
			map[string]any{"doc_token": "doxViewedThenLinked", "doc_type": "docx", "title": "Viewed Then Linked", "owner_id": otherOwner, "latest_modify_time": secs(edited), "url": "https://tenant.feishu.cn/docx/doxViewedThenLinked"},
		}})
	})

	s := newTestSyncer(t, clk)
	b := binding(f, "primary~a1", larksyncwire.TierDocs)
	idx := newMemIndex()
	idx.recs[larksyncwire.KeyDoc+"doxAuthoredBefore"] = larksyncwire.IndexRecord{
		Key: larksyncwire.KeyDoc + "doxAuthoredBefore", Kind: recDoc, Revision: 4, BodyHash: hashOf("rev 4"),
		Sources: []larksyncwire.SourceRef{{Channel: larksyncwire.ConnectorID, Binding: b.Key, Account: b.AccountID, Entry: larksyncwire.EntryDrive}},
	}
	idx.recs[larksyncwire.KeyDoc+"doxLinkedBefore"] = larksyncwire.IndexRecord{
		Key: larksyncwire.KeyDoc + "doxLinkedBefore", Kind: recDoc, Revision: 4, BodyHash: hashOf("rev 4"),
		Sources: []larksyncwire.SourceRef{{Channel: larksyncwire.ConnectorID, Binding: b.Key, Account: b.AccountID, Entry: larksyncwire.EntryMessage}},
	}
	idx.recs[larksyncwire.KeyDoc+"doxViewedThenLinked"] = larksyncwire.IndexRecord{
		Key: larksyncwire.KeyDoc + "doxViewedThenLinked", Kind: recDoc, Revision: 4, BodyHash: hashOf("viewed rev 4"),
		Sources: []larksyncwire.SourceRef{{Channel: larksyncwire.ConnectorID, Binding: b.Key, Account: b.AccountID, Entry: larksyncwire.EntryDocSearch}},
	}

	searchDone, _ := json.Marshal(docSearchProgress{Version: searchProgressV2, Done: true, Since: testNow.Add(-time.Hour).Unix()})
	queueRaw, _ := marshalPendingLinksState("", []pendingLink{
		{Token: "doxViewedThenLinked", ObjType: "docx", URL: "https://tenant.feishu.cn/docx/doxViewedThenLinked"},
	})
	cursors := map[string]string{
		larksyncwire.ResDocSearch:       string(searchDone),
		larksyncwire.PendingLinksCursor: queueRaw,
	}

	res, err := s.Run(t.Context(), b, staticToken("tok"), cursors, idx)
	if err != nil || len(res.Errors) != 0 {
		t.Fatalf("run: err=%v errors=%+v", err, res.Errors)
	}
	if d, ok := docByKey(res.Docs, larksyncwire.KeyDoc+"doxAuthoredBefore"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalAuthored, kbwire.SignalViewed}) {
		t.Errorf("doxAuthoredBefore = %+v (ok=%v), want signals [authored viewed]", d, ok)
	}
	if d, ok := docByKey(res.Docs, larksyncwire.KeyDoc+"doxLinkedBefore"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalMentions, kbwire.SignalViewed}) {
		t.Errorf("doxLinkedBefore = %+v (ok=%v), want signals [mentions viewed]", d, ok)
	}
	if d, ok := docByKey(res.Docs, larksyncwire.KeyDoc+"doxViewedThenLinked"); !ok || !slices.Equal(d.Signals, []string{kbwire.SignalMentions}) {
		t.Errorf("doxViewedThenLinked = %+v (ok=%v), want promoted with [mentions]", d, ok)
	}
	blocksAfterPromotion := f.count("/open-apis/docx/v1/documents/doxViewedThenLinked/blocks")
	if blocksAfterPromotion != 1 {
		t.Fatalf("doxViewedThenLinked blocks fetched %d times, want 1", blocksAfterPromotion)
	}

	// Re-queuing the already-promoted document at the same revision must not re-fetch or re-emit it.
	clk.advance(time.Hour)
	cursors2 := map[string]string{
		larksyncwire.ResDocSearch:       res.Cursors[larksyncwire.ResDocSearch],
		larksyncwire.PendingLinksCursor: queueRaw,
	}
	res2, err := s.Run(t.Context(), b, staticToken("tok"), cursors2, idx)
	if err != nil {
		t.Fatal(err)
	}
	if _, again := docByKey(res2.Docs, larksyncwire.KeyDoc+"doxViewedThenLinked"); again {
		t.Error("already-promoted doc was emitted again at the same revision")
	}
	if got := f.count("/open-apis/docx/v1/documents/doxViewedThenLinked/blocks"); got != blocksAfterPromotion {
		t.Errorf("already-promoted doc body re-fetched: %d -> %d", blocksAfterPromotion, got)
	}
}

// outboxRows propagates canonical kbwire.Item.Signals for documents and leaves Signals empty for meetings (minutes).
func TestOutboxRowsPropagateDocSignals(t *testing.T) {
	b := larksyncwire.Binding{Key: "primary~a1", AccountID: testAccount}
	res := larksyncwire.Result{
		Docs: []larksyncwire.Doc{
			{
				Key:      larksyncwire.KeyDoc + "dox1",
				Kind:     "docs",
				ObjToken: "dox1",
				ObjType:  "docx",
				Title:    "Authored And Viewed",
				Revision: 2,
				Body:     "hello",
				At:       testNow,
				Signals:  []string{kbwire.SignalViewed, kbwire.SignalAuthored, kbwire.SignalViewed},
			},
			{
				Key:      larksyncwire.KeyMinute + "obcn1",
				Kind:     "meetings",
				ObjToken: "obcn1",
				ObjType:  "minutes",
				Title:    "Weekly Sync",
				Revision: 1,
				Body:     "transcript",
				At:       testNow,
				Signals:  []string{kbwire.SignalViewed}, // must not leak onto meetings
			},
		},
	}
	rows, _, docs := outboxRows(b, res, testNow)
	if docs != 2 || len(rows) != 2 {
		t.Fatalf("outboxRows = %d rows (%d docs), want 2", len(rows), docs)
	}
	var docItem, meetingItem kbwire.Item
	if err := json.Unmarshal(rows[0].Payload, &docItem); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rows[1].Payload, &meetingItem); err != nil {
		t.Fatal(err)
	}
	if want := []string{kbwire.SignalAuthored, kbwire.SignalViewed}; !slices.Equal(docItem.Signals, want) {
		t.Errorf("docItem.Signals = %v, want %v", docItem.Signals, want)
	}
	if len(meetingItem.Signals) != 0 {
		t.Errorf("meetingItem.Signals = %v, want empty", meetingItem.Signals)
	}
}
