package urgentcall

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/nwverse/persona/server/internal/i18n"
)

// What urgent calls use of the root package's small helpers, here so they do not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// justMeNotice is what a tool that would notify the owner during a Just me turn says instead (the root's
// recording.go).
func justMeNotice(l i18n.Lang) string { return i18n.T(l, "assistant-meeting.just_me_notify") }
