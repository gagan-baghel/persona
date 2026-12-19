package kb

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCJKSearchRecallAndProximity(t *testing.T) {
	e, dir := tierTestEngine(t)

	// 1. Exact single CJK word & exact contiguous CJK phrase.
	tierWrite(t, dir, filepath.Join(KindChat, "chat-exact", "messages", "2026-03-01.md"),
		"2026-03-01 10:00 Alice: 确认周五灰度上线。\n")

	// 2. Unspaced 5-char CJK query "知识库检索":
	//    - phrasing with particle on one line ("知识库的检索优化")
	//    - heading + bullet across lines ("## 知识库\n\n- 检索方案讨论")
	//    - partial match ("知识库搜索方案", only matches "知识"+"识库")
	tierWrite(t, dir, filepath.Join(KindProject, "proj-kb", "summary.md"),
		"# 项目总览\n\n## 知识库\n\n- 检索方案讨论：先补全倒排索引。\n")
	tierWrite(t, dir, filepath.Join(KindChat, "chat-partial", "messages", "2026-03-02.md"),
		"2026-03-02 11:00 Bob: 今天讨论了知识库搜索方案。\n")
	tierWrite(t, dir, filepath.Join(KindChat, "chat-split-line", "messages", "2026-03-03.md"),
		"2026-03-03 12:00 Carol: 知识库的检索性能提升了三倍。\n")

	// 3. Mixed CJK + ASCII unspaced query "iOS卡顿".
	tierWrite(t, dir, filepath.Join(KindChat, "chat-ios", "messages", "2026-03-04.md"),
		"2026-03-04 14:00 Dave: iOS 页面滚动卡顿已经定位。\n")

	// 4. Space-separated multi-word CJK across adjacent lines vs unrelated distant lines.
	tierWrite(t, dir, filepath.Join(KindProject, "proj-release", "log.md"),
		"- 2026-03-01 发布计划已冻结\n- 2026-03-01 验收清单确认完成\n")
	tierWrite(t, dir, filepath.Join(KindChat, "chat-distant", "messages", "2026-03-05.md"),
		"发布消息一\n无关一\n无关二\n无关三\n无关四\n无关五\n验收标准二\n")

	t.Run("exact CJK word does not mark fallback", func(t *testing.T) {
		rep := e.searchTiered("灰度", true, 10, nil)
		if rep.Fallback || len(rep.Hits) != 1 || !strings.Contains(rep.Hits[0].Line, "周五灰度上线") {
			t.Fatalf("unexpected result for 灰度: fallback=%v hits=%+v", rep.Fallback, rep.Hits)
		}
	})

	t.Run("unspaced CJK compound matches split phrasing on one line", func(t *testing.T) {
		rep := e.searchTiered("知识库检索", true, 10, nil)
		if !rep.Fallback || len(rep.Hits) == 0 {
			t.Fatalf("expected fallback hits for 知识库检索, got fallback=%v hits=%+v", rep.Fallback, rep.Hits)
		}
		if !strings.Contains(rep.Hits[0].Path, "chat-split-line") {
			t.Fatalf("expected same-line split phrasing to rank first, got %+v", rep.Hits)
		}
	})

	t.Run("unspaced CJK compound matches heading+bullet proximity when same-line absent", func(t *testing.T) {
		rep := e.searchTiered("知识库方案", true, 10, nil)
		if !rep.Fallback || len(rep.Hits) == 0 {
			t.Fatalf("expected hits for 知识库方案, got fallback=%v hits=%+v", rep.Fallback, rep.Hits)
		}
		found := false
		for _, h := range rep.Hits {
			if strings.Contains(h.Path, "proj-kb") || strings.Contains(h.Path, "chat-partial") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected proj-kb or chat-partial hit, got %+v", rep.Hits)
		}
	})

	t.Run("unspaced CJK compound falls back to ranked bigrams when only partial phrase exists", func(t *testing.T) {
		rep := e.searchTiered("知识库架构", true, 10, nil)
		if !rep.Fallback || rep.FallbackMode != fallbackRelaxedOR || len(rep.Hits) == 0 {
			t.Fatalf("expected bigram OR fallback for 知识库架构, got fallback=%v mode=%d hits=%+v", rep.Fallback, rep.FallbackMode, rep.Hits)
		}
		if !strings.Contains(rep.Hits[0].Line, "知识库") {
			t.Fatalf("top hit should contain 知识库 (2 bigrams), got %+v", rep.Hits[0])
		}
	})

	t.Run("mixed ASCII+CJK unspaced query segments on script boundary", func(t *testing.T) {
		rep := e.searchTiered("iOS卡顿", true, 10, nil)
		if len(rep.Hits) == 0 || !strings.Contains(rep.Hits[0].Line, "卡顿") {
			t.Fatalf("expected hit for iOS卡顿, got %+v", rep.Hits)
		}
	})

	t.Run("multi-word CJK matches nearby lines in same paragraph and excludes distant lines", func(t *testing.T) {
		rep := e.searchTiered("发布 验收", true, 10, nil)
		if !rep.Fallback || rep.FallbackMode != fallbackProximity {
			t.Fatalf("expected proximity fallback, got fallback=%v mode=%d hits=%+v", rep.Fallback, rep.FallbackMode, rep.Hits)
		}
		if len(rep.Hits) != 1 || !strings.Contains(rep.Hits[0].Path, "proj-release") {
			t.Fatalf("expected only proj-release proximity hit (not distant chat lines), got %+v", rep.Hits)
		}
		if !strings.Contains(rep.Hits[0].Line, "发布计划") || !strings.Contains(rep.Hits[0].Line, "验收清单") {
			t.Fatalf("proximity snippet should combine both matched lines: %q", rep.Hits[0].Line)
		}
	})

	t.Run("kind-filtered SearchKindText also recalls CJK compound via fallback", func(t *testing.T) {
		out := e.SearchKindText("知识库检索", KindProject, false, 10, nil)
		if !strings.Contains(out, "projects/proj-kb/summary.md") || !strings.Contains(out, "[fallback]") {
			t.Fatalf("expected kind-filtered CJK fallback hit in projects, got:\n%s", out)
		}
	})
}

func TestSearchTieredUsesSearchIndexAndFallsBackSafely(t *testing.T) {
	e, dir := tierTestEngine(t)

	// Populate 60 unrelated chat days + 2 target files (one for AND/proximity, one for OR).
	for i := range 60 {
		date := time.Date(2026, 1, 1+i%28, 0, 0, 0, 0, time.UTC).Format("2026-01-02")
		tierWrite(t, dir, filepath.Join(KindChat, "chat-bg-"+string(rune('a'+i/26))+string(rune('a'+i%26)), "messages", date+".md"),
			"ordinary chatter about lunch and weather only\n")
	}
	tierWrite(t, dir, filepath.Join(KindProject, "proj-needle", "summary.md"),
		"# 针尖计划\n\n- 极光索引验证通过\n")
	tierWrite(t, dir, filepath.Join(KindChat, "chat-needle", "messages", "2026-03-10.md"),
		"2026-03-10 09:00 Ada: 极光索引在生产环境表现稳定\n")
	tierWrite(t, dir, filepath.Join(KindChat, "chat-other-needle", "messages", "2026-03-11.md"),
		"2026-03-11 09:00 Bo: 星云网关升级记录\n")

	if err := ageFiles(dir, time.Hour); err != nil {
		t.Fatal(err)
	}
	stats, err := e.UpdateSearchIndex(context.Background())
	if err != nil {
		t.Fatalf("UpdateSearchIndex: %v", err)
	}
	if stats.Read < 60 || !e.Store.SearchIndexReady() {
		t.Fatalf("index not built: stats=%+v ready=%v", stats, e.Store.SearchIndexReady())
	}

	// Use a fresh Engine on the same Store so findCache starts completely cold.
	cold := &Engine{Store: e.Store}

	// 1. Strict AND pass: only the 2 files containing "极光索引" should be read from disk.
	before := cold.find.reads.Load()
	out := cold.SearchTieredText("极光索引", true, 10, nil)
	readsAND := cold.find.reads.Load() - before
	if !strings.Contains(out, "proj-needle/summary.md") || !strings.Contains(out, "chat-needle/messages/2026-03-10.md") {
		t.Fatalf("indexed AND missed expected hits:\n%s", out)
	}
	if readsAND > 3 {
		t.Fatalf("indexed AND read %d files (expected <= 3 out of 63); index pruning did not fire", readsAND)
	}

	// 2. Relaxed OR pass: query combining "极光索引" + "星云网关" (no file has both) should prune via union index.
	coldOR := &Engine{Store: e.Store}
	beforeOR := coldOR.find.reads.Load()
	outOR := coldOR.SearchTieredText("极光索引 星云网关", true, 10, nil)
	readsOR := coldOR.find.reads.Load() - beforeOR
	if !strings.Contains(outOR, "[fallback]") || !strings.Contains(outOR, "chat-other-needle") || !strings.Contains(outOR, "chat-needle") {
		t.Fatalf("indexed OR missed expected hits:\n%s", outOR)
	}
	if readsOR > 4 {
		t.Fatalf("indexed OR read %d files (expected <= 4 out of 63); union index pruning did not fire", readsOR)
	}

	// 3. Safe fallback when .search/ is corrupted: must still return the exact hits without error.
	if err := os.WriteFile(filepath.Join(dir, SearchIndexDir, indexManifest), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	brokenStore, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	fallbackEng := &Engine{Store: brokenStore}
	outBroken := fallbackEng.SearchTieredText("极光索引", true, 10, nil)
	if !strings.Contains(outBroken, "proj-needle/summary.md") || !strings.Contains(outBroken, "chat-needle/messages/2026-03-10.md") {
		t.Fatalf("corrupt-index fallback missed expected hits:\n%s", outBroken)
	}
}

func TestSearchableAllowlistAndUntitledDocExclusion(t *testing.T) {
	e, dir := tierTestEngine(t)

	// Write all 5 dotfile bookkeeping JSONs cited in #26414 plus other internal ledgers/temp/staging dirs.
	disallowed := map[string]string{
		"projects/.dedupe.json":           `{"verdict":"zqx_leak_dedupe"}`,
		"projects/.agent-projects.json":   `{"project":"zqx_leak_agent_projects"}`,
		"recordings/.deleted.json":        `{"deleted":"zqx_leak_rec_deleted"}`,
		"chats/.crosswalk.json":           `{"crosswalk":"zqx_leak_crosswalk"}`,
		"chats/.larksync_repair.json":     `{"repair":"zqx_leak_larksync_repair"}`,
		"chats/c1/.receipts.json":         `{"id":"zqx_leak_receipts"}`,
		"chats/c1/.ingest.json":           `{"id":"zqx_leak_ingest"}`,
		"chats/c1/messages/.zone":         `zqx_leak_zone`,
		"people/p1/handles.json":          `{"handle":"zqx_leak_handles"}`,
		"people/p1/.receipts.json":        `{"id":"zqx_leak_person_dot"}`,
		"select/c1.json":                  `{"sel":"zqx_leak_select"}`,
		".trash/t1/project/summary.md":    `zqx_leak_trash`,
		"projects/p1/moments-judged.json": `{"judged":"zqx_leak_judged"}`,
		"projects/p1/custom-ledger.json":  `{"ledger":"zqx_leak_unknown_json"}`,
		"topics/t1/points.json":           `{"point":"zqx_leak_points"}`,
		"cursors/lark.json":               `{"cursor":"zqx_leak_cursor"}`,
		"history/state.json":              `{"history":"zqx_leak_history"}`,
	}
	for rel, body := range disallowed {
		if kbSearchAllowed(rel) {
			t.Errorf("kbSearchAllowed(%q) = true, want false", rel)
		}
		if strings.Contains(rel, "/.") || strings.HasPrefix(rel, ".") {
			if searchable(rel) {
				t.Errorf("searchable(%q) = true for dotfile/dotdir, want false", rel)
			}
		}
		tierWrite(t, dir, filepath.FromSlash(rel), body+"\n")
	}

	// Write allowlisted content files.
	allowed := map[string]string{
		"README.md":                       "zqx_ok_readme\n",
		"moments/posts/20260301.md":       "zqx_ok_moment\n",
		"projects/p1/summary.md":          "zqx_ok_proj_summary\n",
		"projects/p1/log.md":              "- zqx_ok_proj_log\n",
		"chats/c1/messages/2026-03-01.md": "2026-03-01 10:00 A: zqx_ok_chat_day\n",
		"topics/t1/summary.md":            "zqx_ok_topic_summary\n",
		"recordings/r1/minutes.md":        "zqx_ok_rec_minutes\n",
	}
	for rel, body := range allowed {
		if !searchable(rel) || !kbSearchAllowed(rel) {
			t.Errorf("searchable/kbSearchAllowed(%q) = %v/%v, want true/true", rel, searchable(rel), kbSearchAllowed(rel))
		}
		tierWrite(t, dir, filepath.FromSlash(rel), body)
	}

	// Verify none of the disallowed tokens appear in SearchTieredText or SearchKindText.
	for _, token := range []string{
		"zqx_leak_dedupe", "zqx_leak_agent_projects", "zqx_leak_rec_deleted",
		"zqx_leak_crosswalk", "zqx_leak_larksync_repair", "zqx_leak_receipts",
		"zqx_leak_handles", "zqx_leak_select", "zqx_leak_trash", "zqx_leak_unknown_json",
	} {
		if out := e.SearchTieredText(token, true, 20, nil); out != "" {
			t.Errorf("SearchTieredText(%q) leaked internal file:\n%s", token, out)
		}
	}

	// Verify all allowlisted tokens are found.
	for _, token := range []string{"zqx_ok_readme", "zqx_ok_moment", "zqx_ok_proj_summary", "zqx_ok_chat_day", "zqx_ok_topic_summary", "zqx_ok_rec_minutes"} {
		if out := e.SearchTieredText(token, true, 20, nil); !strings.Contains(out, token) {
			t.Errorf("SearchTieredText(%q) missed allowlisted file: %q", token, out)
		}
	}

	// Untitled docs/<id>.json stub must be excluded while titled doc is returned.
	if err := e.Store.PutItem(&Item{Kind: KindDoc, ID: "stub-untitled", Title: "", Note: "zqx_doc_shared_token"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutItem(&Item{Kind: KindDoc, ID: "real-titled", Title: "Architecture Spec", Note: "zqx_doc_shared_token"}); err != nil {
		t.Fatal(err)
	}
	if hits := e.SearchKindFiltered("zqx_doc_shared_token", KindDoc, false, 20, nil); len(hits) != 1 || !strings.Contains(hits[0].Path, "real-titled") {
		t.Fatalf("SearchKindFiltered(docs) = %+v, want only real-titled", hits)
	}
	if out := e.SearchTieredText("zqx_doc_shared_token", false, 20, nil); strings.Contains(out, "stub-untitled") || !strings.Contains(out, "real-titled") {
		t.Fatalf("SearchTieredText leaked untitled doc stub or missed titled doc:\n%s", out)
	}
}

func TestResolveEntityID(t *testing.T) {
	e, _ := tierTestEngine(t)
	now := time.Now().UTC()

	// Projects: live, 2-hop merged chain (legacy-a -> legacy-b -> target-c), merged-into-missing, and trashed.
	for _, p := range []*Project{
		{Slug: "target-c", Name: "Knowledge Engine", Aliases: []string{"KB Core"}, Status: "active", Kind: "long", Created: now, Updated: now},
		{Slug: "legacy-b", Name: "Legacy B", Status: "merged", MergedInto: "target-c", Kind: "short", Created: now, Updated: now},
		{Slug: "legacy-a", Name: "Legacy A", Status: "merged", MergedInto: "legacy-b", Kind: "short", Created: now, Updated: now},
		{Slug: "orphan-m", Name: "Orphan Merged", Status: "merged", MergedInto: "vanished-slug", Kind: "short", Created: now, Updated: now},
		{Slug: "to-trash", Name: "Deprecated Pilot", Status: "active", Kind: "short", Created: now, Updated: now},
	} {
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	trashEntry, err := e.DeleteProject("to-trash", now)
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}

	// Topics with alias.
	topic := &Topic{Slug: "search-indexing", Name: "Search Indexing", Aliases: []string{"倒排索引"}, Created: now, Updated: now}
	if err := e.Store.putEntity(KindTopic, topic.Slug, topic, &topic.Tagging, false); err != nil {
		t.Fatal(err)
	}

	// Chats: unique source_id, and ambiguous source_id across two sources.
	for _, c := range []*Chat{
		{ID: "lark-oc_unique123", Source: "lark", SourceID: "oc_unique123", Kind: "group", Name: "检索优化群", Created: now},
		{ID: "lark-shared99", Source: "lark", SourceID: "shared99", Kind: "group", Name: "Shared Lark", Created: now},
		{ID: "mail-shared99", Source: "mail", SourceID: "shared99", Kind: "mail", Name: "Shared Mail", Created: now},
	} {
		if err := e.Store.PutChat(c); err != nil {
			t.Fatal(err)
		}
	}

	// People: active + ignored with same source_id, and unique source_id/name.
	for _, p := range []*Person{
		{ID: "lark-ou_active1", Source: "lark", SourceID: "ou_active1", Name: "Alice Chen", Status: "active"},
		{ID: "mail-ou_active1", Source: "mail", SourceID: "ou_active1", Name: "Alice Ignored", Status: "ignored"},
	} {
		if err := e.Store.PutPerson(p); err != nil {
			t.Fatal(err)
		}
	}

	// Docs: public + sensitive (for allowDoc visibility gating).
	if err := e.Store.PutItem(&Item{Kind: KindDoc, ID: "doc-pub", Title: "Public Handbook"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutItem(&Item{Kind: KindDoc, ID: "doc-priv", Title: "Private Medical Note", Sensitive: true}); err != nil {
		t.Fatal(err)
	}

	// 1. Project resolution: 2-hop merged redirect, alias, kind prefix, trashed hint, merged-missing hint, bare not-found.
	if id, hint := e.ResolveEntityID(KindProject, "legacy-a", nil); id != "target-c" || hint != "" {
		t.Errorf("2-hop merged project = (%q, %q), want (target-c, \"\")", id, hint)
	}
	if id, hint := e.ResolveEntityID(KindProject, "KB Core", nil); id != "target-c" || hint != "" {
		t.Errorf("project alias = (%q, %q), want (target-c, \"\")", id, hint)
	}
	if id, hint := e.ResolveEntityID(KindProject, "projects/target-c", nil); id != "target-c" || hint != "" {
		t.Errorf("project with kind prefix = (%q, %q), want (target-c, \"\")", id, hint)
	}
	if _, hint := e.ResolveEntityID(KindProject, "to-trash", nil); !strings.Contains(hint, "trashed project") || !strings.Contains(hint, trashEntry.ID) {
		t.Errorf("trashed project hint = %q, want trash id %s", hint, trashEntry.ID)
	}
	if _, hint := e.ResolveEntityID(KindProject, "orphan-m", nil); !strings.Contains(hint, "merged_into vanished-slug") {
		t.Errorf("orphan merged hint = %q, want merged_into vanished-slug", hint)
	}
	if _, hint := e.ResolveEntityID(KindProject, "Knowledge", nil); !strings.Contains(hint, "did you mean:") || !strings.Contains(hint, "target-c") {
		t.Errorf("fuzzy project suggestion = %q, want target-c", hint)
	}
	if _, hint := e.ResolveEntityID(KindProject, "nope", nil); hint != "" {
		t.Errorf("unrelated project nope should have empty hint, got %q", hint)
	}

	// 2. Topic resolution by name & alias.
	if id, hint := e.ResolveEntityID(KindTopic, "倒排索引", nil); id != "search-indexing" || hint != "" {
		t.Errorf("topic alias = (%q, %q), want (search-indexing, \"\")", id, hint)
	}
	if id, hint := e.ResolveEntityID(KindTopic, "Search Indexing", nil); id != "search-indexing" || hint != "" {
		t.Errorf("topic name = (%q, %q), want (search-indexing, \"\")", id, hint)
	}

	// 3. Chat resolution by raw source_id, display name, and ambiguity hint.
	if id, hint := e.ResolveEntityID(KindChat, "oc_unique123", nil); id != "lark-oc_unique123" || hint != "" {
		t.Errorf("chat source_id = (%q, %q), want (lark-oc_unique123, \"\")", id, hint)
	}
	if id, hint := e.ResolveEntityID(KindChat, "检索优化群", nil); id != "lark-oc_unique123" || hint != "" {
		t.Errorf("chat display name = (%q, %q), want (lark-oc_unique123, \"\")", id, hint)
	}
	if _, hint := e.ResolveEntityID(KindChat, "shared99", nil); !strings.Contains(hint, "ambiguous source_id") {
		t.Errorf("ambiguous chat source_id hint = %q", hint)
	}

	// 4. Person resolution by raw source_id (preferring active over ignored) and name.
	if id, hint := e.ResolveEntityID(KindPerson, "ou_active1", nil); id != "lark-ou_active1" || hint != "" {
		t.Errorf("person source_id = (%q, %q), want (lark-ou_active1, \"\")", id, hint)
	}
	if id, hint := e.ResolveEntityID(KindPerson, "Alice Chen", nil); id != "lark-ou_active1" || hint != "" {
		t.Errorf("person name = (%q, %q), want (lark-ou_active1, \"\")", id, hint)
	}

	// 5. Doc resolution respects allowDoc (outward reader never gets sensitive doc resolved or hinted).
	allowPublic := func(id string) bool { return id != "doc-priv" }
	if id, hint := e.ResolveEntityID(KindDoc, "Public Handbook", allowPublic); id != "doc-pub" || hint != "" {
		t.Errorf("public doc title = (%q, %q), want (doc-pub, \"\")", id, hint)
	}
	if id, hint := e.ResolveEntityID(KindDoc, "Private Medical Note", allowPublic); id == "doc-priv" || strings.Contains(hint, "doc-priv") {
		t.Errorf("allowDoc leaked sensitive doc: (%q, %q)", id, hint)
	}

	// Sanity check: ResolveEntityID does not disturb JSON serialization or Get.
	d, err := e.Get(KindProject, "target-c", 0)
	if err != nil || !json.Valid(d.Meta) {
		t.Fatalf("Get(target-c): err=%v", err)
	}
}
