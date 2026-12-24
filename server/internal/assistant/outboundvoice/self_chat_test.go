package outboundvoice

import (
	"slices"
	"testing"
)

func TestIsSelfChatLabelAndIdentifier(t *testing.T) {
	all := CanonicalSelfChatLabels()
	if len(all) == 0 {
		t.Fatal("CanonicalSelfChatLabels returned empty slice")
	}
	// Defensive copy check.
	snapshot := slices.Clone(all)
	all[0] = "MUTATED"
	if CanonicalSelfChatLabels()[0] != snapshot[0] {
		t.Fatal("CanonicalSelfChatLabels did not return a defensive copy")
	}

	for _, alias := range snapshot {
		if !IsSelfChatLabel(alias) {
			t.Fatalf("IsSelfChatLabel(%q) = false, want true", alias)
		}
		if !IsSelfChatIdentifier(alias) {
			t.Fatalf("IsSelfChatIdentifier(%q) = false, want true", alias)
		}
		if !IsSelfChatIdentifier("lark-" + alias) {
			t.Fatalf("IsSelfChatIdentifier(%q) = false, want true", "lark-"+alias)
		}
		if !IsSelfChatIdentifier("wechat:" + alias) {
			t.Fatalf("IsSelfChatIdentifier(%q) = false, want true", "wechat:"+alias)
		}
	}

	// Normalization variants: case, separators, fullwidth parens/spaces, invisible Cf runes.
	variants := []string{
		"  Self  ",
		"MYSELF",
		"Self-Chat",
		"self_chat",
		"Note-to-Self",
		"SAVED_MESSAGES",
		"File_Helper",
		"File/Transfer",
		"FILEHELPER",
		"Keep\u3000Memo",
		"Keepメモ",
		"我（自己）",
		"我(自己)",
		"我 (自己)",
		"我 ( 自己 )",
		"\u200b文件传输助手",
		"  文件传输助手  ",
		"ファイル転送アシスタント",
	}
	for _, raw := range variants {
		if !IsSelfChatLabel(raw) {
			t.Fatalf("IsSelfChatLabel(%q) = false, want true", raw)
		}
	}

	// Identifier-specific forms with source prefixes.
	idForms := []string{
		"wechat-filehelper",
		"lark-self",
		"lark:self",
		"telegram-saved_messages",
		"signal-note-to-self",
		"lark-文件传输助手",
		"  wechat-file_helper  ",
		"\u200bwechat:filehelper",
	}
	for _, raw := range idForms {
		if !IsSelfChatIdentifier(raw) {
			t.Fatalf("IsSelfChatIdentifier(%q) = false, want true", raw)
		}
	}

	// Negative / non-self labels and IDs must never match.
	negatives := []string{
		"",
		"   ",
		"Alice",
		"Team Group",
		"Self Service Portal",
		"File Helper Bot Team",
		"Saved Messages Archive Team",
		"f_peer_dm",
		"lark-f_peer_dm",
		"lark-f_self_dm",
		"oc_chat_123",
		"文件传输助手讨论群",
		"我自己的项目群",
		"自分たちのチーム",
	}
	for _, raw := range negatives {
		if IsSelfChatLabel(raw) {
			t.Fatalf("IsSelfChatLabel(%q) = true, want false", raw)
		}
		if IsSelfChatIdentifier(raw) {
			t.Fatalf("IsSelfChatIdentifier(%q) = true, want false", raw)
		}
	}
}
