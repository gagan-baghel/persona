package agy

import (
	agytranscript "github.com/nwverse/persona/server/internal/agentexec/agy/transcript"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// agyStep/agyToolCall are the transcript step shapes the background engine reads.
type (
	agyStep     = agytranscript.AgyStep
	agyToolCall = agytranscript.AgyToolCall
)

// procKind classifies a shell process for finite-shell detection. The values are
// untyped integers so the library introduces no named-primitive ratchet.
const (
	procOther = iota
	procWait
	procPart
	procWorker
)

var (
	bgUUIDRe         = lazyre.New(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	bgEmbeddedUUIDRe = lazyre.New(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
)

// BackgroundMaxRunning bounds the running tasks retained per session.
const BackgroundMaxRunning = 50

func bgFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
