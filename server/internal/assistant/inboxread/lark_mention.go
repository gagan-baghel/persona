// Lark duplicate-mention matching for the read model: matches duplicate Lark inbox mentions across the legacy CLI and
// current connector.
package inboxread

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	LarkCurrentMessages = "\n\nCurrent messages (new activity):\n"
	LarkBackground      = "\n\nBackground history (context only, not new requests):\n"
)

var LarkContextMessageLine = lazyre.New(`(?m)^\[\d{4}-\d\d-\d\dT[^\]\n]+\] `)

// MatchLarkMention returns a stable key only when both sources carry enough evidence that preview is the same current mention.
// Each tag is {key, name, value}. It performs no search and reads no additional messages.
func MatchLarkMention(source, kind, title, sender, last, preview, context string, updated time.Time, tags [][3]string) (string, bool) {
	if kind != "mention" || last == "" || updated.IsZero() || title == "" || sender == "" {
		return "", false
	}
	chat, senderName := "", ""
	for _, tag := range tags {
		if tag[0] == "chat" && tag[2] != "" && tag[2] != tag[1] && tag[1] == title {
			chat = tag[1]
		}
		if tag[0] == "sender" && tag[2] != "" && tag[2] != tag[1] && tag[1] == sender {
			senderName = tag[1]
		}
	}
	if chat == "" || senderName == "" {
		return "", false
	}
	minute := updated.UTC().Truncate(time.Minute)
	body := preview
	if source == "larkcli" {
		_, current, ok := strings.Cut(context, LarkCurrentMessages)
		if !ok {
			return "", false
		}
		current, _, _ = strings.Cut(current, LarkBackground)
		header := "[" + updated.Format(time.RFC3339) + "] " + sender
		var found bool
		body, found = strings.CutPrefix(current, header+"（@了我）: ") // i18n-ignore: stored source marker
		if !found || LarkContextMessageLine.MatchString(body) {
			return "", false
		}
		firstLine, _, _ := strings.Cut(body, "\n")
		if strings.TrimSpace(firstLine) != preview {
			return "", false
		}
	} else if !strings.HasSuffix(strings.TrimSpace(context), strings.TrimSpace(body)) {
		return "", false
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	first, rest, multiline := strings.Cut(strings.TrimSpace(body), "\n")
	if text, ok := strings.CutSuffix(first, "[害羞]"); ok { // i18n-ignore: source data
		first = text + "[表情]" // i18n-ignore: source data
	}
	if utf8.RuneCountInString(first) < 24 || strings.Contains(body, "…") {
		return "", false
	}
	if multiline {
		first += "\n" + rest
	}
	return chat + "\x00" + senderName + "\x00" + minute.Format(time.RFC3339) + "\x00" + first, true
}
