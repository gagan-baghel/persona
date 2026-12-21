package mailwire

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
)

// FolderKey preserves the original account-only INBOX key. Other names
// are case-sensitive and may contain delimiters used by saved cursors.
func FolderKey(account, mailbox string) string {
	if mailbox == "" || strings.EqualFold(mailbox, "INBOX") {
		return account
	}
	return account + ":m:" + base64.RawURLEncoding.EncodeToString([]byte(mailbox))
}

var mailSubjectPrefix = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?i)^\s*((re|fw|fwd|aw|回复|答复|转发)\s*[:：]\s*|\[[^\]]{1,30}\]\s*)+`) // i18n-ignore
})

// StripSubjectPrefix removes reply, forward, and mailing-list prefixes.
func StripSubjectPrefix(subject string) string {
	return mailSubjectPrefix().ReplaceAllString(subject, "")
}

// ThreadKey is the persisted Inbox key. Group subjectless mail by sender
// when known and preserve the original empty-subject hash otherwise.
func ThreadKey(subject, from string) string {
	s := strings.ToLower(strings.Join(strings.Fields(StripSubjectPrefix(subject)), " "))
	if sender := strings.TrimSpace(from); s == "" && sender != "" {
		s = "\x00from:" + strings.ToLower(sender)
	}
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:6])
}
