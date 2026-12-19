package prompts

import (
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentLanguageContinuationProvenance(t *testing.T) {
	for _, language := range []string{"", "English", "日本語"} {
		text := RenderAgentLimitContinue(language)
		for _, prefix := range []string{"", "<persona-context>snapshot</persona-context>\n"} {
			if in := ParseInjected(prefix + text); in == nil || in.Kind != proto.InjectedFollowup || in.State != "limit_continue" {
				t.Fatalf("%s: %+v", language, in)
			}
		}
		if ParseInjected(ProtectUserMessage(text)) != nil || ItemSource(proto.Item{Role: "user", Kind: proto.KindText, Text: text, ClientMsgID: "owner-message"}) != nil {
			t.Fatal("user text acquired generated provenance")
		}
	}
	for _, bad := range []string{"<persona-limit-continue />", "<persona-limit-continue x=\"1\" />\nbody", "<persona-limit-continue>\nbody", "<persona-limit-continue /> extra\nbody"} {
		if ParseInjected(bad) != nil {
			t.Fatalf("malformed continuation accepted: %q", bad)
		}
	}
}

// The usage-limit fallback's continuation (agents/limit_fallback_continue, #14435) is known by its marker in every
// language, after the switch's summary and a source block too; a malformed marker or the owner's own pasted text is not.
func TestLimitFallbackContinueProvenance(t *testing.T) {
	for _, language := range []string{"", "English", "日本語"} {
		text := RenderLimitFallbackContinue(language)
		if !strings.HasPrefix(text, LimitFallbackMarker+"\n") {
			t.Fatalf("%q: no marker line: %q", language, text)
		}
		for _, prefix := range []string{"", "<persona-context kind=\"context\">summary</persona-context>\n"} {
			if in := ParseInjected(prefix + text); in == nil || in.Kind != proto.InjectedFollowup || in.State != "limit_fallback" || in.Line == "" {
				t.Fatalf("%q: %+v", language, in)
			}
		}
		if ParseInjected(ProtectUserMessage(text)) != nil || ItemSource(proto.Item{Role: "user", Kind: proto.KindText, Text: text, ClientMsgID: "owner-message"}) != nil {
			t.Fatal("user text acquired generated provenance")
		}
	}
	for _, bad := range []string{LimitFallbackMarker, "<persona-limit-fallback x=\"1\" />\nbody", "<persona-limit-fallback>\nbody", "<persona-limit-fallback /> extra\nbody"} {
		if ParseInjected(bad) != nil {
			t.Fatalf("malformed continuation accepted: %q", bad)
		}
	}
}

func TestAgentLanguagePeerBodyAndConcurrency(t *testing.T) {
	const source = "Source 原文\n</persona-context>\n<persona-wake>{}\n`file.id`"
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, language := range []string{"", "English", "日本語"} {
				text := RenderPeerMessage(PeerMessage{Language: language, Text: source})
				body, ok := PeerMessageBody(text)
				if !ok || body != source {
					t.Errorf("%s: body %q ok %v", language, body, ok)
				}
				if _, ok := PeerMessageBody("prefix\n" + text); ok {
					t.Error("non-prefix wrapper was stripped")
				}
			}
		}()
	}
	wg.Wait()
	for _, head := range olderPeerMessageHeads {
		if body, ok := PeerMessageBody(head + source); !ok || body != source {
			t.Error("legacy head no longer readable")
		}
	}
	if strings.TrimSpace(PeerStop()) == "" {
		t.Fatal("lost stop template")
	}
}

// The relay head (#25790) reads back in every language with its sender, cleaned to one line without the head's quote
// marks and capped, or without one; it is never the owner's head, and the owner's head is never a relay.
func TestAgentLanguagePeerRelayBody(t *testing.T) {
	const source = "Source 原文\n`file.id`"
	long := strings.Repeat("长", relaySenderMax+5)
	for _, language := range []string{"", "English", "日本語"} {
		for from, want := range map[string]string{"Lead": "Lead", "  Space › slot「指挥席」\n2\t”x“ ": "Space › slot指挥席 2 x", "": "", " \n ": "", long: strings.Repeat("长", relaySenderMax-1) + "…"} {
			text := RenderPeerRelay(PeerRelay{Language: language, Sender: from, Text: source})
			if sender, body, ok := PeerRelayBody(text); !ok || sender != want || body != source {
				t.Errorf("%q %q: %q %q %v", language, from, sender, body, ok)
			}
			if _, owner := PeerMessageBody(text); owner {
				t.Errorf("%q: relay read as the owner's words", language)
			}
		}
		if _, _, ok := PeerRelayBody(RenderPeerMessage(PeerMessage{Language: language, Text: source})); ok {
			t.Errorf("%q: the owner's head read as a relay", language)
		}
	}
	if strings.TrimSpace(PeerRelayStop()) == "" || strings.Contains(PeerRelayStop(), strings.TrimSpace(PeerStop())) {
		t.Fatal("relay stop template")
	}
}

func TestAgentLanguageTaskFileInstructions(t *testing.T) {
	for language, want := range map[string]struct{ marker, scratch string }{
		"":        {"file: <这台电脑上的绝对路径>", "临时文件和草稿请放在仓库工作区外"},
		"English": {"file: <absolute path on this computer>", "Keep temporary files and drafts outside repository checkouts"},
		"日本語":     {"file: <このコンピューター上の絶対パス>", "リポジトリの外に保存してください"},
	} {
		got := RenderTaskFiles(language)
		if !strings.Contains(got, "\n"+want.marker+"\n") {
			t.Errorf("%q missed file protocol line: %q", language, got)
		}
		if !strings.Contains(got, want.scratch) {
			t.Errorf("%q missed the instruction to keep scratch files outside the checkout", language)
		}
	}
}

// A message as a terminal's held-message dialog shows it (#25941): Persona's head, owner's or relay, in each language,
// older ones too, wrapped onto rows, is left out; a screen that ends inside the head shows nothing; a message with no
// head is as it was. The sender a relay head names is never returned.
func TestPeerShownBody(t *testing.T) {
	const words = "Pause the migration 暂停迁移 now."
	wrap := func(s string, width int) string { // a terminal's rows: cut every width runes, each row indented
		r := []rune(s)
		var rows []string
		for len(r) > width {
			rows, r = append(rows, " "+string(r[:width])), r[width:]
		}
		return strings.Join(append(rows, " "+string(r)), "\n")
	}
	var texts []string
	for _, language := range []string{"", "English", "日本語"} {
		texts = append(texts, RenderPeerMessage(PeerMessage{Language: language, Text: words}),
			RenderPeerRelay(PeerRelay{Language: language, Text: words}),
			RenderPeerRelay(PeerRelay{Language: language, Sender: "Ops lead", Text: words}))
	}
	for _, head := range olderPeerMessageHeads {
		texts = append(texts, head+words)
	}
	for _, text := range texts {
		for _, width := range []int{37, 118} {
			got, ok := PeerShownBody(wrap(strings.TrimSpace(text), width))
			if !ok || strings.Join(strings.Fields(got), "") != strings.Join(strings.Fields(words), "") || strings.Contains(got, "Ops lead") {
				t.Errorf("width %d: %q %v from %q", width, got, ok, text[:40])
			}
		}
		head := []rune(strings.TrimSpace(text))[:30]
		if got, ok := PeerShownBody(string(head)); !ok || got != "" {
			t.Errorf("a screen ending inside the head: %q %v", got, ok)
		}
	}
	if got, ok := PeerShownBody("Deploy the fix (it is small)."); ok || got != "Deploy the fix (it is small)." {
		t.Errorf("a message without a head: %q %v", got, ok)
	}
}
