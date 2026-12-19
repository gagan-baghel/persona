package prompts

import (
	"strings"
	"testing"
)

// The tone card's parts of the as-owner templates (the Inbox draft, the AI twin's first message, the tone
// adaptation), exactly as the template files spell them: the templates with these cut out are the templates before
// cards, which an empty card must render byte for byte.
var (
	draftToneCard = []string{"{{with .ToneCard}}\n\n{{.}}{{end}}"}
	agentToneCard = []string{
		"{{with .ToneCard}}{{if or $.OwnerStyleSamples $.OwnerStyleProfile (not $.KB)}}\n{{end}}\n## {{or $.Owner \"ユーザー\"}}のトーンカード\n\n" +
			"kind reply の text（inbox_suggest で渡す返信本文）は人が読む文章です。下のトーンカードに沿った言い回しで書いてください。\n\n{{.}}{{end}}",
		"{{with .ToneCard}}{{if or $.OwnerStyleSamples $.OwnerStyleProfile (not $.KB)}}\n{{end}}\n## {{or $.Owner \"The user\"}}'s tone card\n\n" +
			"The text of kind reply (the reply you pass to inbox_suggest) is text people read: word it as the tone card below describes.\n\n{{.}}{{end}}",
		"{{with .ToneCard}}{{if or $.OwnerStyleSamples $.OwnerStyleProfile (not $.KB)}}\n{{end}}\n## {{or $.Owner \"用户\"}}的语气卡\n\n" +
			"kind reply 的 text（交给 inbox_suggest 的回复正文）是给人读的文字，按下面的语气卡措辞。\n\n{{.}}{{end}}",
	}
	toneAdaptToneCard = []string{
		"\n{{- if .ToneCard}}\n- Word the owner's voice as the tone card at the end of these instructions describes, within the hard preservation rules below.\n{{- end}}",
		"{{if .ToneCard}} (and the wording the tone card asks for){{end}}",
		"{{if .ToneCard}}, NEVER include <tone-card> or </tone-card> or the tone card's rules{{end}}",
		"{{with .ToneCard}}\n\n{{.}}{{end}}",
	}
)

// renderWithout renders name's template with cut taken out of its source, in a template set of its own.
func renderWithout(t *testing.T, name string, cut []string, data any) string {
	t.Helper()
	raw, err := files.ReadFile(name + ".md")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.TrimSuffix(string(raw), "\n")
	for _, c := range cut {
		if !strings.Contains(src, c) {
			t.Fatalf("%s no longer holds %q", name, c)
		}
		src = strings.ReplaceAll(src, c, "")
	}
	if strings.Contains(src, "ToneCard") {
		t.Fatalf("%s holds a tone card part this test does not cut", name)
	}
	set := newTemplateSet()
	tmpl, err := set.root.New(name).Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, include := range includes(tmpl.Root, nil) {
		if err := set.parse(include); err != nil {
			t.Fatal(err)
		}
	}
	var b strings.Builder
	if err := tmpl.Execute(&b, data); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

const testToneBlock = "The tone card below changes only the wording.\n<tone-card name=\"casual\">\nShort and plain.\n</tone-card>"

// With no card the Inbox draft's system prompt is the one before cards in every language; a card goes after the
// style notes and before what the assistant knows about the user, as its own paragraph.
func TestInboxDraftToneCard(t *testing.T) {
	for _, lang := range []string{"", "English", "日本語"} {
		for _, d := range []InboxDraft{
			{Language: lang, Owner: "Alex"},
			{Language: lang, Notes: "Works on the release.", OwnerStyleTag: "owner-style-samples-0123456789abcdef",
				OwnerStyleProfileTag: "owner-style-profile-0123456789abcdef", Rewrite: true},
		} {
			before := renderWithout(t, "inbox/draft", draftToneCard, d)
			if got := RenderInboxDraft(d); got != before {
				t.Fatalf("lang %q: no card changed the prompt:\n%s\nwant\n%s", lang, got, before)
			}
			d.ToneCard = testToneBlock
			got := RenderInboxDraft(d)
			if strings.Replace(got, "\n\n"+testToneBlock, "", 1) != before {
				t.Fatalf("lang %q: the card is not one paragraph added to the prompt:\n%s", lang, got)
			}
			card := strings.Index(got, testToneBlock)
			if tag := strings.LastIndex(got, "owner-style-profile-0123456789abcdef"); d.OwnerStyleProfileTag != "" && tag > card {
				t.Fatalf("lang %q: the card comes before the style notes:\n%s", lang, got)
			}
			if notes := strings.Index(got, "Works on the release."); d.Notes != "" && notes < card {
				t.Fatalf("lang %q: the card comes after the notes:\n%s", lang, got)
			}
		}
	}
}

// With no card the AI twin's first message is the one before cards in every language and with or without the
// knowledge base, samples and profile; a card is its own section after the style sections, one blank line apart.
func TestInboxAgentToneCard(t *testing.T) {
	kb := &KBContext{ChatID: "lark-f1", ChatName: "Sync", Summary: "Context summary."}
	for _, lang := range []string{"", "English", "日本語"} {
		base := InboxAgent{Language: lang, Owner: "Alex", EventID: "lark:f1:1", Title: "Sync",
			Item: InboxItem{Language: lang, Kind: "dm", Context: "Ready?"}}
		withSamples := base
		withSamples.OwnerStyleSamples, withSamples.OwnerStyleTag = []string{"on it"}, "owner-style-samples-fedcba9876543210"
		withProfile := base
		withProfile.OwnerStyleProfile, withProfile.OwnerStyleProfileTag = "short", "owner-style-profile-fedcba9876543210"
		withKB := base
		withKB.KB = kb
		withAll := withSamples
		withAll.KB, withAll.OwnerStyleProfile, withAll.OwnerStyleProfileTag = kb, "short", "owner-style-profile-fedcba9876543210"
		for _, a := range []InboxAgent{base, withSamples, withProfile, withKB, withAll} {
			before := renderWithout(t, "inbox/agent", agentToneCard, a)
			if got := RenderInboxAgent(a); got != before {
				t.Fatalf("lang %q: no card changed the message:\n%s\nwant\n%s", lang, got, before)
			}
			a.ToneCard = testToneBlock
			got := RenderInboxAgent(a)
			if !strings.HasPrefix(got, before) || !strings.HasSuffix(got, "\n\n"+testToneBlock) {
				t.Fatalf("lang %q: the card is not a section after the message:\n%s", lang, got)
			}
			section := got[len(before):]
			if !strings.HasPrefix(section, "\n\n## ") && !(a.KB != nil && a.OwnerStyleSamples == nil && a.OwnerStyleProfile == "" && strings.HasPrefix(section, "\n## ")) {
				t.Fatalf("lang %q: the card's section is not one blank line apart:\n%q", lang, section)
			}
			if strings.Contains(got, "\n\n\n") {
				t.Fatalf("lang %q: a double blank line:\n%s", lang, got)
			}
			if !strings.Contains(section, "inbox_suggest") {
				t.Fatalf("lang %q: the section does not say the reply's text is what the card words:\n%s", lang, section)
			}
		}
	}
}

// With no card the tone adaptation's prompt is the one before cards in both directions; a card is added only when
// the draft is rewritten into the owner's voice, at the end, and named in the rules that bound the rewrite.
func TestOutboundToneAdaptToneCard(t *testing.T) {
	for _, m := range []AssistantOutboundToneAdapt{
		{Direction: "bot_to_user", OwnerName: "Alex", Language: "English", DraftTag: "draft_0123456789abcdef"},
		{Direction: "bot_to_user", DraftTag: "draft_0123456789abcdef", StyleSamplesTag: "style_samples_fedcba9876543210",
			StyleProfileTag: "style_profile_fedcba9876543210"},
		{Direction: "user_to_bot", OwnerName: "Alex", DraftTag: "draft_0123456789abcdef"},
	} {
		before := renderWithout(t, "assistant/outbound_tone_adapt", toneAdaptToneCard, func() AssistantOutboundToneAdapt {
			if m.Direction != "bot_to_user" {
				m.StyleSamplesTag, m.StyleProfileTag = "", ""
			}
			return m
		}())
		if got := RenderAssistantOutboundToneAdapt(m); got != before {
			t.Fatalf("%s: no card changed the prompt:\n%s\nwant\n%s", m.Direction, got, before)
		}
		m.ToneCard = testToneBlock
		got := RenderAssistantOutboundToneAdapt(m)
		if m.Direction != "bot_to_user" {
			if got != before {
				t.Fatalf("user_to_bot carries the card:\n%s", got)
			}
			continue
		}
		if !strings.HasSuffix(got, "\n\n"+testToneBlock) || !strings.Contains(got, "NEVER include <tone-card> or </tone-card>") ||
			!strings.Contains(got, "(and the wording the tone card asks for)") || !strings.Contains(got, "\n- Word the owner's voice as the tone card") {
			t.Fatalf("bot_to_user prompt with a card:\n%s", got)
		}
	}
}
