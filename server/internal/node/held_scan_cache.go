package node

import (
	"os"
	"sync"
	"time"
)

// heldScanCache memoizes the offset-scoped transcript take verdict for a kept held record (#26506 ARK P2).
//
// The once-per-second session-list rebuild calls reconcileHeldSends for every pane-less Claude with a kept record;
// without a cache each live record ran peerSeen, which opens the transcript and reads from the record's send offset
// to EOF. Long-lived unconfirmed (held=false) records stay for 24h while the active transcript keeps growing, so
// that became repeated, ever-larger suffix scans (up to heldSendMost=16 per rebuild). The verdict is bound to the
// transcript file's identity (modtime + size): an unchanged file reuses the cached verdict (only a stat), and any
// append/rotation changes the identity and triggers a fresh scan. Entries are pruned with the log's live record
// keys after each reconcile so the cache cannot grow beyond the kept records.
type heldScanCache struct {
	mu sync.Mutex
	m  map[string]heldScanEntry
}

type heldScanEntry struct {
	modTime time.Time
	size    int64
	taken   bool
}

func (c *heldScanCache) get(key string, modTime time.Time, size int64) (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || !e.modTime.Equal(modTime) || e.size != size {
		return false, false
	}
	return e.taken, true
}

func (c *heldScanCache) put(key string, modTime time.Time, size int64, taken bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]heldScanEntry{}
	}
	c.m[key] = heldScanEntry{modTime: modTime, size: size, taken: taken}
}

// prune drops cache entries whose record occurrence is no longer in the log for session id.
func (c *heldScanCache) prune(id string, liveKeys map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.m {
		// Keys are "<sessionID>\x00<recordKey>".
		if len(key) > len(id)+1 && key[:len(id)] == id && key[len(id)] == 0 {
			recordKey := key[len(id)+1:]
			if !liveKeys[recordKey] {
				delete(c.m, key)
			}
		}
	}
}

// heldRecordTaken reports whether the record's message is already taken in its session transcript, memoized on
// the transcript file identity. A stat/open failure falls through to the direct peerSeen result (which itself
// returns false on unreadable files) rather than caching an uncertain verdict.
func (n *Node) heldRecordTaken(path, sessionID string, h heldSend) bool {
	if path == "" {
		return false
	}
	offset := h.offset
	if offset <= 0 {
		offset = 0 // records created by older code/tests without an offset: whole-file needle match
	}
	key := sessionID + "\x00" + heldRecordKey(h)
	if st, err := os.Stat(path); err == nil {
		if taken, ok := n.heldScans.get(key, st.ModTime(), st.Size()); ok {
			return taken
		}
		taken := peerSeen(path, offset, peerNeedle(h.send.Text))
		n.heldScans.put(key, st.ModTime(), st.Size(), taken)
		return taken
	}
	return peerSeen(path, offset, peerNeedle(h.send.Text))
}
