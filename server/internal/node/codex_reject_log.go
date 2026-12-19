package node

import (
	"fmt"
	"time"
)

// codexRejectEvery is how long a refused endpoint waits between log lines while its handshakes keep being refused.
const codexRejectEvery = 5 * time.Minute

// codexReject is an endpoint's refused handshakes of one HTTP status since its last log line.
type codexReject struct {
	status   int
	count    int       // refusals not yet logged
	lastAt   time.Time // when the newest counted refusal returned
	lastLine time.Time // when this key's last line was written
}

// noteRejected records that a handshake to endpoint was refused with status at at, and returns the lines to log:
// the first refusal of an (endpoint, status) at once; then one line on the first refusal at least codexRejectEvery
// after the previous line; on a status change, a flush of the old status's pending count (with its own last_at) and
// the new status's first line. Callers hold r.mu.
func (r *codexRegistry) noteRejected(endpoint string, status int, at time.Time) []string {
	if r.rejects == nil {
		r.rejects = map[string]*codexReject{}
	}
	var lines []string
	k := r.rejects[endpoint]
	if k != nil && k.status != status {
		if k.count > 0 {
			lines = append(lines, codexRejectLine(endpoint, k.status, k.count, k.lastAt))
		}
		k = nil
	}
	if k == nil {
		r.rejects[endpoint] = &codexReject{status: status, lastAt: at, lastLine: at}
		return append(lines, codexRejectLine(endpoint, status, 1, at))
	}
	k.count++
	k.lastAt = at
	if at.Sub(k.lastLine) >= codexRejectEvery {
		lines = append(lines, codexRejectLine(endpoint, status, k.count, at))
		k.count, k.lastLine = 0, at
	}
	return lines
}

// noteReached forgets endpoint's refusals: its handshake went through. Callers hold r.mu.
func (r *codexRegistry) noteReached(endpoint string) {
	delete(r.rejects, endpoint)
}

func codexRejectLine(endpoint string, status, attempts int, lastAt time.Time) string {
	return fmt.Sprintf("codex dial rejected endpoint=%s status=%d attempts=%d last_at=%s",
		endpoint, status, attempts, lastAt.UTC().Format(time.RFC3339Nano))
}
