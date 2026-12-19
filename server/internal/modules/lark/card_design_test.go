package lark

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// optionTag unwraps a table data_type:"options" cell (an array of tag objects) and returns its
// single tag map.
func optionTag(t *testing.T, row map[string]any, key string) map[string]any {
	t.Helper()
	raw, ok := row[key].([]any)
	if !ok {
		t.Fatalf("options cell %q is %T, want []any", key, row[key])
	}
	if len(raw) != 1 {
		t.Fatalf("options cell %q has %d tags, want 1", key, len(raw))
	}
	tag, ok := raw[0].(map[string]any)
	if !ok {
		t.Fatalf("options tag is %T", raw[0])
	}
	return tag
}

func TestMaskEmails(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"contact alice@example.com please", "contact [email] please"},
		{"a.b+tag@sub.example.org", "[email]"},
		{"two: a@example.com and b@example.net", "two: [email] and [email]"},
		{"no address here", "no address here"},
		{"", ""},
		{"not an email: alice@", "not an email: alice@"},
		// The masked placeholder must not itself match the EMAIL_ADDRESS detector shape.
		{"x@example.com", "[email]"},
	}
	for _, tc := range cases {
		if got := maskEmails(tc.in); got != tc.want {
			t.Errorf("maskEmails(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if strings.Contains(maskEmails("reach me at owner@example.com"), "@") {
		t.Fatal("masked text still contains an @ address pattern")
	}
}

func TestClipCardTitleRunesAndMasking(t *testing.T) {
	long := strings.Repeat("标", 40)
	got := clipCardTitle(long)
	if r := []rune(got); len(r) > cardTitleRunes {
		t.Fatalf("clipCardTitle length = %d runes, want <= %d (%q)", len(r), cardTitleRunes, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("clipped title should carry an ellipsis: %q", got)
	}
	withEmail := clipCardTitle("联系 alice@example.com 看看")
	if strings.Contains(withEmail, "example.com") {
		t.Fatalf("title email not masked: %q", withEmail)
	}
}

func TestCardStatusColorAndLabel(t *testing.T) {
	cases := map[string]string{
		cardLevelError:  botcard.Red,
		cardLevelAction: botcard.Orange,
		cardLevelInfo:   botcard.Blue,
		cardLevelDone:   botcard.Green,
		cardLevelSilent: botcard.Grey,
		"unknown":       botcard.Blue,
	}
	for level, want := range cases {
		if got := cardStatusColor(level); got != want {
			t.Errorf("cardStatusColor(%q) = %q, want %q", level, got, want)
		}
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		for _, level := range []string{cardLevelError, cardLevelAction, cardLevelInfo, cardLevelDone, cardLevelSilent} {
			label := cardStatusLabel(l, level)
			if strings.TrimSpace(label) == "" || strings.Contains(label, "task_status_") {
				t.Errorf("cardStatusLabel(%s,%s) unresolved: %q", l, level, label)
			}
		}
	}
	if got := taskResultLevel("## 报告\n\n一切正常"); got != cardLevelDone {
		t.Errorf("normal answer level = %s, want done", got)
	}
	if got := taskResultLevel("API Error: upstream 503"); got != cardLevelAction {
		t.Errorf("API Error level = %s, want action", got)
	}
	if got := taskResultLevel("失败：抓取超时"); got != cardLevelError {
		t.Errorf("Chinese failure level = %s, want error", got)
	}
	if got := cardHeaderLevel([]string{cardLevelDone, cardLevelAction, cardLevelDone}); got != cardLevelAction {
		t.Errorf("header level with action = %s, want action", got)
	}
	if got := cardHeaderLevel([]string{cardLevelDone, cardLevelError, cardLevelAction}); got != cardLevelError {
		t.Errorf("header level with error = %s, want error", got)
	}
	if got := cardHeaderLevel([]string{cardLevelDone, cardLevelDone}); got != cardLevelInfo {
		t.Errorf("all-done header level = %s, want info", got)
	}
}

// canonicalTaskResultInput is the fixed, deterministic projection used by the golden and
// structural tests.
func canonicalTaskResultInput() taskResultInput {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	return taskResultInput{
		lang:  i18n.En,
		now:   now,
		title: i18n.T(i18n.En, "assistant-feishu_cards.task_digest_title") + " · 3",
		tag:   i18n.T(i18n.En, "assistant-feishu_cards.task_result_tag"),
		total: 3,
		entries: []taskResultEntry{
			{level: cardLevelDone, title: "日历检查：今天无新会议", link: "https://hub.example/persona/task1", machine: "mac", at: now.Add(-2 * time.Minute),
				answer: "## 详细结论\n\n今天没有新会议。\n\n- 要点甲\n- 要点乙"},
			{level: cardLevelAction, title: "周会备稿", link: "https://hub.example/persona/task1", machine: "linux-runner", at: now.Add(-30 * time.Minute),
				answer: "API Error: upstream timeout"},
			{level: cardLevelError, title: "失败的抓取", link: "https://hub.example/persona/task1", machine: "win-pc", at: now.Add(-2 * time.Hour),
				answer: "Traceback (most recent call last):\npanic: boom"},
		},
		primary: botcard.Btn("Reply / continue", botcard.Primary, map[string]any{
			"a": "switch", "k": targetPersona, "m": "mac", "s": "task1", "t": "定时任务「周会备稿」",
		}),
		page: botcard.PageBtn("Open the conversation", "https://hub.example/persona/task1"),
	}
}

func TestTaskResultCardStructureAndBudgets(t *testing.T) {
	card, fallback := taskResultCard(canonicalTaskResultInput())
	raw := card.JSON()

	if err := botcard.ValidateCardNesting(raw); err != nil {
		t.Fatalf("taskResultCard nesting invalid: %v\n%s", err, raw)
	}
	if n := botcard.CountComponents(card.Body.Elements); n > botcard.MaxFeishuCardComponents {
		t.Fatalf("components = %d > %d", n, botcard.MaxFeishuCardComponents)
	}
	if len(raw) > answerCardMaxBytes {
		t.Fatalf("card JSON = %d bytes > budget %d", len(raw), answerCardMaxBytes)
	}
	if strings.TrimSpace(fallback) == "" {
		t.Fatal("plain-text fallback is empty")
	}

	var root struct {
		Header struct {
			Template string `json:"template"`
			Title    struct {
				Content string `json:"content"`
			} `json:"title"`
			TextTagList []map[string]any `json:"text_tag_list"`
		} `json:"header"`
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		t.Fatalf("unmarshal card: %v", err)
	}
	if root.Header.Title.Content != "Scheduled task results · 3" {
		t.Fatalf("header title = %q", root.Header.Title.Content)
	}
	// Worst row is error -> red priority header and a red header tag.
	if root.Header.Template != botcard.Red {
		t.Fatalf("header template = %q, want red", root.Header.Template)
	}
	if len(root.Header.TextTagList) != 1 || root.Header.TextTagList[0]["color"] != botcard.Red {
		t.Fatalf("header tags = %v, want one red tag", root.Header.TextTagList)
	}

	// Find the root table and assert columns/options/links/page_size.
	var table map[string]any
	var panels int
	var buttonRow map[string]any
	for _, el := range root.Body.Elements {
		switch el["tag"] {
		case "table":
			table = el
		case "collapsible_panel":
			panels++
		case "column_set":
			if _, ok := el["columns"]; ok {
				// The action row is the last flowing column_set carrying buttons; metric rows are weighted.
				if flex, _ := el["flex_mode"].(string); flex == "flow" {
					buttonRow = el
				}
			}
		}
	}
	if table == nil {
		t.Fatalf("taskResultCard missing root table:\n%s", raw)
	}
	if table["page_size"] != float64(3) {
		t.Fatalf("table page_size = %v, want 3", table["page_size"])
	}
	cols := table["columns"].([]any)
	if cols[0].(map[string]any)["data_type"] != "options" {
		t.Fatalf("status column not options: %v", cols[0])
	}
	rows := table["rows"].([]any)
	if len(rows) != 3 {
		t.Fatalf("table rows = %d, want 3", len(rows))
	}
	row0 := rows[0].(map[string]any)
	status0 := optionTag(t, row0, "status")
	if status0["text"] != "Done" || status0["color"] != "green" {
		t.Fatalf("row0 status = %v, want Done/green", status0)
	}
	row2 := rows[2].(map[string]any)
	status2 := optionTag(t, row2, "status")
	if status2["color"] != "red" {
		t.Fatalf("row2 status color = %v, want red", status2)
	}
	title0 := row0["title"].(string)
	if !strings.Contains(title0, "[日历检查：今天无新会议](https://hub.example/persona/task1)") {
		t.Fatalf("row0 title link not preserved: %q", title0)
	}
	when0 := row0["when"].(string)
	if !strings.Contains(when0, "mac · 11:58") {
		t.Fatalf("row0 machine·time cell = %q", when0)
	}
	when2 := row2["when"].(string)
	if !strings.Contains(when2, "win-pc · 10:00") {
		t.Fatalf("row2 machine·time cell = %q", when2)
	}

	// One folded panel per row carrying the FULL answer (the 260+ marker style content is present).
	if panels != 3 {
		t.Fatalf("panels = %d, want 3", panels)
	}
	// B2: panel header titles are stable bold Markdown (no <text_tag> in the panel header); the
	// status color is carried by the root table's options tags.
	if strings.Contains(raw, "<text_tag") {
		t.Fatalf("taskResultCard must not embed <text_tag> in panel titles:\n%s", raw)
	}
	if want := "**Done** · 日历检查：今天无新会议"; !strings.Contains(raw, want) {
		t.Fatalf("panel title missing stable bold form %q:\n%s", want, raw)
	}
	for _, want := range []string{"今天没有新会议", "要点甲", "API Error: upstream timeout", "Traceback"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("taskResultCard missing full-answer content %q:\n%s", want, raw)
		}
	}

	// Separated action row: primary switch callback + PageBtn open_url.
	if buttonRow == nil {
		t.Fatalf("missing separated action button row:\n%s", raw)
	}
	rowJSON, _ := json.Marshal(buttonRow)
	rowStr := string(rowJSON)
	if !strings.Contains(rowStr, `"a":"switch"`) || !strings.Contains(rowStr, `"m":"mac"`) || !strings.Contains(rowStr, `"s":"task1"`) {
		t.Fatalf("action row missing switch callback: %s", rowStr)
	}
	if !strings.Contains(rowStr, "https://hub.example/persona/task1") {
		t.Fatalf("action row missing PageBtn deep link: %s", rowStr)
	}
}

func TestTaskResultCardDegradesUnderHugeAnswers(t *testing.T) {
	in := canonicalTaskResultInput()
	in.entries = nil
	for i := 0; i < 8; i++ {
		in.entries = append(in.entries, taskResultEntry{
			level:   cardLevelDone,
			title:   "超长运行",
			link:    "https://hub.example/persona/task-big",
			machine: "mac",
			at:      in.now.Add(-time.Duration(i+1) * time.Minute),
			answer:  strings.Repeat("详", 20000) + "\n\n结论尾标记-" + string(rune('A'+i)),
		})
	}
	card, _ := taskResultCard(in)
	raw := card.JSON()
	if len(raw) > answerCardMaxBytes {
		t.Fatalf("degraded card = %d bytes > %d", len(raw), answerCardMaxBytes)
	}
	if n := botcard.CountComponents(card.Body.Elements); n > botcard.MaxFeishuCardComponents {
		t.Fatalf("components = %d > %d", n, botcard.MaxFeishuCardComponents)
	}
	if err := botcard.ValidateCardNesting(raw); err != nil {
		t.Fatalf("degraded card nesting invalid: %v", err)
	}
	if !strings.Contains(raw, `"tag":"table"`) {
		t.Fatalf("degraded card must keep the root table:\n%s", raw)
	}
	// All eight status option tags survive in the table.
	if got := strings.Count(raw, `"color":"green"`); got < 8 {
		t.Fatalf("green option tags = %d, want >= 8", got)
	}
}

func TestTaskResultCardEmptyEntries(t *testing.T) {
	in := taskResultInput{lang: i18n.En, now: time.Now(), title: "Scheduled task results · 0", total: 0}
	card, fallback := taskResultCard(in)
	if card == nil {
		t.Fatal("nil card for empty input")
	}
	if err := botcard.ValidateCardNesting(card.JSON()); err != nil {
		t.Fatalf("empty card nesting invalid: %v", err)
	}
	if strings.TrimSpace(fallback) == "" {
		t.Fatal("empty fallback should still carry the title/conclusion")
	}
}

func TestSensitiveFallbackCardAllLangs(t *testing.T) {
	link := "https://hub.example"
	zhCard, zhFB := sensitiveFallbackCard(i18n.ZhHans, link)
	zhRaw := zhCard.JSON()
	wantNotice := i18n.T(i18n.ZhHans, "assistant-feishu_cards.sensitive_card_notice")
	if wantNotice != "内容含敏感信息，请到 Persona/App 查看" {
		t.Fatalf("zh notice changed: %q", wantNotice)
	}
	if !strings.Contains(zhRaw, wantNotice) {
		t.Fatalf("zh fallback card missing exact notice:\n%s", zhRaw)
	}
	if !strings.Contains(zhRaw, link) {
		t.Fatalf("zh fallback card missing deep link %q:\n%s", link, zhRaw)
	}
	if err := botcard.ValidateCardNesting(zhRaw); err != nil {
		t.Fatalf("zh fallback nesting invalid: %v", err)
	}
	if !strings.Contains(zhFB, wantNotice) {
		t.Fatalf("zh fallback text missing notice: %q", zhFB)
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.Ja} {
		c, _ := sensitiveFallbackCard(l, link)
		raw := c.JSON()
		notice := i18n.T(l, "assistant-feishu_cards.sensitive_card_notice")
		if !strings.Contains(raw, notice) || !strings.Contains(raw, "Persona") {
			t.Fatalf("%s fallback missing localized Persona notice:\n%s", l, raw)
		}
	}
	// An invalid link yields a notice-only card (no button, no unsafe URL).
	c, _ := sensitiveFallbackCard(i18n.En, "javascript:alert(1)")
	if strings.Contains(c.JSON(), "javascript:") {
		t.Fatalf("sensitive fallback emitted unsafe URL:\n%s", c.JSON())
	}
}

// TestTaskResultCardGolden pins the canonical English taskResultCard layout byte-for-byte. Set
// UPDATE_GOLDEN=1 to regenerate after an intentional design change.
func TestTaskResultCardGolden(t *testing.T) {
	const path = "testdata/task_result_card.golden.json"
	goldenCard, _ := taskResultCard(canonicalTaskResultInput())
	got := goldenCard.JSON()
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with UPDATE_GOLDEN=1 to create)", path, err)
	}
	if got != string(want) {
		t.Fatalf("taskResultCard golden differs; set UPDATE_GOLDEN=1 and review the diff\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestTaskDigest230028Fallback reproduces the production rejection class end-to-end through the
// Layer task digest path: the first (full F1) card is refused with 230028 EMAIL_ADDRESS, and the
// send guard must post the deterministic content-free sensitive fallback card with the App link.
func TestTaskDigest230028Fallback(t *testing.T) {
	now := time.Unix(95_000, 0)
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			PublicURL: "https://hub.example", Features: FeishuFeatures{Main: true, Pushes: true}}, nil
	})
	posts := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		posts++
		if posts == 1 {
			return nil, &botcard.APIError{Op: "send", Code: 230028,
				Msg: "The messages do NOT pass the audit, ext=contain sensitive data: EMAIL_ADDRESS"}
		}
		return map[string]any{"message_id": "om_safe_" + string(rune('0'+posts))}, nil
	})
	s := newTestService(t, f)
	s.chans.now = func() time.Time { return now }
	s.lang = string(i18n.En)
	layer := s.layer

	to := taskMirrorRef("mac", "pii-task", "含邮箱任务")
	turn := taskTurn("联系邮箱", "结果里有地址 alice@example.com 请查收", "turn-pii-1")
	layer.TaskDigestMirror(context.Background(), to, turn)

	params := f.appParams(AppFeishu, FeishuPost)
	if len(params) != 2 {
		t.Fatalf("FeishuPost calls = %d, want 2 (original + sensitive fallback)", len(params))
	}
	firstCard, _ := params[0]["card"].(string)
	if !strings.Contains(firstCard, "alice@example.com") {
		t.Fatalf("first card should be the rejected PII-bearing F1 card:\n%s", firstCard)
	}
	safeCard, _ := params[1]["card"].(string)
	notice := i18n.T(i18n.En, "assistant-feishu_cards.sensitive_card_notice")
	if !strings.Contains(safeCard, notice) {
		t.Fatalf("fallback card missing sensitive notice:\n%s", safeCard)
	}
	if strings.Contains(safeCard, "alice@example.com") {
		t.Fatalf("fallback card leaked the original email:\n%s", safeCard)
	}
	if !strings.Contains(safeCard, "https://hub.example") {
		t.Fatalf("fallback card missing App deep link:\n%s", safeCard)
	}
	if err := botcard.ValidateCardNesting(safeCard); err != nil {
		t.Fatalf("fallback card nesting invalid: %v\n%s", err, safeCard)
	}
}

// TestTaskDigestSummaryMasksEmailInCallbackLabel pins B3③: the switch callback's "t" value is
// part of the audited card JSON, so an email in the task label must be masked in the summary card.
func TestTaskDigestSummaryMasksEmailInCallbackLabel(t *testing.T) {
	now := time.Unix(96_000, 0)
	s, f := digestTestService(t, &now)
	layer := s.layer
	to := taskMirrorRef("mac", "pii-label-task", "任务联系 alice@example.com")

	layer.TaskDigestMirror(context.Background(), to, taskTurn("第一次", "结果一", "turn-label-1"))
	now = now.Add(time.Minute)
	layer.TaskDigestMirror(context.Background(), to, taskTurn("第二次", "结果二", "turn-label-2"))

	updates := f.appParams(AppFeishu, FeishuUpdateCard)
	if len(updates) != 1 {
		t.Fatalf("expected 1 summary update, got %d", len(updates))
	}
	summaryCard, _ := updates[0]["card"].(string)
	if strings.Contains(summaryCard, "alice@example.com") {
		t.Fatalf("summary callback label leaked the raw email:\n%s", summaryCard)
	}
	if !strings.Contains(summaryCard, `"t":"任务联系 [email]"`) {
		t.Fatalf("callback t should carry the masked label:\n%s", summaryCard)
	}
}

// markdownTableFixture is a small GFM table whose header carries marker so a test can tell tables apart.
func markdownTableFixture(marker string) string {
	return "| Metric " + marker + " | Value |\n| --- | --- |\n| rows" + marker + " | 42 |\n"
}

func TestLimitMarkdownTablesBudget(t *testing.T) {
	md := markdownTableFixture("A") + "\n\n prose \n\n" + markdownTableFixture("B") + "\n\n" + markdownTableFixture("C")
	if n := botcard.CountMarkdownTables(md); n != 3 {
		t.Fatalf("CountMarkdownTables = %d, want 3", n)
	}

	// First table kept, the other two deterministically converted to bullet fallback text.
	out, kept := botcard.LimitMarkdownTables(md, 1)
	if kept != 1 || botcard.CountMarkdownTables(out) != 1 {
		t.Fatalf("LimitMarkdownTables kept=%d tables=%d, want 1/1:\n%s", kept, botcard.CountMarkdownTables(out), out)
	}
	if !strings.Contains(out, "Metric A") {
		t.Fatalf("the first table must survive verbatim:\n%s", out)
	}
	for _, marker := range []string{"B", "C"} {
		if strings.Contains(out, "Metric "+marker+" |") {
			t.Fatalf("table %s must be converted, not kept as pipe table:\n%s", marker, out)
		}
		if !strings.Contains(out, "Metric "+marker+"：rows"+marker) {
			t.Fatalf("converted table %s must keep its rows as bullets:\n%s", marker, out)
		}
	}

	// maxTables 0 converts every table; negative disables the limit.
	if out0, kept0 := botcard.LimitMarkdownTables(md, 0); kept0 != 0 || botcard.CountMarkdownTables(out0) != 0 {
		t.Fatalf("max 0: kept=%d tables=%d", kept0, botcard.CountMarkdownTables(out0))
	}
	if outAll, keptAll := botcard.LimitMarkdownTables(md, -1); keptAll != 3 || outAll != md {
		t.Fatalf("negative limit must leave markdown untouched: kept=%d", keptAll)
	}

	// Tables inside fenced code are not card tables.
	fenced := "```\n" + markdownTableFixture("F") + "```\n"
	if n := botcard.CountMarkdownTables(fenced); n != 0 {
		t.Fatalf("fenced table counted = %d, want 0", n)
	}
	if out, kept := botcard.LimitMarkdownTables(fenced, 0); kept != 0 || out != fenced {
		t.Fatalf("fenced code must be untouched: kept=%d", kept)
	}
}

// collectMarkdownContents gathers every markdown component's content string from a card JSON tree.
func collectMarkdownContents(v any, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		if tag, _ := x["tag"].(string); tag == "markdown" {
			if c, ok := x["content"].(string); ok {
				*out = append(*out, c)
			}
		}
		for _, child := range x {
			collectMarkdownContents(child, out)
		}
	case []any:
		for _, child := range x {
			collectMarkdownContents(child, out)
		}
	}
}

// countNativeTableBlocks counts tag=="table" elements in a card JSON tree.
func countNativeTableBlocks(v any) int {
	n := 0
	switch x := v.(type) {
	case map[string]any:
		if tag, _ := x["tag"].(string); tag == "table" {
			n++
		}
		for _, child := range x {
			n += countNativeTableBlocks(child)
		}
	case []any:
		for _, child := range x {
			n += countNativeTableBlocks(child)
		}
	}
	return n
}

// Regression for the 230099 card table limit: a digest card with one root table plus many tables
// inside panel answers must stay within botcard.MaxCardTables in total, converting overflow tables
// to bullets rather than asking Feishu to reject the whole card.
func TestTaskResultCardEnforcesDeterministicTableBudget(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	in := taskResultInput{
		lang: i18n.En, now: now, title: "Task digest · 8", tag: "Done", total: 8,
		primary: botcard.Btn("Continue", botcard.Primary, map[string]any{"a": "switch"}),
	}
	for i := 0; i < 8; i++ {
		answer := markdownTableFixture("1-"+strconv.Itoa(i)) + "\n" + markdownTableFixture("2-"+strconv.Itoa(i))
		in.entries = append(in.entries, taskResultEntry{
			level: cardLevelDone, title: "run " + strconv.Itoa(i), link: "https://hub.example/persona/task",
			machine: "mac", at: now.Add(-time.Duration(i+1) * time.Minute), answer: answer,
		})
	}

	card, _ := taskResultCard(in)
	raw := card.JSON()
	if err := botcard.ValidateCardNesting(raw); err != nil {
		t.Fatalf("table-budget card nesting invalid: %v\n%s", err, raw)
	}
	if len(raw) > answerCardMaxBytes {
		t.Fatalf("table-budget card = %d bytes > %d", len(raw), answerCardMaxBytes)
	}

	var tree any
	if err := json.Unmarshal([]byte(raw), &tree); err != nil {
		t.Fatal(err)
	}
	nativeTables := countNativeTableBlocks(tree)
	if nativeTables != 1 {
		t.Fatalf("native table blocks = %d, want exactly the root table", nativeTables)
	}
	var contents []string
	collectMarkdownContents(tree, &contents)
	panelTables := 0
	for _, c := range contents {
		panelTables += botcard.CountMarkdownTables(c)
	}
	if total := nativeTables + panelTables; total > botcard.MaxCardTables {
		t.Fatalf("total tables = %d (root %d + panel %d) > budget %d", total, nativeTables, panelTables, botcard.MaxCardTables)
	}
	// 16 panel tables in, at most MaxCardTables-1 = 4 may remain tables; the rest survive as bullets.
	if panelTables > botcard.MaxCardTables-1 {
		t.Fatalf("panel tables = %d > %d", panelTables, botcard.MaxCardTables-1)
	}
	if !strings.Contains(raw, "Metric 2-7：rows2-7") {
		t.Fatalf("overflow table rows should survive as bullet text:\n%s", raw)
	}
}

func TestTaskResultCardBudgetsPersonaCardTables(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	chart := "```persona-card\n" + `{"type":"stacked_bar","title":"Distribution","segments":[{"label":"A","value":1},{"label":"B","value":2}]}` + "\n```"
	in := taskResultInput{lang: i18n.En, now: now, title: "Task digest · 3", tag: "Done", total: 3}
	for i := 0; i < 3; i++ {
		in.entries = append(in.entries, taskResultEntry{
			level: cardLevelDone, title: "run " + strconv.Itoa(i), link: "https://hub.example/persona/task",
			machine: "mac", at: now.Add(-time.Duration(i+1) * time.Minute), answer: chart + "\n\n" + chart,
		})
	}
	card, _ := taskResultCard(in)
	raw := card.JSON()
	var tree any
	if err := json.Unmarshal([]byte(raw), &tree); err != nil {
		t.Fatal(err)
	}
	nativeTables := countNativeTableBlocks(tree)
	var contents []string
	collectMarkdownContents(tree, &contents)
	panelTables := 0
	for _, c := range contents {
		panelTables += botcard.CountMarkdownTables(c)
	}
	if total := nativeTables + panelTables; total > botcard.MaxCardTables {
		t.Fatalf("persona charts produced %d tables (root %d + panel %d) > %d\n%s", total, nativeTables, panelTables, botcard.MaxCardTables, raw)
	}
	if panelTables > botcard.MaxCardTables-1 {
		t.Fatalf("panel tables=%d, want at most %d", panelTables, botcard.MaxCardTables-1)
	}
}
