// Package todolist writes manager to-do list responses and computes their wire validators.
//
//persona:layer application
package todolist

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ETag identifies the exact encoded bytes of a cacheable, unpaged to-do list response.
func ETag(body []byte) string {
	return `W/"tm1-` + hash128(body) + `"`
}

// WriteResponse replays a captured list response. A matching validator changes only the status and body.
// An untagged response always keeps its original status and body, even for If-None-Match: *.
func WriteResponse(w http.ResponseWriter, r *http.Request, header http.Header, status int, body []byte) {
	for key, values := range header {
		w.Header()[key] = append([]string(nil), values...)
	}
	if tag := header.Get("ETag"); tag != "" && assistantwire.WeakETagMatches(r.Header.Values("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if status != 0 {
		w.WriteHeader(status)
	}
	_, _ = w.Write(body)
}

// CountRevision mints the opaque revision a board-count snapshot is named by. Besides the process instance,
// the write counter and the effective settings fingerprint, it fingerprints the board totals themselves. A
// clock-driven projection boundary, such as a seen external run aging out of pending review, can change the
// totals without a to-do write. The old three-segment revision stayed the same across that boundary. Including
// the totals makes the client's base-revision mismatch path refresh the board before applying a write delta
// computed against the new counts.
func CountRevision(instance string, writes uint64, settingsRevision string, counts assistantwire.TodoBoardCounts) string {
	raw, _ := json.Marshal(counts)
	return instance + "." + strconv.FormatUint(writes, 10) + "." + settingsRevision + "." + hash128(raw)
}

func hash128(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:16])
}
