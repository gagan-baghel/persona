// This file holds the owner's leading bracket-prefix rules for generated titles (e.g. "[体验测试]"):
// extracting the label from the start of the first message and placing it immediately before the
// topic of a "MMDD | kind | topic" title. Pure and stateless; the assistant root package calls
// these while assembling conversation and agent titles.
package titleguard

import (
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// leadingTagRe matches a bracket label the owner wrote at the very start of the first message, allowing
// leading whitespace and stripped tag blocks (the title input already has context blocks replaced by spaces).
var leadingTagRe = lazyre.New(`^\s*(?:<[^>]+>\s*)*([\[【][^\]】\r\n]{1,20}[\]】])`) // i18n-ignore: the full-width brackets the owner may type

// placeholders are bracket tokens that stand for an attached image/file rather than a user label.
var placeholders = map[string]bool{
	"图片": true, "照片": true, "图像": true, "截图": true, "附件": true, "文件": true, // i18n-ignore: placeholders chat apps write, matched
	"视频": true, "语音": true, "音频": true, "消息": true, "贴图": true, // i18n-ignore: placeholders chat apps write, matched
	"image": true, "photo": true, "screenshot": true, "attachment": true, "file": true,
	"video": true, "audio": true, "voice": true, "message": true, "img": true,
}

// LeadingTag returns the user's leading bracket prefix as written (e.g. "[体验测试]"), or "" when there
// is none or it is a media placeholder / too long to be a label (UX review G16: the auto title dropped
// "[体验测试]").
func LeadingTag(firstUser string) string {
	m := leadingTagRe.FindStringSubmatch(firstUser)
	if m == nil {
		return ""
	}
	tag := strings.TrimSpace(m[1])
	inner := strings.Trim(strings.TrimSpace(tag), "[]【】") // i18n-ignore: the label's brackets, as the owner typed them
	if inner == "" || utf8.RuneCountInString(inner) > 16 {
		return ""
	}
	if placeholders[strings.ToLower(strings.TrimSpace(inner))] {
		return ""
	}
	return tag
}

// StripLeadingTag removes a valid user leading bracket prefix from s and returns the prefix and the
// trimmed remainder. Media placeholders and overlong brackets are left untouched.
func StripLeadingTag(s string) (tag, rest string) {
	tag = LeadingTag(s)
	if tag == "" {
		return "", strings.TrimSpace(s)
	}
	loc := leadingTagRe.FindStringSubmatchIndex(s)
	if len(loc) < 4 {
		return "", strings.TrimSpace(s)
	}
	return tag, strings.TrimSpace(s[loc[3]:])
}

func tagInner(tag string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(tag), "[]【】")) // i18n-ignore: the label's brackets, as the owner typed them
}

func sameTag(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(tagInner(a), tagInner(b))
}

// NormalizeAgentLine extracts a clean candidate title from a model reply: strips reasoning blocks,
// drops chain-of-thought leakage, optionally takes the first non-empty line with folded spaces, and
// trims surrounding quotation marks.
func NormalizeAgentLine(raw string, firstLineOnly bool) string {
	cleaned := StripThinking(raw)
	if ReplyIsThinkingLeak(cleaned) {
		return ""
	}
	if firstLineOnly {
		cleaned = strings.Join(strings.Fields(FirstLine(cleaned)), " ")
	} else {
		cleaned = strings.TrimSpace(cleaned)
	}
	return strings.TrimSpace(strings.Trim(cleaned, "\"“”『』")) // i18n-ignore: punctuation normalization
}

// ApplyAgentTag preserves any leading bracket prefix the user wrote in firstUser on a generated Agent
// title while keeping the combined title within maxRunes. It returns the assembled title and its
// topic portion (after any leading tag). When the model already included the same tag (even with
// different ASCII/full-width brackets or ASCII case), the user's exact prefix is kept without
// duplication. A title consisting only of the tag yields ("", "").
func ApplyAgentTag(title, firstUser string, maxRunes int) (final, topic string) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", ""
	}
	wantTag := LeadingTag(firstUser)
	if wantTag == "" {
		return title, title
	}
	gotTag, rest := StripLeadingTag(title)
	if gotTag != "" && sameTag(gotTag, wantTag) {
		if rest == "" {
			return "", ""
		}
		if gotTag == wantTag && (maxRunes <= 0 || utf8.RuneCountInString(title) <= maxRunes) {
			return title, rest
		}
		topic = rest
	} else {
		topic = title
	}
	if maxRunes > 0 {
		if utf8.RuneCountInString(topic) > maxRunes {
			return "", ""
		}
		room := maxRunes - utf8.RuneCountInString(wantTag) - 1
		if room <= 0 {
			return "", ""
		}
		topic = clipTitleRoom(topic, room)
		if topic == "" {
			return "", ""
		}
	}
	return wantTag + " " + topic, topic
}

func clipTitleRoom(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	cut := max
	if isASCIIWordRune(runes[cut-1]) && isASCIIWordRune(runes[cut]) {
		for i := cut - 1; i > max/2; i-- {
			if runes[i] == ' ' {
				cut = i
				break
			}
		}
	}
	return strings.TrimRight(strings.TrimSpace(string(runes[:cut])), " -,:;/")
}

func isASCIIWordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// FinalizeAgentTitle cleans a model's Agent title reply, preserves any leading bracket prefix the user
// wrote in firstUser, and checks both the topic and the assembled title with valid.
func FinalizeAgentTitle(raw, firstUser string, maxRunes int, firstLineOnly bool, valid func(string) bool) string {
	cand := NormalizeAgentLine(raw, firstLineOnly)
	if cand == "" || strings.HasPrefix(cand, "-") || strings.HasPrefix(cand, "#") || strings.ContainsAny(cand, "\r\n<>`") {
		return ""
	}
	final, topic := ApplyAgentTag(cand, firstUser, maxRunes)
	if final == "" || topic == "" || !valid(topic) || !valid(final) {
		return ""
	}
	return final
}

// WithTag places the owner's bracket tag immediately before the topic of a "MMDD | kind | topic" title.
func WithTag(title, tag string) string {
	if tag == "" {
		return title
	}
	if i := strings.LastIndex(title, " | "); i >= 0 {
		return title[:i+3] + tag + " " + title[i+3:]
	}
	return tag + " " + title
}

// Compose builds the "MMDD | kind | topic" title for a generated conversation title and attaches the
// owner's leading tag exactly once: when the cut topic already begins with the tag (the fallback topic
// is cut from the first message), the tag is not drawn a second time.
func Compose(day, kind, topic, tag string) string {
	base := day + " | " + kind + " | " + topic
	if tag != "" && !strings.HasPrefix(strings.TrimSpace(topic), tag) {
		return WithTag(base, tag)
	}
	return base
}
