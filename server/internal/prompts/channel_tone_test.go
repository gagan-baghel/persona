package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A public mention's tone card is one context block of its own right after the public caution, in every language; an
// empty one adds no byte, and a private message never shows one.
func TestChannelMentionToneCard(t *testing.T) {
	for lang, language := range map[string]string{"en": "English", "ja": "日本語", "zh-Hans": ""} {
		t.Run(lang, func(t *testing.T) {
			m := ChannelMessage{Persona: true, Name: "Example Chat", Owner: "Alex", Plain: true, Public: true, Language: language,
				Chat: "Release chat", Text: "What changed?", Anchor: "original-request"}
			plain := RenderChannelMessage(m)
			m.ToneCard = RenderToneCard(toneCardFixture(lang, true))
			got := RenderChannelMessage(m)
			path := filepath.Join("testdata", "channel_mention_message.tone."+lang+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(path, []byte(got), 0600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("differs from %s:\n%s", path, got)
			}
			caution, rest, _ := strings.Cut(got, "</persona-context>\n")
			block, after, ok := strings.Cut(rest, "</persona-context>\n")
			if !ok || !strings.HasPrefix(block, `<persona-context kind="context" title="`) || !strings.HasSuffix(block, "\n"+m.ToneCard+"\n") ||
				caution+"</persona-context>\n"+after != plain || strings.Contains(caution, "tone-card") {
				t.Fatalf("the card is not one block right after the public caution:\n%s", got)
			}
			m.Public = false
			if private := RenderChannelMessage(m); strings.Contains(private, "tone-card") {
				t.Fatalf("a private message shows the card:\n%s", private)
			}
		})
	}
}

// A public mention in a conversation that carries the owner's own tone card says, in the public block, that the card
// does not apply to this reply; without one, not a byte changes.
func TestChannelMentionOwnerToneCardLine(t *testing.T) {
	lines := map[string]string{"English": "This conversation's tone card is for what the owner reads; it does not apply to this reply.\n",
		"日本語": "この会話のトーンカードはオーナーが読む文章のためのもので、この返信には適用されません。\n",
		"":    "这个对话的语气卡是写给用户本人看的，不适用于这条回复。\n"}
	for language, line := range lines {
		m := ChannelMessage{Persona: true, Name: "Example Chat", Owner: "Alex", Public: true, Language: language, Text: "What changed?"}
		plain := RenderChannelMessage(m)
		m.OwnerToneCard = true
		got := RenderChannelMessage(m)
		caution, _, _ := strings.Cut(got, "</persona-context>\n")
		if !strings.HasSuffix(caution, line) || strings.Replace(got, line, "", 1) != plain {
			t.Fatalf("%q: the line is not the public block's last:\n%s", language, got)
		}
		m.Public = false
		if private := RenderChannelMessage(m); strings.Contains(private, line) {
			t.Fatalf("%q: a private message says it:\n%s", language, private)
		}
	}
}
