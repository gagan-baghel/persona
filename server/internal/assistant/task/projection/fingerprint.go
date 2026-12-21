package projection

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Fingerprint is the stable digest of one Core summary together with its contribution to the list counts. The task
// revision and the live push change marker use it so a field or count change invalidates the cached revision.
func Fingerprint(task assistantwire.TaskSummary) [32]byte {
	var counts assistantwire.TaskListCounts
	Count(&counts, task.Phase)
	raw, _ := json.Marshal(struct {
		assistantwire.TaskSummary
		assistantwire.TaskListCounts
	}{task, counts})
	return sha256.Sum256(raw)
}

// RevisionDigest builds the opaque Core task revision token from the already-encoded revision metadata and the
// per-row fingerprints. The metadata carries the instance, write counter, settings and live direction labels; the
// fingerprints carry the projected rows. Sorting the views keeps the token independent of map iteration.
func RevisionDigest(meta []byte, views [][32]byte) string {
	slices.SortFunc(views, func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })
	digest := sha256.New()
	digest.Write(meta)
	for _, view := range views {
		digest.Write(view[:])
	}
	return `W/"tr-task-v1-` + hex.EncodeToString(digest.Sum(nil)[:16]) + `"`
}
