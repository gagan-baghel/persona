package outboundvoice

import (
	"slices"
	"strings"
	"unicode"
)

// canonicalSelfChatLabels is the single source of truth for localized self-chat display titles
// and well-known self-chat identifiers shared by outboundcomposeadapt (message_send audience
// classification) and ownerstyle (voice-calibration privacy exclusion).
var canonicalSelfChatLabels = []string{
	"self",
	"myself",
	"self chat",
	"note to self",
	"saved messages",
	"file helper",
	"filehelper",
	"file transfer",
	"file transfer assistant",
	"file transfer helper",
	"keep memo",
	"文件传输助手",       // i18n-ignore: matches real localized self-chat display titles
	"文件傳輸助手",       // i18n-ignore: matches real localized self-chat display titles
	"檔案傳輸助手",       // i18n-ignore: matches real localized self-chat display titles
	"发给自己",         // i18n-ignore: matches real localized self-chat display titles
	"發給自己",         // i18n-ignore: matches real localized self-chat display titles
	"自己",           // i18n-ignore: matches real localized self-chat display titles
	"我(自己)",        // i18n-ignore: matches real localized self-chat display titles
	"已保存的消息",       // i18n-ignore: matches real localized self-chat display titles
	"已儲存的訊息",       // i18n-ignore: matches real localized self-chat display titles
	"自分",           // i18n-ignore: matches real localized self-chat display titles
	"自分用",          // i18n-ignore: matches real localized self-chat display titles
	"自分メモ",         // i18n-ignore: matches real localized self-chat display titles
	"自分へのメモ",       // i18n-ignore: matches real localized self-chat display titles
	"保存済みメッセージ",    // i18n-ignore: matches real localized self-chat display titles
	"ファイル転送",       // i18n-ignore: matches real localized self-chat display titles
	"ファイル転送アシスタント", // i18n-ignore: matches real localized self-chat display titles
	"keepメモ",       // i18n-ignore: matches real localized self-chat display titles
	"マイメモ",         // i18n-ignore: matches real localized self-chat display titles
}

var canonicalSelfChatLabelSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(canonicalSelfChatLabels))
	for _, label := range canonicalSelfChatLabels {
		set[label] = struct{}{}
	}
	return set
}()

// CanonicalSelfChatLabels returns a defensive copy of all normalized self-chat aliases recognized
// by IsSelfChatLabel.
func CanonicalSelfChatLabels() []string {
	return slices.Clone(canonicalSelfChatLabels)
}

// IsSelfChatLabel reports whether raw matches a known English, Chinese, or Japanese self-chat
// display title or bare alias (such as "Saved Messages", "File Helper", "文件传输助手", or
// "保存済みメッセージ") after case, separator, fullwidth-parenthesis, and control-char folding.
func IsSelfChatLabel(raw string) bool {
	norm := normalizeSelfChatLabel(raw)
	if norm == "" {
		return false
	}
	_, ok := canonicalSelfChatLabelSet[norm]
	return ok
}

// IsSelfChatIdentifier reports whether an opaque target, KB chat ID, or source chat ID names a
// self-chat either directly (e.g. "self", "filehelper", "文件传输助手") or after stripping a single
// channel/source prefix separated by ':' or '-' (e.g. "wechat-filehelper", "lark:self",
// "telegram-saved_messages").
func IsSelfChatIdentifier(raw string) bool {
	if IsSelfChatLabel(raw) {
		return true
	}
	cleaned := stripSelfChatInvisible(strings.TrimSpace(raw))
	if cleaned == "" {
		return false
	}
	if prefix, rest, ok := strings.Cut(cleaned, ":"); ok && isSelfChatSourcePrefix(prefix) && IsSelfChatLabel(rest) {
		return true
	}
	if prefix, rest, ok := strings.Cut(cleaned, "-"); ok && isSelfChatSourcePrefix(prefix) && IsSelfChatLabel(rest) {
		return true
	}
	return false
}

func stripSelfChatInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func normalizeSelfChatLabel(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
			return -1
		}
		switch r {
		case '_', '-', '/':
			return ' '
		case 0xFF08:
			return '('
		case 0xFF09:
			return ')'
		}
		return unicode.ToLower(r)
	}, strings.TrimSpace(raw))
	if cleaned == "" {
		return ""
	}
	norm := strings.Join(strings.Fields(cleaned), " ")
	norm = strings.ReplaceAll(norm, " (", "(")
	norm = strings.ReplaceAll(norm, "( ", "(")
	norm = strings.ReplaceAll(norm, " )", ")")
	return norm
}

func isSelfChatSourcePrefix(prefix string) bool {
	if prefix == "" || len(prefix) > 32 {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' {
			continue
		}
		return false
	}
	return true
}
