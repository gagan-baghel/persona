package outboundvoice

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/voicelint"
)

const (
	// ShortCleanNoOpMaxZHRunes caps CJK-containing drafts eligible for zero-LLM fast-path no-op.
	ShortCleanNoOpMaxZHRunes = 24
	// ShortCleanNoOpMaxENWords caps pure-Latin drafts eligible for zero-LLM fast-path no-op.
	ShortCleanNoOpMaxENWords = 12
	// ShortCleanNoOpMaxENRunes caps total rune length for pure-Latin drafts so long single-token payloads never slip past word count.
	ShortCleanNoOpMaxENRunes = 160
)

var (
	zhProxyFramingRe = lazyre.New(`(?:代为|代转|代发|转达|代.{0,8}(?:同步|转达|通知|回复|反馈|告知)|替.{0,8}(?:同步|转达|通知|回复|反馈|告知)|机器人|助手|智能体|自动回复|自动发送|为您|请您|帮您|给您|向您|您好|老板|(?:他|她)说)`) // i18n-ignore: matches Chinese bot, polite, and proxy framing phrases
	enProxyFramingRe = lazyre.New(`(?i)\b(?:on\s+behalf\s+of|on\s+(?:his|her|their|[a-z]+['’]s)\s+behalf|sent\s+by|assistant|bot|my\s+owner|(?:asked|told)\s+me\s+to|forwarding|auto[\s-]?reply|says|(?:he|she)\s+(?:will|is|has|can|would|asked|said|confirmed|checked|mentioned)|(?:he|she)['’](?:ll|s|d))\b`)
	multiParaBreakRe = lazyre.New(`\n[ \t]*\n`)
)

// NormalizeToneNewlines normalizes CRLF and CR line endings to LF.
func NormalizeToneNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func isUnsafeToneBidiRune(r rune) bool {
	return r == 0x061C || r == 0x200E || r == 0x200F ||
		(r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069)
}

// StripUnsafeToneControls removes ANSI/CSI/OSC escape sequences, C0/C1 control
// characters (while preserving \n and \t), Unicode BiDi/line/paragraph controls,
// BOM, and invalid UTF-8 bytes without altering emoji ZWJ sequences or normal formatting.
func StripUnsafeToneControls(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i++
			if i >= len(s) {
				break
			}
			switch s[i] {
			case '[': // CSI
				i++
				for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
					i++
				}
				for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
					i++
				}
				if i < len(s) && s[i] >= 0x40 && s[i] <= 0x7e {
					i++
				}
			case ']': // OSC
				i++
				for i < len(s) {
					if s[i] == 0x07 {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
			default:
				if s[i] >= 0x40 && s[i] <= 0x5f {
					i++
				}
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			r == 0x2028 || r == 0x2029 || r == 0xFEFF || isUnsafeToneBidiRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// TryShortCleanNoOp reports whether a bot_to_user draft is already short, clean, first-person,
// and free of bot/proxy framing and voicelint findings, returning the sanitized text so the caller
// can skip KB/ledger lookup and LLM tone adaptation with zero tokens.
func TryShortCleanNoOp(text, direction, ownerName string) (string, bool) {
	if direction != "bot_to_user" {
		return "", false
	}
	cleaned := strings.TrimSpace(StripUnsafeToneControls(NormalizeToneNewlines(text)))
	if cleaned == "" || !utf8.ValidString(cleaned) {
		return "", false
	}
	if multiParaBreakRe.MatchString(cleaned) || strings.Contains(cleaned, "```") || strings.Contains(cleaned, "~~~") {
		return "", false
	}

	hasCJK := false
	for _, r := range cleaned {
		if isStyleCJK(r) {
			hasCJK = true
			break
		}
	}
	if hasCJK {
		if utf8.RuneCountInString(cleaned) > ShortCleanNoOpMaxZHRunes {
			return "", false
		}
	} else {
		if len(strings.Fields(cleaned)) > ShortCleanNoOpMaxENWords || utf8.RuneCountInString(cleaned) > ShortCleanNoOpMaxENRunes {
			return "", false
		}
	}

	if hasBotOrProxyFraming(cleaned, ownerName) {
		return "", false
	}

	rep := voicelint.LintMessage(cleaned)
	if len(rep.HardBlocks) > 0 || len(rep.SoftHints) > 0 {
		return "", false
	}
	return cleaned, true
}

func hasBotOrProxyFraming(cleaned, ownerName string) bool {
	if matchesOwnerName(cleaned, ownerName) {
		return true
	}
	if zhProxyFramingRe.MatchString(cleaned) || enProxyFramingRe.MatchString(cleaned) {
		return true
	}
	return hasNonSelfZheBian(cleaned)
}

func matchesOwnerName(cleaned, ownerName string) bool {
	owner := strings.TrimSpace(ownerName)
	if owner == "" {
		return false
	}
	lowerCleaned := strings.ToLower(cleaned)
	if strings.Contains(lowerCleaned, strings.ToLower(owner)) {
		return true
	}
	tokens := strings.FieldsFunc(owner, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	for _, tok := range tokens {
		if hasRawCJK(tok) {
			if utf8.RuneCountInString(tok) >= 2 && strings.Contains(cleaned, tok) {
				return true
			}
			continue
		}
		asciiLetters := 0
		for i := 0; i < len(tok); i++ {
			b := tok[i]
			if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') {
				asciiLetters++
			}
		}
		if asciiLetters >= 3 && containsASCIIWordCI(lowerCleaned, strings.ToLower(tok)) {
			return true
		}
	}
	return false
}

func isASCIIWordChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func containsASCIIWordCI(haystackLower, needleLower string) bool {
	if needleLower == "" {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(haystackLower[offset:], needleLower)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needleLower)
		leftOK := start == 0 || !isASCIIWordChar(haystackLower[start-1])
		rightOK := end == len(haystackLower) || !isASCIIWordChar(haystackLower[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

// hasNonSelfZheBian reports whether s contains "这边" not immediately preceded by "我".
func hasNonSelfZheBian(s string) bool {
	const marker = "这边" // i18n-ignore: matches Chinese proxy phrasing marker
	offset := 0
	for {
		idx := strings.Index(s[offset:], marker)
		if idx < 0 {
			return false
		}
		abs := offset + idx
		prev, _ := utf8.DecodeLastRuneInString(s[:abs])
		if abs == 0 || prev != '我' { // i18n-ignore: first-person pronoun preceding marker
			return true
		}
		offset = abs + len(marker)
	}
}
