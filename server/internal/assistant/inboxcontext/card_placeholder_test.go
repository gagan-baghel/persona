package inboxcontext

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
)

func TestCardPlaceholdersRetainedInHistoryButExcludedFromOwnerStyle(t *testing.T) {
	store, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &kb.Engine{Store: store}
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 19, 10, 30, 0, 0, loc)

	chat := &kb.Chat{ID: "chat:oc_cards", Source: "chat", Name: "Alerts Room", Kind: "group"}
	if err := store.PutChat(chat); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendMessages(chat, []kb.Line{
		{At: now.Add(-6 * time.Hour), Sender: "MonitorBot", Text: "[卡片]"},
		{At: now.Add(-5 * time.Hour), Sender: "MonitorBot", Text: "[card]"},
		{At: now.Add(-270 * time.Minute), Sender: "MonitorBot", Text: "[カード]"},
		{At: now.Add(-4 * time.Hour), Sender: "Peer", Text: "[图片]"},
		{At: now.Add(-3 * time.Hour), Sender: "Peer", Text: "[Image]"},
		{At: now.Add(-150 * time.Minute), Sender: "Peer", Text: "[画像]"},
		{At: now.Add(-2 * time.Hour), Sender: "Alex", Text: "[卡片]"},
		{At: now.Add(-110 * time.Minute), Sender: "Alex", Text: "[card]"},
		{At: now.Add(-105 * time.Minute), Sender: "Alex", Text: "[カード]"},
		{At: now.Add(-100 * time.Minute), Sender: "Alex", Text: "收到，我马上看下"},
		{At: now.Add(-10 * time.Minute), Sender: "Peer", Text: "Current incoming ask"},
	}); err != nil {
		t.Fatal(err)
	}

	snap := NewItemSnapshot(
		"chat:oc_cards:9", "chat", "group",
		"Alerts Room", "Peer", "Current incoming ask",
		"10:20 Peer: Current incoming ask",
		chat.ID, "", "Alerts Room", "", now,
	)

	rc := BuildRichContext(eng, snap, nil, nil, "Alex", "English", loc, now, false, NewAgentSends(nil, true))
	if rc == nil {
		t.Fatal("expected non-nil rich context")
	}
	if !strings.Contains(rc.ExtraHistory, "[卡片]") || !strings.Contains(rc.ExtraHistory, "[card]") || !strings.Contains(rc.ExtraHistory, "[カード]") {
		t.Fatalf("expected [卡片], [card], and [カード] retained in rich ExtraHistory, got:\n%s", rc.ExtraHistory)
	}
	if strings.Contains(rc.ExtraHistory, "[图片]") || strings.Contains(rc.ExtraHistory, "[Image]") || strings.Contains(rc.ExtraHistory, "[画像]") {
		t.Fatalf("expected [图片], [Image], and [画像] stripped from rich ExtraHistory, got:\n%s", rc.ExtraHistory)
	}

	bg := BuildDraftContext(eng, snap, nil, nil, "Alex", "English", "", loc, now, false, true, NewAgentSends(nil, true))
	if bg == nil {
		t.Fatal("expected non-nil draft context")
	}
	if !strings.Contains(bg.ExtraHistory, "[卡片]") || !strings.Contains(bg.ExtraHistory, "[card]") || !strings.Contains(bg.ExtraHistory, "[カード]") {
		t.Fatalf("expected [卡片], [card], and [カード] retained in draft ExtraHistory, got:\n%s", bg.ExtraHistory)
	}
	if strings.Contains(bg.ExtraHistory, "[图片]") || strings.Contains(bg.ExtraHistory, "[Image]") || strings.Contains(bg.ExtraHistory, "[画像]") {
		t.Fatalf("expected [图片], [Image], and [画像] stripped from draft ExtraHistory, got:\n%s", bg.ExtraHistory)
	}
	for _, sample := range bg.OwnerStyle {
		if strings.Contains(sample, "[卡片]") || strings.Contains(sample, "[card]") || strings.Contains(sample, "[カード]") {
			t.Fatalf("card placeholder leaked into draft OwnerStyle: %v", bg.OwnerStyle)
		}
	}
	if !slices.Contains(bg.OwnerStyle, "收到，我马上看下") {
		t.Fatalf("expected real owner sample kept in OwnerStyle, got %v", bg.OwnerStyle)
	}

	filtered := FilterOwnerStyleSamples([]string{"[卡片]", "[card]", "[カード]", "[图片]", "[画像]", "[card] [image]", "[卡片] [附件]", "[カード] [画像]", "好的，我看下"})
	if !slices.Equal(filtered, []string{"好的，我看下"}) {
		t.Fatalf("FilterOwnerStyleSamples = %v, want [好的，我看下]", filtered)
	}
	if !isDraftNoisePlaceholder("[card] [image]") || !isDraftNoisePlaceholder("[卡片] [附件]") || !isDraftNoisePlaceholder("[カード]") || !isDraftNoisePlaceholder("[カード] [画像]") || !isDraftNoisePlaceholder("[カード] [添付]") {
		t.Fatal("mixed card+media placeholder must be treated as draft noise")
	}
}
