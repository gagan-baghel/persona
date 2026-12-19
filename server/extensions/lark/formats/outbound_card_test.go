package formats

import (
	"encoding/json"
	"strings"
	"testing"
)

func decodeTestCard(t *testing.T, raw string) map[string]any {
	t.Helper()
	var card map[string]any
	if err := json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatalf("invalid card JSON: %v\nraw: %s", err, raw)
	}
	return card
}

func cardElements(t *testing.T, card map[string]any) []map[string]any {
	t.Helper()
	body, ok := card["body"].(map[string]any)
	if !ok {
		t.Fatalf("missing card body: %#v", card)
	}
	rawEls, ok := body["elements"].([]any)
	if !ok {
		t.Fatalf("missing body.elements: %#v", body)
	}
	out := make([]map[string]any, 0, len(rawEls))
	for _, el := range rawEls {
		m, ok := el.(map[string]any)
		if !ok {
			t.Fatalf("non-object element: %#v", el)
		}
		out = append(out, m)
	}
	return out
}

func TestShouldRenderOutboundCard(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"plain short greeting", "hello", false},
		{"plain multi-line chat", "Line one\nLine two\nLine three", false},
		{"bare hyphen", "-", false},
		{"bare hash", "#", false},
		{"bare thematic break", "---", false},
		{"bare blockquote marker", "> ", false},
		{"plain text with bare url", "See https://example.com/status for details", false},
		{"shell globs with single star", "Check foo*.go and bar*.go", false},
		{"plain mention text", `<at user_id="ou_synthetic_1">Alice</at> please check`, false},
		{"leading mentions with h1 and plain paragraph", `<at user_id="ou_synthetic_1">Alice</at> <at user_id="ou_synthetic_2">Bob</at> # AI News v2` + "\n\nSummary paragraph without other markdown.", true},
		{"atx heading", "# Daily Summary\nAll green.", true},
		{"fenced code block", "```go\nfmt.Println(1)\n```", true},
		{"bullet list", "- Item A\n- Item B", true},
		{"ordered list", "1. First\n2. Second", true},
		{"blockquote", "> Important note", true},
		{"bold emphasis", "Status: **healthy**", true},
		{"cjk punctuation broken bold", "**空数据边界：**当前全部通过", true}, // i18n-ignore: CJK bold fixture
		{"inline code", "Run `go test ./...` locally", true},
		{"markdown link", "Review [PR #1](https://example.com/pr/1)", true},
		{"strikethrough", "Old ~~deprecated~~ path", true},
		{"gfm table", "| Name | State |\n| --- | --- |\n| api | ok |", true},
		{"thematic break with prose", "Part 1\n\n---\n\nPart 2", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msgType, content, err := MarshalOutboundMessage("bot", tc.text)
			if err != nil {
				t.Fatalf("MarshalOutboundMessage err = %v", err)
			}
			gotCard := msgType == "interactive"
			if gotCard != tc.want {
				t.Fatalf("msgType = %q (want card=%v), content = %s", msgType, tc.want, content)
			}
			if !gotCard && !strings.HasPrefix(content, `{"text":`) {
				t.Fatalf("plain fallback content = %q", content)
			}
		})
	}
}

func TestMarshalOutboundMessageUserIdentityAlwaysPlainText(t *testing.T) {
	md := "# Daily Report\n\n- **Status:** green\n- Link: [docs](https://example.com)"
	msgType, content, err := MarshalOutboundMessage("user", md)
	if err != nil {
		t.Fatalf("MarshalOutboundMessage(user) err = %v", err)
	}
	if msgType != "text" {
		t.Fatalf("user identity msgType = %q, want text", msgType)
	}
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		t.Fatalf("invalid text JSON: %v", err)
	}
	if payload.Text != md {
		t.Fatalf("user text mismatch: got %q, want %q", payload.Text, md)
	}
}

func TestRenderOutboundCardSkeletonAndHeadingPromotion(t *testing.T) {
	md := strings.Join([]string{
		"# Weekly Digest",
		"Intro paragraph with **bold** text.",
		"## Highlights",
		"- Shipped card rendering",
		"### Details",
		"More context here.",
		"#### **Already Bold Subheading**",
		"Trailing line.",
	}, "\n")

	raw, ok := renderOutboundCard(md, nil)
	if !ok {
		t.Fatal("renderOutboundCard returned ok=false, want true")
	}
	card := decodeTestCard(t, raw)

	if card["schema"] != "2.0" {
		t.Fatalf("schema = %v, want 2.0", card["schema"])
	}
	if _, hasHeader := card["header"]; hasHeader {
		t.Fatalf("minimalist card must omit colored header, got %#v", card["header"])
	}
	cfg, ok := card["config"].(map[string]any)
	if !ok || cfg["update_multi"] != true || cfg["width_mode"] != "fill" {
		t.Fatalf("config = %#v, want update_multi=true width_mode=fill", card["config"])
	}
	body := card["body"].(map[string]any)
	if body["direction"] != "vertical" {
		t.Fatalf("body.direction = %v, want vertical", body["direction"])
	}

	els := cardElements(t, card)
	if len(els) != 4 {
		t.Fatalf("len(elements) = %d, want 4: %#v", len(els), els)
	}
	if els[0]["tag"] != "markdown" || els[0]["text_size"] != "heading-2" || els[0]["content"] != "Weekly Digest" {
		t.Fatalf("element[0] = %#v", els[0])
	}
	if els[1]["tag"] != "markdown" || els[1]["content"] != "Intro paragraph with **bold** text." {
		t.Fatalf("element[1] = %#v", els[1])
	}
	if els[2]["tag"] != "markdown" || els[2]["text_size"] != "heading-2" || els[2]["content"] != "Highlights" {
		t.Fatalf("element[2] = %#v", els[2])
	}
	body3, _ := els[3]["content"].(string)
	if !strings.Contains(body3, "- Shipped card rendering") ||
		!strings.Contains(body3, "**Details**") ||
		!strings.Contains(body3, "**Already Bold Subheading**") ||
		strings.Contains(body3, "****") {
		t.Fatalf("element[3] content = %q", body3)
	}
	// No mentions and no metadata -> no orphan hr or footer.
	for _, el := range els {
		if el["tag"] == "hr" || el["text_size"] == "notation" {
			t.Fatalf("unexpected footer element when mentions/meta are absent: %#v", el)
		}
	}
}

func TestRenderOutboundCardPromotedHeadingCap(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 8; i++ {
		b.WriteString("## Section ")
		b.WriteByte(byte('0' + i))
		b.WriteString("\nParagraph ")
		b.WriteByte(byte('0' + i))
		b.WriteString(".\n\n")
	}
	raw, ok := renderOutboundCard(b.String(), nil)
	if !ok {
		t.Fatal("renderOutboundCard returned ok=false")
	}
	els := cardElements(t, decodeTestCard(t, raw))
	promoted := 0
	for _, el := range els {
		if el["text_size"] == "heading-2" {
			promoted++
		}
	}
	if promoted != maxPromotedCardHeadings {
		t.Fatalf("promoted headings = %d, want %d", promoted, maxPromotedCardHeadings)
	}
	lastContent, _ := els[len(els)-1]["content"].(string)
	if !strings.Contains(lastContent, "**Section 7**") || !strings.Contains(lastContent, "**Section 8**") {
		t.Fatalf("overflow headings should degrade to bold, got %q", lastContent)
	}
}

func TestRepairCardStrongPunctuation(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "cjk trailing colon inside bold",
			in:   "**空数据边界：**当前全部通过", // i18n-ignore: CJK bold fixture
			want: "**空数据边界**：当前全部通过", // i18n-ignore: CJK bold fixture
		},
		{
			name: "cjk both leading and trailing parens inside bold",
			in:   "说明**（重要）**后面继续", // i18n-ignore: CJK bold fixture
			want: "说明（**重要**）后面继续", // i18n-ignore: CJK bold fixture
		},
		{
			name: "ascii closing paren next to letter",
			in:   "**Title (12-05)**text",
			want: "**Title (12-05**)text",
		},
		{
			name: "multiple pairs on one line",
			in:   "**原因：**超时；**结论：**重试", // i18n-ignore: CJK bold fixture
			want: "**原因**：超时；**结论**：重试", // i18n-ignore: CJK bold fixture
		},
		{
			name: "already valid bold stays unchanged",
			in:   "**Label:** text and **粗体** 正文", // i18n-ignore: CJK bold fixture
			want: "**Label:** text and **粗体** 正文", // i18n-ignore: CJK bold fixture
		},
		{
			name: "inline code inside bold preserves code span",
			in:   "**用 `go test`：**已通过", // i18n-ignore: CJK bold fixture
			want: "**用 `go test`**：已通过", // i18n-ignore: CJK bold fixture
		},
		{
			name: "fenced code block stays untouched",
			in:   "```\n**空数据边界：**当前\n```", // i18n-ignore: CJK bold fixture
			want: "```\n**空数据边界：**当前\n```", // i18n-ignore: CJK bold fixture
		},
		{
			name: "inline code span stays untouched",
			in:   "Use `**空数据边界：**当前` literally", // i18n-ignore: CJK bold fixture
			want: "Use `**空数据边界：**当前` literally", // i18n-ignore: CJK bold fixture
		},
		{
			name: "bold inside link text stays untouched",
			in:   "[**空数据边界：**当前](https://example.com)", // i18n-ignore: CJK bold fixture
			want: "[**空数据边界：**当前](https://example.com)", // i18n-ignore: CJK bold fixture
		},
		{
			name: "escaped punctuation stays untouched",
			in:   `**a\:**b`,
			want: `**a\:**b`,
		},
		{
			name: "bare url stays untouched",
			in:   "https://example.com/**a:**b",
			want: "https://example.com/**a:**b",
		},
		{
			name: "single emphasis stays untouched",
			in:   "foo *bar* baz",
			want: "foo *bar* baz",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := repairCardStrongPunctuation(tc.in)
			if got != tc.want {
				t.Fatalf("repairCardStrongPunctuation(%q)\ngot:  %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRenderOutboundCardMentionsAndFooter(t *testing.T) {
	md := strings.Join([]string{
		`<at user_id="ou_synthetic_alice">Alice Chen</at> <at user_id="ou_synthetic_bob">Bob</at>`,
		"# Release Summary",
		`Owner: <at user_id="ou_synthetic_alice">Alice Chen</at> and <at user_id="ou_synthetic_rd">R&amp;D &lt;Core&gt;</at>`,
		"```",
		`<at user_id="ou_synthetic_code">Code User</at>`,
		"```",
		"Inline `<at user_id=\"ou_synthetic_inline\">Inline User</at>` stays literal.",
	}, "\n")

	raw, ok := renderOutboundCard(md, []string{"Daily Digest"})
	if !ok {
		t.Fatal("renderOutboundCard returned ok=false")
	}
	if strings.Contains(raw, `\u003c`) {
		t.Fatalf("card JSON should not HTML-escape tags: %s", raw)
	}

	els := cardElements(t, decodeTestCard(t, raw))
	if len(els) < 4 {
		t.Fatalf("expected heading + body + hr + footer, got %#v", els)
	}
	// Leading mention-only line was removed so heading comes first.
	if els[0]["text_size"] != "heading-2" || els[0]["content"] != "Release Summary" {
		t.Fatalf("element[0] = %#v, want heading-2 Release Summary", els[0])
	}
	bodyContent, _ := els[1]["content"].(string)
	if !strings.Contains(bodyContent, "Owner: @Alice Chen and @R&D &lt;Core&gt;") {
		t.Fatalf("inline mention text missing or corrupted: %q", bodyContent)
	}
	if !strings.Contains(bodyContent, `<at user_id="ou_synthetic_code">Code User</at>`) {
		t.Fatalf("fenced code mention was rewritten: %q", bodyContent)
	}
	if !strings.Contains(bodyContent, "`<at user_id=\"ou_synthetic_inline\">Inline User</at>`") {
		t.Fatalf("inline code mention was rewritten: %q", bodyContent)
	}

	hrEl := els[len(els)-2]
	footerEl := els[len(els)-1]
	if hrEl["tag"] != "hr" {
		t.Fatalf("penultimate element = %#v, want hr", hrEl)
	}
	wantFooter := "<font color='grey'>Daily Digest · <at id=ou_synthetic_alice></at> <at id=ou_synthetic_bob></at> <at id=ou_synthetic_rd></at></font>"
	if footerEl["tag"] != "markdown" || footerEl["text_size"] != "notation" || footerEl["content"] != wantFooter {
		t.Fatalf("footer = %#v\nwant content = %q", footerEl, wantFooter)
	}
	if strings.Contains(footerEl["content"].(string), "ou_synthetic_code") ||
		strings.Contains(footerEl["content"].(string), "ou_synthetic_inline") {
		t.Fatalf("code-block mention leaked into footer: %#v", footerEl)
	}
}

func TestRenderOutboundCardLeadingInlineMentionsBeforeHeadingAndProse(t *testing.T) {
	t.Run("leading mentions followed by h1 and inline prose mention", func(t *testing.T) {
		md := strings.Join([]string{
			`<at user_id="ou_1">Alice</at> <at user_id="ou_2">Bob</at> # Weekly Digest`,
			"",
			`Please ask <at user_id="ou_1">Alice</at> to review the release notes.`,
		}, "\n")

		msgType, content, err := MarshalOutboundMessage("bot", md)
		if err != nil {
			t.Fatalf("MarshalOutboundMessage(bot) err = %v", err)
		}
		if msgType != "interactive" {
			t.Fatalf("msgType = %q, want interactive", msgType)
		}

		els := cardElements(t, decodeTestCard(t, content))
		if len(els) != 4 {
			t.Fatalf("len(elements) = %d, want 4: %#v", len(els), els)
		}
		if els[0]["tag"] != "markdown" || els[0]["text_size"] != "heading-2" || els[0]["content"] != "Weekly Digest" {
			t.Fatalf("element[0] = %#v, want heading-2 Weekly Digest", els[0])
		}
		bodyText, _ := els[1]["content"].(string)
		if bodyText != "Please ask @Alice to review the release notes." {
			t.Fatalf("element[1] content = %q", bodyText)
		}
		if strings.Contains(bodyText, "#") || strings.Contains(bodyText, "@Bob") {
			t.Fatalf("leading mention or raw # leaked into body: %q", bodyText)
		}
		if els[2]["tag"] != "hr" {
			t.Fatalf("element[2] = %#v, want hr", els[2])
		}
		wantFooter := "<font color='grey'><at id=ou_1></at> <at id=ou_2></at></font>"
		if els[3]["tag"] != "markdown" || els[3]["text_size"] != "notation" || els[3]["content"] != wantFooter {
			t.Fatalf("footer = %#v, want content %q", els[3], wantFooter)
		}

		// --as user remains plain text with the original text untouched.
		userType, userContent, err := MarshalOutboundMessage("user", md)
		if err != nil {
			t.Fatalf("MarshalOutboundMessage(user) err = %v", err)
		}
		var userPayload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(userContent), &userPayload); err != nil {
			t.Fatalf("invalid user text JSON: %v", err)
		}
		if userType != "text" || userPayload.Text != md {
			t.Fatalf("user identity send changed: (%q, %q)", userType, userPayload.Text)
		}
	})

	t.Run("leading mentions with punctuation and plain prose or list", func(t *testing.T) {
		cases := []struct {
			name     string
			in       string
			wantHead string
			wantBody string
			wantFoot string
		}{
			{
				name:     "leading mentions with colon before h2 and plain paragraph",
				in:       `<at user_id="ou_1">Alice</at>, <at user_id="ou_2">Bob</at>: ## Daily Update` + "\n\nAll checks passed.",
				wantHead: "Daily Update",
				wantBody: "All checks passed.",
				wantFoot: "<font color='grey'><at id=ou_1></at> <at id=ou_2></at></font>",
			},
			{
				name:     "leading mention with cjk colon before h1",
				in:       "\n\n  <at user_id=\"ou_1\">Alice</at>：# Release Notes\n\nPlain summary.", // i18n-ignore: CJK punctuation fixture
				wantHead: "Release Notes",
				wantBody: "Plain summary.",
				wantFoot: "<font color='grey'><at id=ou_1></at></font>",
			},
			{
				name:     "leading mention before prose with inline mention and list",
				in:       `<at user_id="ou_1">Alice</at> Please ask <at user_id="ou_2">Bob</at> to check:` + "\n- **Item:** ready",
				wantBody: "Please ask @Bob to check:\n- **Item:** ready",
				wantFoot: "<font color='grey'><at id=ou_1></at> <at id=ou_2></at></font>",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				msgType, raw, err := MarshalOutboundMessage("bot", tc.in)
				if err != nil {
					t.Fatalf("MarshalOutboundMessage err = %v", err)
				}
				if msgType != "interactive" {
					t.Fatalf("msgType = %q, want interactive (%s)", msgType, raw)
				}
				els := cardElements(t, decodeTestCard(t, raw))
				idx := 0
				if tc.wantHead != "" {
					if els[0]["text_size"] != "heading-2" || els[0]["content"] != tc.wantHead {
						t.Fatalf("element[0] = %#v, want heading-2 %q", els[0], tc.wantHead)
					}
					idx = 1
				}
				if els[idx]["content"] != tc.wantBody {
					t.Fatalf("body element = %#v, want %q", els[idx], tc.wantBody)
				}
				if els[idx+1]["tag"] != "hr" || els[idx+2]["content"] != tc.wantFoot {
					t.Fatalf("footer elements = %#v, want %q", els[idx+1:], tc.wantFoot)
				}
			})
		}
	})

	t.Run("non-leading second line at tag stays inline", func(t *testing.T) {
		md := "# Status\n\n<at user_id=\"ou_1\">Alice</at> is reviewing."
		msgType, raw, err := MarshalOutboundMessage("bot", md)
		if err != nil {
			t.Fatalf("MarshalOutboundMessage err = %v", err)
		}
		if msgType != "interactive" {
			t.Fatalf("msgType = %q, want interactive", msgType)
		}
		els := cardElements(t, decodeTestCard(t, raw))
		if els[1]["content"] != "@Alice is reviewing." {
			t.Fatalf("second-line mention was unexpectedly stripped: %#v", els[1])
		}
	})
}

func TestRenderOutboundCardTableAndCodeBlocks(t *testing.T) {
	md := strings.Join([]string{
		"## Build Matrix",
		"Summary line:",
		"```go",
		"a := 1",
		"",
		"b := 2",
		"```",
		"",
		"| **Service** | Status | Count |",
		"| :--- | :---: | ---: |",
		"| `hub` | **ok** | 12 |",
		"| `node` | ready | 3 |",
		"",
		"1. Run check:",
		"   ```sh",
		"   go test ./...",
		"   ```",
		"   Done after check.",
	}, "\n")

	raw, ok := renderOutboundCard(md, nil)
	if !ok {
		t.Fatal("renderOutboundCard returned ok=false")
	}
	els := cardElements(t, decodeTestCard(t, raw))

	var (
		hasHeading bool
		hasTable   bool
		hasCode    bool
		hasNested  bool
		hasAfter   bool
	)
	for _, el := range els {
		switch el["tag"] {
		case "markdown":
			content, _ := el["content"].(string)
			if el["text_size"] == "heading-2" && content == "Build Matrix" {
				hasHeading = true
			}
			if strings.Contains(content, "Summary line:\n\n```go\na := 1\n\nb := 2\n```") {
				hasCode = true
			}
			if content == "```sh\ngo test ./...\n```" {
				hasNested = true
			}
			if strings.Contains(content, "Done after check.") {
				hasAfter = true
			}
		case "table":
			hasTable = true
			cols := el["columns"].([]any)
			if len(cols) != 3 {
				t.Fatalf("table columns = %d, want 3", len(cols))
			}
			c0 := cols[0].(map[string]any)
			c1 := cols[1].(map[string]any)
			c2 := cols[2].(map[string]any)
			if c0["display_name"] != "Service" || c1["horizontal_align"] != "center" || c2["horizontal_align"] != "right" {
				t.Fatalf("unexpected columns: %#v", cols)
			}
			rows := el["rows"].([]any)
			if len(rows) != 2 {
				t.Fatalf("table rows = %d, want 2", len(rows))
			}
			r0 := rows[0].(map[string]any)
			if r0["c0"] != "`hub`" || r0["c1"] != "**ok**" || r0["c2"] != "12" {
				t.Fatalf("row[0] = %#v", r0)
			}
		}
	}
	if !hasHeading || !hasTable || !hasCode || !hasNested || !hasAfter {
		t.Fatalf("missing expected card parts: heading=%v table=%v code=%v nested=%v after=%v\nels=%#v",
			hasHeading, hasTable, hasCode, hasNested, hasAfter, els)
	}
}

func TestRenderOutboundCard30KBBudgetFallback(t *testing.T) {
	// Near-limit structured message that fits under 30,000 bytes stays interactive.
	fitting := "# Report\n\n" + strings.Repeat("a", 28000)
	msgType, content, err := MarshalOutboundMessage("bot", fitting)
	if err != nil {
		t.Fatalf("fitting MarshalOutboundMessage err = %v", err)
	}
	if msgType != "interactive" || len(content) > maxOutboundCardBytes {
		t.Fatalf("fitting payload = (%q, %d bytes), want interactive <= %d", msgType, len(content), maxOutboundCardBytes)
	}

	// Oversized structured message (> 30,000 bytes) falls back cleanly to plain text
	// with full content and original <at user_id=...> preserved.
	oversized := `<at user_id="ou_synthetic_alice">Alice</at>` + "\n# Large Report\n\n```text\n" + strings.Repeat("x", 31000) + "\n```"
	msgType, content, err = MarshalOutboundMessage("bot", oversized)
	if err != nil {
		t.Fatalf("oversized MarshalOutboundMessage err = %v", err)
	}
	if msgType != "text" {
		t.Fatalf("oversized msgType = %q, want text fallback", msgType)
	}
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		t.Fatalf("oversized text JSON invalid: %v", err)
	}
	if payload.Text != oversized {
		t.Fatalf("oversized fallback truncated or altered text: len=%d want=%d", len(payload.Text), len(oversized))
	}
}

func TestRenderOutboundCardTableComponentLimitFallback(t *testing.T) {
	buildTableMD := func(cols, rows int) string {
		var b strings.Builder
		b.WriteString("|")
		for c := 0; c < cols; c++ {
			b.WriteString(" C")
			b.WriteByte(byte('0' + c))
			b.WriteString(" |")
		}
		b.WriteString("\n|")
		for c := 0; c < cols; c++ {
			b.WriteString(" --- |")
		}
		for r := 0; r < rows; r++ {
			b.WriteString("\n|")
			for c := 0; c < cols; c++ {
				b.WriteString(" x |")
			}
		}
		return b.String()
	}

	// 10 columns x 18 rows = 1 + 19*10 = 191 components (<= 200) -> interactive card.
	smallTable := buildTableMD(10, 18)
	msgType, _, err := MarshalOutboundMessage("bot", smallTable)
	if err != nil {
		t.Fatalf("small table err = %v", err)
	}
	if msgType != "interactive" {
		t.Fatalf("191-component table msgType = %q, want interactive", msgType)
	}

	// 10 columns x 20 rows = 1 + 21*10 = 211 components (> 200) even though well under 30 KB -> plain text fallback.
	largeTable := buildTableMD(10, 20)
	if len(largeTable) >= maxOutboundCardBytes {
		t.Fatalf("test fixture unexpectedly exceeded byte budget: %d", len(largeTable))
	}
	msgType, content, err := MarshalOutboundMessage("bot", largeTable)
	if err != nil {
		t.Fatalf("large table err = %v", err)
	}
	if msgType != "text" {
		t.Fatalf("211-component table msgType = %q, want text fallback", msgType)
	}
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(content), &payload); err != nil || payload.Text != largeTable {
		t.Fatalf("large table fallback corrupted text: err=%v len=%d want=%d", err, len(payload.Text), len(largeTable))
	}
}

func splitCardBodyAndFooter(els []map[string]any) (body, footer string) {
	var bodyBuf strings.Builder
	for _, el := range els {
		if el["tag"] != "markdown" {
			continue
		}
		content, _ := el["content"].(string)
		if el["text_size"] == "notation" {
			footer = content
			continue
		}
		bodyBuf.WriteString(content)
		bodyBuf.WriteByte('\n')
	}
	return bodyBuf.String(), footer
}

func TestRenderOutboundCardContainerClosedEmptyAndListMarkerCodeFences(t *testing.T) {
	t.Run("unclosed fence in blockquote preserves trailing prose mention and bold repair", func(t *testing.T) {
		md := strings.Join([]string{
			"> ```go",
			"> fmt.Println(\"hi\")",
			"",
			`Follow-up for <at user_id="ou_1">Alice</at>: **状态：**正常`, // i18n-ignore: CJK bold fixture
		}, "\n")

		raw, ok := renderOutboundCard(md, nil)
		if !ok {
			t.Fatal("renderOutboundCard returned ok=false")
		}
		els := cardElements(t, decodeTestCard(t, raw))
		body, footer := splitCardBodyAndFooter(els)
		if !strings.Contains(body, "fmt.Println(\"hi\")") {
			t.Fatalf("code block missing from body: %q", body)
		}
		if !strings.Contains(body, "Follow-up for @Alice: **状态**：正常") { // i18n-ignore: CJK bold assertion
			t.Fatalf("trailing prose dropped or not repaired: %q", body)
		}
		if !strings.Contains(footer, "<at id=ou_1></at>") {
			t.Fatalf("trailing mention missing from footer: %q (els=%#v)", footer, els)
		}
	})

	t.Run("unclosed fence in list item preserves following list item mention and bold repair", func(t *testing.T) {
		md := strings.Join([]string{
			"- Step 1:",
			"  ```go",
			"  fmt.Println(1)",
			"",
			`- Step 2: <at user_id="ou_1">Alice</at> **状态：**正常`, // i18n-ignore: CJK bold fixture
		}, "\n")

		raw, ok := renderOutboundCard(md, nil)
		if !ok {
			t.Fatal("renderOutboundCard returned ok=false")
		}
		els := cardElements(t, decodeTestCard(t, raw))
		body, footer := splitCardBodyAndFooter(els)
		if !strings.Contains(body, "Step 2: @Alice **状态**：正常") { // i18n-ignore: CJK bold assertion
			t.Fatalf("following list item dropped or not processed: %q (els=%#v)", body, els)
		}
		if !strings.Contains(footer, "<at id=ou_1></at>") {
			t.Fatalf("trailing list mention missing from footer: %q (els=%#v)", footer, els)
		}
	})

	t.Run("unclosed fence in blockquote does not consume following bare top-level fence as closer", func(t *testing.T) {
		md := strings.Join([]string{
			"> ```go",
			"> x := 1",
			"```",
			"```",
			"",
			"Trailing line.",
		}, "\n")

		raw, ok := renderOutboundCard(md, nil)
		if !ok {
			t.Fatal("renderOutboundCard returned ok=false")
		}
		els := cardElements(t, decodeTestCard(t, raw))
		body, _ := splitCardBodyAndFooter(els)
		if !strings.Contains(body, "x := 1") || !strings.Contains(body, "Trailing line.") {
			t.Fatalf("following top-level fence or trailing line corrupted/dropped: %q (els=%#v)", body, els)
		}
	})

	t.Run("unclosed fence in list item does not consume column-zero top-level fence as closer", func(t *testing.T) {
		md := strings.Join([]string{
			"- Step 1:",
			"  ```go",
			"  x := 1",
			"```",
			"```",
			"",
			"Trailing line.",
		}, "\n")

		raw, ok := renderOutboundCard(md, nil)
		if !ok {
			t.Fatal("renderOutboundCard returned ok=false")
		}
		els := cardElements(t, decodeTestCard(t, raw))
		body, _ := splitCardBodyAndFooter(els)
		if !strings.Contains(body, "x := 1") || !strings.Contains(body, "Trailing line.") {
			t.Fatalf("column-zero fence or trailing line corrupted/dropped: %q (els=%#v)", body, els)
		}
	})

	t.Run("empty fence after earlier fence preserves trailing mention", func(t *testing.T) {
		md := strings.Join([]string{
			"```go",
			"fmt.Println(1)",
			"```",
			"",
			"```",
			"```",
			"",
			`<at user_id="ou_1">Alice</at> please review`,
		}, "\n")

		raw, ok := renderOutboundCard(md, nil)
		if !ok {
			t.Fatal("renderOutboundCard returned ok=false")
		}
		els := cardElements(t, decodeTestCard(t, raw))
		body, footer := splitCardBodyAndFooter(els)
		if !strings.Contains(body, "@Alice please review") || strings.Contains(body, `user_id="ou_1"`) {
			t.Fatalf("trailing mention not rewritten: %q", body)
		}
		if !strings.Contains(footer, "<at id=ou_1></at>") {
			t.Fatalf("trailing mention missing from footer: %q", footer)
		}
	})

	t.Run("indented code block containing backticks before empty fence stays intact", func(t *testing.T) {
		md := strings.Join([]string{
			"    ```",
			"    literal indented line",
			"",
			"```",
			"```",
			"",
			"After both.",
		}, "\n")

		raw, ok := renderOutboundCard(md, nil)
		if !ok {
			t.Fatal("renderOutboundCard returned ok=false")
		}
		els := cardElements(t, decodeTestCard(t, raw))
		body, _ := splitCardBodyAndFooter(els)
		if !strings.Contains(body, "literal indented line") || !strings.Contains(body, "After both.") {
			t.Fatalf("indented code block or trailing prose lost: %q", body)
		}
	})

	t.Run("fenced code block starting on bullet or ordered list marker protects literal mention", func(t *testing.T) {
		for _, prefix := range []string{"- ", "1. "} {
			indent := strings.Repeat(" ", len(prefix))
			md := strings.Join([]string{
				prefix + "```go",
				indent + `<at user_id="ou_code">Code User</at>`,
				indent + "```",
				prefix + "Next item",
			}, "\n")

			raw, ok := renderOutboundCard(md, nil)
			if !ok {
				t.Fatalf("prefix %q: renderOutboundCard returned ok=false", prefix)
			}
			els := cardElements(t, decodeTestCard(t, raw))
			body, footer := splitCardBodyAndFooter(els)
			if !strings.Contains(body, `<at user_id="ou_code">Code User</at>`) {
				t.Fatalf("prefix %q: mention inside list-marker fenced code block was rewritten: %q", prefix, body)
			}
			if strings.Contains(footer, "ou_code") {
				t.Fatalf("prefix %q: mention inside list-marker fenced code block leaked to footer: %q", prefix, footer)
			}
			if !strings.Contains(body, "Next item") {
				t.Fatalf("prefix %q: following list item lost: %q", prefix, body)
			}
		}
	})
}

func TestHistoricalOutboundBytes(t *testing.T) {
	const md = "<at user_id=\"ou_example\">Example</at>\r\n# Status\r\n\r\n**Ready** & <ok>"
	const card = `{"schema":"2.0","config":{"update_multi":true,"width_mode":"fill"},"body":{"direction":"vertical","elements":[{"content":"Status","tag":"markdown","text_size":"heading-2"},{"content":"**Ready** & <ok>","tag":"markdown"},{"tag":"hr"},{"content":"<font color='grey'><at id=ou_example></at></font>","tag":"markdown","text_size":"notation"}]}}`
	const plain = `{"text":"\u003cat user_id=\"ou_example\"\u003eExample\u003c/at\u003e\r\n# Status\r\n\r\n**Ready** \u0026 \u003cok\u003e"}`
	for _, tc := range []struct{ identity, kind, body string }{
		{"bot", "interactive", card},
		{"user", "text", plain},
	} {
		kind, body, err := MarshalOutboundMessage(tc.identity, md)
		if err != nil || kind != tc.kind || body != tc.body {
			t.Fatalf("%s got %s %s, %v", tc.identity, kind, body, err)
		}
	}
}

func TestHistoricalOutboundLimits(t *testing.T) {
	// The report's card envelope takes 206 bytes. Count UTF-8 bytes, including the last two-byte character.
	exact := "# Report\n\n" + strings.Repeat("x", 29792) + "é"
	if kind, body, err := MarshalOutboundMessage("bot", exact); err != nil || kind != "interactive" || len(body) != 30000 {
		t.Fatalf("at byte limit got %s, %d bytes, %v", kind, len(body), err)
	}
	// One table plus one header and 198 rows in a single column.
	table := "| x |\n| --- |" + strings.Repeat("\n| x |", 198)
	if kind, _, err := MarshalOutboundMessage("bot", table); err != nil || kind != "interactive" {
		t.Fatalf("at component limit got %s, %v", kind, err)
	}
	for _, input := range []string{exact + "x", table + "\n| x |"} {
		kind, body, err := MarshalOutboundMessage("bot", input)
		if err != nil || kind != "text" || body != `{"text":"`+strings.ReplaceAll(input, "\n", `\n`)+`"}` {
			t.Fatalf("over limit got %s, %d bytes, %v", kind, len(body), err)
		}
	}
}
