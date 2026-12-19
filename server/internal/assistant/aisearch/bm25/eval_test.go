package bm25

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

var evalSynonyms = [][]string{
	{"chat", "聊天", "对话", "im", "message", "消息"},
	{"server", "服务器", "后端", "daemon", "hub", "服务", "backend"},
	{"deploy", "部署", "上线", "发布", "release", "publish", "docker"},
	{"search", "搜索", "查找", "检索", "query", "find"},
	{"bug", "报错", "修复", "异常", "崩溃", "error", "fix", "crash", "debug"},
	{"perf", "性能", "卡顿", "优化", "提速", "latency", "memory", "内存"},
}

func TestWordBoundaryPreventsShortTokenSubstringFalsePositives(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	docs := []Document{
		NewDocument(
			"noise-productize",
			"OSS Productize Loop Pipeline",
			"Engineering / Productize",
			"productize pipeline priority profile print private approach",
			"/workspace/productize-loop feat/productize",
			"",
			now.Add(-10*time.Minute).UnixMilli(),
			"working",
		),
		NewDocument(
			"target-pr-35300",
			"Composite Fallback Provider PR #35300",
			"Backend / Models",
			"Implemented kind=fallback provider degradation and chain probe in PR 35300",
			"/workspace/persona feat/35284-fallback-provider",
			"",
			now.Add(-48*time.Hour).UnixMilli(),
			"idle",
		),
	}

	ranked := Rank("PR 35300 fallback", docs, now, evalSynonyms)
	if docs[ranked[0].Index()].ID() != "target-pr-35300" {
		t.Fatalf("expected target-pr-35300 ranked #1, got %s (scores: %s=%.3f, %s=%.3f)",
			docs[ranked[0].Index()].ID(),
			docs[ranked[0].Index()].ID(), ranked[0].Score(),
			docs[ranked[1].Index()].ID(), ranked[1].Score())
	}
	if ranked[1].Score() != 0 {
		t.Fatalf("expected noise-productize to score 0 for 'PR 35300 fallback', got %.3f", ranked[1].Score())
	}
}

func TestSynonymExpansionDoesNotTriggerInsideUnrelatedLatinWords(t *testing.T) {
	q := ExtractQuery("rate limit timeout", evalSynonyms)
	for _, exp := range q.Expanded() {
		if exp == "chat" || exp == "聊天" || exp == "消息" {
			t.Fatalf("unexpected 'im' synonym expansion triggered by 'limit'/'timeout': %+v", q.Expanded())
		}
	}
	qIM := ExtractQuery("im notification", evalSynonyms)
	if !slices.Contains(qIM.Expanded(), "chat") {
		t.Fatalf("expected whole-token 'im' to expand 'chat', got %+v", qIM.Expanded())
	}
}

func TestCJKBigramIDFAndLengthNormalization(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	docs := []Document{
		NewDocument(
			"target-disclosure",
			"Agent System Architecture & Trusted Disclosure Protocol",
			"Research / Protocol",
			"核心聚焦可信披露协议的隐私边界、对外数据可信度与协议评测基准",
			"",
			"",
			now.Add(-24*time.Hour).UnixMilli(),
			"",
		),
	}
	// Add 30 realistic distractors sharing the common bigram "协议" (protocol) in verbose snippets.
	for i := 0; i < 30; i++ {
		docs = append(docs, NewDocument(
			fmt.Sprintf("distractor-proto-%02d", i),
			fmt.Sprintf("传输协议与网关配置检查 #%d", i),
			"Infra",
			"排查 HTTP/2 协议握手超时与代理协议转发参数，记录常规网关日志、连接池统计与心跳协议状态，更新默认超时参数并验证健康检查。",
			"",
			"",
			now.Add(-time.Duration(i)*time.Minute).UnixMilli(),
			"working",
		))
	}

	ranked := Rank("可信披露协议", docs, now, evalSynonyms)
	if docs[ranked[0].Index()].ID() != "target-disclosure" {
		t.Fatalf("expected target-disclosure #1 ahead of common-'协议' distractors, got %s (score %.3f vs %.3f)",
			docs[ranked[0].Index()].ID(), ranked[0].Score(), ranked[1].Score())
	}
	if ranked[0].Score() <= ranked[1].Score()*1.8 {
		t.Fatalf("expected strong BM25F separation via rare bigram IDF, got top1=%.3f top2=%.3f", ranked[0].Score(), ranked[1].Score())
	}
}

func TestEnrichTermsPrioritizesHighSignalAndCJKSegments(t *testing.T) {
	terms := EnrichTerms("the PR 35300 fallback provider", 4)
	if !slices.Contains(terms, "35300") || !slices.Contains(terms, "fallback") || !slices.Contains(terms, "provider") {
		t.Fatalf("expected high-signal tokens in EnrichTerms, got %v", terms)
	}
	if slices.Contains(terms, "the") {
		t.Fatalf("expected English stopword filtered out, got %v", terms)
	}

	cjkTerms := EnrichTerms("可信披露协议", 4)
	if !slices.Contains(cjkTerms, "可信") || !slices.Contains(cjkTerms, "披露") || !slices.Contains(cjkTerms, "协议") {
		t.Fatalf("expected non-overlapping CJK bigrams in EnrichTerms, got %v", cjkTerms)
	}
}

func TestBM25FEdgeCasesAndReviewRegressions(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	// 1. Alphanumeric identifiers (k8s, a2a, i18n) must stay intact as whole tokens, not degrade to bare digits.
	docsAlphaNum := []Document{
		NewDocument("d-8", "Chapter 8 overview", "", "Release 8 notes", "", "", now.UnixMilli(), ""),
		NewDocument("d-k8s", "Kubernetes k8s cluster", "", "i18n and a2a routing", "", "", now.UnixMilli(), ""),
	}
	rK8s := Rank("k8s", docsAlphaNum, now, evalSynonyms)
	if docsAlphaNum[rK8s[0].Index()].ID() != "d-k8s" || rK8s[1].Score() != 0 {
		t.Fatalf("k8s query failed or falsely matched bare digit '8': %+v", rK8s)
	}

	// 2. Japanese prolonged sound mark U+30FC keeps katakana words intact ("メール" != unrelated "メ"+"ル").
	docsJP := []Document{
		NewDocument("jp-noise", "メモとビル確認", "", "メニューのビル設定", "", "", now.UnixMilli(), ""),
		NewDocument("jp-mail", "メール送信エラー調査", "", "受信メールの添付ファイル", "", "", now.UnixMilli(), ""),
	}
	rJP := Rank("メール", docsJP, now, evalSynonyms)
	if docsJP[rJP[0].Index()].ID() != "jp-mail" || rJP[1].Score() != 0 {
		t.Fatalf("Japanese prolonged sound mark split 'メール' into loose unigrams: %+v", rJP)
	}

	// 3. Single-character Latin & standalone emoji queries still recall exact matches.
	docsSingle := []Document{
		NewDocument("d-r", "R programming guide", "", "statistical analysis", "", "", now.UnixMilli(), ""),
		NewDocument("d-go", "Go service notes", "", "backend workers", "", "", now.UnixMilli(), ""),
		NewDocument("d-emoji", "🚀 Launch checklist", "", "final checks", "", "", now.UnixMilli(), ""),
	}
	rSingle := Rank("R", docsSingle, now, evalSynonyms)
	if docsSingle[rSingle[0].Index()].ID() != "d-r" || rSingle[0].Score() <= 0 {
		t.Fatalf("single-char query 'R' failed to recall d-r: %+v", rSingle)
	}
	rEmoji := Rank("🚀", docsSingle, now, evalSynonyms)
	if docsSingle[rEmoji[0].Index()].ID() != "d-emoji" || rEmoji[0].Score() <= 0 {
		t.Fatalf("standalone emoji query '🚀' failed to recall d-emoji: %+v", rEmoji)
	}

	// 4. Accented Unicode letters count as word characters in boundary matching ("cafe" != "café").
	if HasBoundaryTerm("café menu", "cafe") {
		t.Fatalf("expected 'cafe' not to boundary-match inside 'café'")
	}
	if !HasBoundaryTerm("cafe menu", "cafe") {
		t.Fatalf("expected 'cafe' to boundary-match whole word 'cafe'")
	}

	// 5. Overlapping prefixes ("deploy deployment"): exact "deployment" must not lose to approximate "deployments".
	docsPrefix := []Document{
		NewDocument("exact", "deployment guide", "", "", "", "", now.UnixMilli(), ""),
		NewDocument("approx", "deployments guide", "", "", "", "", now.UnixMilli(), ""),
	}
	rPrefix := Rank("deploy deployment", docsPrefix, now, evalSynonyms)
	if docsPrefix[rPrefix[0].Index()].ID() != "exact" {
		t.Fatalf("approximate 'deployments' outranked exact 'deployment': exact=%.3f approx=%.3f",
			rPrefix[1].Score(), rPrefix[0].Score())
	}

	// 6. CamelCase compounds must not double-count prefix hits ("SearchingIndex" scores same as "searching index",
	// and "SearchIndex" never outranks exact word-boundary "search index").
	docsCamel := []Document{
		NewDocument("camel", "SearchingIndex", "", "", "", "", now.UnixMilli(), ""),
		NewDocument("plain", "searching index", "", "", "", "", now.UnixMilli(), ""),
	}
	rCamel := Rank("search", docsCamel, now, evalSynonyms)
	if rCamel[0].Score() > rCamel[1].Score()*1.01 {
		t.Fatalf("camelCase compound double-counted prefix match: %s=%.3f vs %s=%.3f",
			docsCamel[rCamel[0].Index()].ID(), rCamel[0].Score(),
			docsCamel[rCamel[1].Index()].ID(), rCamel[1].Score())
	}

	// 7. sortResults satisfies strict weak ordering (transitivity) across close score buckets.
	closeDocs := []Document{
		NewDocument("A", "", "", "", "", "", 100, ""),
		NewDocument("B", "", "", "", "", "", 200, ""),
		NewDocument("C", "", "", "", "", "", 50, ""),
	}
	res := []Result{
		{index: 0, score: 1.0000000, updatedMS: 100},
		{index: 1, score: 1.0000008, updatedMS: 200},
		{index: 2, score: 1.0000016, updatedMS: 50},
	}
	sortResults(res, closeDocs)
	if closeDocs[res[0].Index()].ID() != "C" || closeDocs[res[1].Index()].ID() != "B" || closeDocs[res[2].Index()].ID() != "A" {
		t.Fatalf("expected strict bucket ordering C > B > A, got %+v", res)
	}
}

// TestBM25FSessionRecallEval evaluates Recall@1, Recall@3, and MRR across a
// bilingual (English, CJK, mixed code/PR/worktree) benchmark corpus with
// realistic distractors so ranking regressions fail CI deterministically.
func TestBM25FSessionRecallEval(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	corpus := []Document{
		NewDocument(
			"s-fallback-pr",
			"Composite Fallback Provider Implementation",
			"Core / Models",
			"PR #35300 adds kind=fallback composite providers with single-request degradation and chain probes",
			"/repo/persona feat/35284-fallback-provider",
			"",
			now.Add(-12*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-disclosure-proto",
			"Agent Trusted Disclosure Protocol Design",
			"Architecture",
			"探讨个人超级 agent 之间的可信披露协议、隐私信息边界和评测标准",
			"/docs/agent-arch-trusted-disclosure",
			"",
			now.Add(-36*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-dynamic-effort",
			"Dynamic Effort Routing by Task Complexity",
			"Core / Assistant",
			"规划阶段用 max，日常开发执行用 high，rebase 和 diff 机械活降到 low",
			"/repo/persona feat/dynamic-effort",
			"",
			now.Add(-6*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-k8s-ingress",
			"General Infrastructure Notes",
			"Ops",
			"Discussed kubernetes ingress TLS renewal and cert-manager webhook timeout",
			"/ops/clusters/prod",
			"",
			now.Add(-72*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-camel-search",
			"Chat Index Refactor",
			"Core / DB",
			"Updated SearchAssistantItemsAny and query planner benchmark for PostgreSQL",
			"/repo/persona/server/internal/db",
			"",
			now.Add(-18*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-deploy-sign",
			"Signed Node Package Publishing",
			"Release",
			"自动化打包签名发布流程与蓝绿切换脚本检查",
			"/repo/persona/scripts/release",
			"",
			now.Add(-24*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-voice-meeting",
			"晚间夜谈录音整理与摘要",
			"Notes / Meetings",
			"三段录音合计五小时，提炼多机有线网络、BM25 召回与团队 AI 化步骤",
			"/notes/recordings",
			"",
			now.Add(-4*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-http-gate",
			"Model HTTP Rate-Limit Gate Normalization",
			"Core / AI",
			"Fixed per-model HTTP gate keys so a 429 on one model never blocks sibling models on the same gateway",
			"/repo/persona fix/35265-model-resilience",
			"",
			now.Add(-15*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-ios-swipe",
			"iOS Interactive Back-Swipe Hang Repro",
			"Mobile / iOS",
			"Diagnosed navigation gesture deadlock on UINavigationController pop transition",
			"/repo/persona/ios",
			"",
			now.Add(-90*time.Hour).UnixMilli(),
			"",
		),
		NewDocument(
			"s-productize-loop",
			"OSS Productize Loop Pipeline",
			"Automation",
			"Automated productize release loop checking status, priority, and weekly protocol sync",
			"/workspace/productize-loop",
			"",
			now.Add(-1*time.Hour).UnixMilli(),
			"working",
		),
	}
	// Add 40 noisy background sessions to ensure IDF and length normalization hold at realistic density.
	for i := 0; i < 40; i++ {
		corpus = append(corpus, NewDocument(
			fmt.Sprintf("s-bg-%02d", i),
			fmt.Sprintf("Daily Build & Protocol Health Check #%d", i),
			"Ops / Routine",
			"Checked routine build logs, CI status, git branch sync, and standard HTTP protocol heartbeat across worker nodes.",
			fmt.Sprintf("/workspace/routine-%02d", i),
			"",
			now.Add(-time.Duration(i+1)*time.Minute).UnixMilli(),
			"",
		))
	}

	cases := []struct {
		query  string
		wantID string
	}{
		{query: "PR 35300 fallback", wantID: "s-fallback-pr"},
		{query: "fallback provider", wantID: "s-fallback-pr"},
		{query: "可信披露协议", wantID: "s-disclosure-proto"},
		{query: "rebase diff low effort", wantID: "s-dynamic-effort"},
		{query: "cert-manager webhook", wantID: "s-k8s-ingress"},
		{query: "kubern", wantID: "s-k8s-ingress"}, // prefix match >= 4 chars
		{query: "search assistant items any", wantID: "s-camel-search"},
		{query: "打包签名", wantID: "s-deploy-sign"},
		{query: "录音 BM25 召回", wantID: "s-voice-meeting"},
		{query: "429 sibling models gate", wantID: "s-http-gate"},
		{query: "back-swipe deadlock", wantID: "s-ios-swipe"},
		{query: "release 蓝绿切换", wantID: "s-deploy-sign"},
	}

	hitsAt1 := 0
	hitsAt3 := 0
	mrrSum := 0.0

	for _, tc := range cases {
		ranked := Rank(tc.query, corpus, now, evalSynonyms)
		pos := -1
		for idx, item := range ranked {
			if corpus[item.Index()].ID() == tc.wantID && item.Score() > 0 {
				pos = idx + 1
				break
			}
		}
		if pos == -1 {
			t.Errorf("query %q: target %s not recalled with positive score (top1=%s score=%.3f)",
				tc.query, tc.wantID, corpus[ranked[0].Index()].ID(), ranked[0].Score())
			continue
		}
		if pos == 1 {
			hitsAt1++
		}
		if pos <= 3 {
			hitsAt3++
		}
		mrrSum += 1.0 / float64(pos)
		if pos > 1 {
			t.Logf("query %q: target %s ranked #%d (top1=%s score=%.3f vs target=%.3f)",
				tc.query, tc.wantID, pos, corpus[ranked[0].Index()].ID(), ranked[0].Score(), ranked[pos-1].Score())
		}
	}

	recall1 := float64(hitsAt1) / float64(len(cases))
	recall3 := float64(hitsAt3) / float64(len(cases))
	mrr := mrrSum / float64(len(cases))
	t.Logf("BM25F eval (%d queries, %d docs): Recall@1=%.3f Recall@3=%.3f MRR=%.3f",
		len(cases), len(corpus), recall1, recall3, mrr)

	if recall1 < 0.90 {
		t.Fatalf("Recall@1 = %.3f, want >= 0.90", recall1)
	}
	if recall3 < 1.0 {
		t.Fatalf("Recall@3 = %.3f, want 1.00", recall3)
	}
	if mrr < 0.93 {
		t.Fatalf("MRR = %.3f, want >= 0.93", mrr)
	}
}

func BenchmarkBM25FRank1000(b *testing.B) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	docs := make([]Document, 1000)
	for i := range docs {
		docs[i] = NewDocument(
			fmt.Sprintf("s:node-%d/sess-%04d", i%4, i),
			fmt.Sprintf("Session %d: API gateway fallback routing and 可信协议检查", i),
			fmt.Sprintf("Workstation / Project-%d", i%10),
			"Investigated rate limiting, fallback provider chain probes, transcript indexing, and BM25 session recall performance across nodes.",
			fmt.Sprintf("/workspace/repo-%d feat/task-%d", i%8, i),
			"codex working",
			now.Add(-time.Duration(i)*time.Minute).UnixMilli(),
			"idle",
		)
	}
	docs[777] = NewDocument(
		"s:node-1/sess-0777",
		"Composite Fallback Provider PR #35300",
		"Workstation / Project-7",
		"可信披露协议与 BM25F 多字段召回评测基准",
		"/workspace/repo-1 feat/task-777",
		"codex working",
		now.Add(-777*time.Minute).UnixMilli(),
		"idle",
	)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ranked := Rank("PR 35300 可信披露协议 fallback", docs, now, evalSynonyms)
		if len(ranked) != 1000 {
			b.Fatalf("unexpected len %d", len(ranked))
		}
	}
}
