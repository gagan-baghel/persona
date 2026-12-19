package lark

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestAgentDoneCardSanitizesSingleLineHeadingAndQuote(t *testing.T) {
	for _, tc := range []struct {
		name     string
		text     string
		want     string
		forbid   string
		keepHead bool
	}{
		{
			name:   "single line heading",
			text:   "### Summary: all checks passed",
			want:   "Summary: all checks passed",
			forbid: "### ",
		},
		{
			name:   "single line alert quote",
			text:   "> [!WARNING] Circuit breaker tripped",
			want:   "Circuit breaker tripped",
			forbid: "> [!WARNING]",
		},
		{
			name:     "multiline preserves markdown",
			text:     "### Summary\n\nAll good.",
			want:     "### Summary",
			keepHead: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card, fallback := agentDoneCard(i18n.En, assistantwire.LarkAgentDone{Head: "Task", Text: tc.text, Place: "Mac"}, nil)
			raw := card.JSON()
			if !strings.Contains(raw, tc.want) {
				t.Fatalf("card missing %q:\n%s", tc.want, raw)
			}
			if tc.forbid != "" && strings.Contains(raw, tc.forbid) {
				t.Fatalf("card still contains %q:\n%s", tc.forbid, raw)
			}
			if !tc.keepHead && strings.Contains(fallback, tc.forbid) && tc.forbid != "" {
				t.Fatalf("fallback still contains %q: %q", tc.forbid, fallback)
			}
		})
	}
}

// leadAndRest folds only outside a fenced code block: a fence closes on a line with the opener's character, a run at
// least as long and nothing but whitespace after it (CommonMark), so a shorter look-alike inside it does not (#12498).
func TestLeadAndRestFoldsOutsideFences(t *testing.T) {
	prose := strings.TrimSpace(strings.Repeat("word ", 20)) // 99 runes, past the limit below on its own
	for _, tc := range []struct{ name, md, lead string }{
		{
			name: "three backticks inside a four-backtick block",
			md:   "````markdown\n" + prose + "\n```\n\n" + prose + "\n````\n\nAfter the sample.",
			lead: "````markdown\n" + prose + "\n```\n\n" + prose + "\n````",
		},
		{
			name: "a longer run closes",
			md:   "```\n" + prose + "\n\n" + prose + "\n`````\n\nAfter the code.",
			lead: "```\n" + prose + "\n\n" + prose + "\n`````",
		},
		{
			name: "a fence line with text after its run does not close",
			md:   "```text\n" + prose + "\n```go\n\n" + prose + "\n```  \nA line after the code.\n\nThe next paragraph.",
			lead: "```text\n" + prose + "\n```go\n\n" + prose + "\n```  \nA line after the code.",
		},
		{
			name: "backticks do not close a tilde block",
			md:   "~~~~\n" + prose + "\n```\n\n~~~\n\n" + prose + "\n~~~~\n\nAfter the code.",
			lead: "~~~~\n" + prose + "\n```\n\n~~~\n\n" + prose + "\n~~~~",
		},
		{
			name: "ordinary code block",
			md:   "```go\n" + prose + "\n\n" + prose + "\n```\n\nAfter the code.",
			lead: "```go\n" + prose + "\n\n" + prose + "\n```",
		},
		{
			name: "prose folds at the first break past the limit",
			md:   prose + "\n\n" + prose + "\n\n" + prose,
			lead: prose,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lead, rest := leadAndRest(tc.md, 50)
			if lead != tc.lead {
				t.Fatalf("lead:\n%s\nwant:\n%s", lead, tc.lead)
			}
			if got := strings.TrimSpace(lead + "\n\n" + rest); got != strings.TrimSpace(tc.md) {
				t.Fatalf("lead and rest lost text:\n%s\nwant:\n%s", got, tc.md)
			}
		})
	}
}

// A finished card's open part and its folded detail split a long answer outside its code: the open part holds the
// whole four-backtick sample, its short look-alike included, and the detail the rest (#12498).
func TestAgentDoneCardFoldKeepsCodeBlockWhole(t *testing.T) {
	prose := strings.TrimSpace(strings.Repeat("Sample line. ", 12))
	sample := "````markdown\n" + prose + "\n\n" + prose + "\n```\n\n" + prose + "\n````"
	after := "The sample above shows the nested fence."
	card, _ := agentDoneCard(i18n.En, assistantwire.LarkAgentDone{Head: "Task", Text: sample + "\n\n" + after, Place: "Mac"}, nil)
	var open, folded string
	for _, e := range card.Body.Elements {
		m, _ := e.(map[string]any)
		switch m["tag"] {
		case "markdown":
			if open == "" {
				open, _ = m["content"].(string)
			}
		case "collapsible_panel":
			inner, _ := m["elements"].([]any)
			if len(inner) == 1 {
				folded, _ = inner[0].(map[string]any)["content"].(string)
			}
		}
	}
	if !strings.HasPrefix(open, "````markdown\n") || !strings.HasSuffix(open, "\n````") || strings.Contains(open, after) {
		t.Fatalf("the open part does not hold the whole sample:\n%s", open)
	}
	if strings.TrimSpace(folded) != after {
		t.Fatalf("the folded detail is %q, want only the text after the sample", folded)
	}
}

func TestAgentDigestCardSanitizesSingleLineHeading(t *testing.T) {
	now := time.Unix(10_000, 0)
	s, _ := digestTestService(t, &now)
	card, _ := agentDigestCard(i18n.En, s.layer.chat(), context.Background(), []agentDigestEntry{
		{machine: "mac", session: "s1", head: "Task", text: "### Summary: completed cleanly", place: "Mac"},
	}, 1)
	raw := card.JSON()
	if !strings.Contains(raw, "Summary: completed cleanly") || strings.Contains(raw, "### Summary") {
		t.Fatalf("digest card retained leading heading:\n%s", raw)
	}
}

func TestMirrorAddsFallbackHeaderWhenMissing(t *testing.T) {
	for _, tc := range []struct {
		name          string
		label         string
		answer        string
		wantTitle     string
		wantTemplate  string
		wantLabelNote bool
	}{
		{
			name:          "h2 briefing gets blue label header and no duplicate label note",
			label:         "Daily Check",
			answer:        "## Status\nAll systems healthy.",
			wantTitle:     "Daily Check",
			wantTemplate:  botcard.Blue,
			wantLabelNote: false,
		},
		{
			name:          "api error gets orange header and no duplicate label note",
			label:         "Health Watch",
			answer:        "API Error: Connection dropped (ECONNRESET)",
			wantTitle:     "Health Watch",
			wantTemplate:  botcard.Orange,
			wantLabelNote: false,
		},
		{
			name:          "existing h1 header preserved and label stays as footer note",
			label:         "Daily Check",
			answer:        "# Explicit Title\nBody.",
			wantTitle:     "Explicit Title",
			wantTemplate:  botcard.Blue,
			wantLabelNote: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(10_000, 0)
			s, f := digestTestService(t, &now)
			s.layer.Mirror(context.Background(), assistantwire.LarkMirror{
				MachineID: "mac",
				SessionID: "s1",
				Label:     tc.label,
			}, i18n.En, assistantwire.LarkMirrorTurn{
				Turn:   "t1",
				Answer: tc.answer,
			})
			posts := f.appParams(AppFeishu, FeishuPost)
			if len(posts) != 1 {
				t.Fatalf("posted %d cards, want 1", len(posts))
			}
			raw, _ := posts[0]["card"].(string)
			var got botcard.Card
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatal(err)
			}
			if got.Header == nil {
				t.Fatalf("mirror card has nil header:\n%s", raw)
			}
			if got.Header.Title.Content != tc.wantTitle || got.Header.Template != tc.wantTemplate {
				t.Fatalf("header = (%q, %q), want (%q, %q)", got.Header.Title.Content, got.Header.Template, tc.wantTitle, tc.wantTemplate)
			}
			var notes []string
			for _, el := range got.Body.Elements {
				m, ok := el.(map[string]any)
				if !ok || m["tag"] != "div" {
					continue
				}
				txt, _ := m["text"].(map[string]any)
				if txt != nil && txt["text_size"] == "notation" {
					if content, ok := txt["content"].(string); ok {
						notes = append(notes, content)
					}
				}
			}
			hasLabelNote := false
			for _, n := range notes {
				if n == tc.label {
					hasLabelNote = true
				}
			}
			if hasLabelNote != tc.wantLabelNote {
				t.Fatalf("label %q as grey note present=%v, want %v; notes=%v\ncard=%s", tc.label, hasLabelNote, tc.wantLabelNote, notes, raw)
			}
		})
	}
}
