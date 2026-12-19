package codexgoal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// WaitGeneration is the single identity of a task's goal-parked wait. A supervisor park and a
// structured runtime wait mean the same thing here. The root adapter maps its Todo shape onto the
// neutral inputs so this stays free of the assistant root package.
func WaitGeneration(done, parked bool, parkAt time.Time, phaseWaiting bool, state *assistantwire.TaskWaitState) (bool, string) {
	if done {
		return false, ""
	}
	if parked {
		return true, "park:" + parkAt.UTC().Format(time.RFC3339Nano)
	}
	if phaseWaiting && state != nil {
		// The generation names the wait itself, not the last runtime write: RuntimeAt is refreshed
		// by every report/projection, so tying the generation to it made one unchanged wait look like
		// a new generation and defeated the per-generation dedupe. The stable identity is the wait
		// kind, target and deadline; a genuinely new wait changes one of those fields and gets a
		// new digest.
		identity := struct {
			On     assistantwire.WaitKind       `json:"on"`
			Target assistantwire.TaskWaitTarget `json:"target"`
			Until  time.Time                    `json:"until"`
		}{state.WaitingOn, state.Target, state.Until}
		raw, _ := json.Marshal(identity)
		digest := sha256.Sum256(raw)
		return true, "wait:" + hex.EncodeToString(digest[:8])
	}
	return false, ""
}
