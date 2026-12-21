package outboundvoice

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
)

var (
	processBootEpochOnce sync.Once
	processBootEpochVal  string

	inFlightSendMu   sync.RWMutex
	inFlightSendRefs = map[int64]int{}
)

// ProcessBootEpoch returns a process-unique boot identifier shared across all pre-send
// write-ahead paths in this manager instance so startup reconciliation only transitions
// dangling pending rows left behind by prior boots.
func ProcessBootEpoch() string {
	processBootEpochOnce.Do(func() {
		var buf [8]byte
		if _, err := rand.Read(buf[:]); err != nil {
			processBootEpochVal = "boot_fallback"
			return
		}
		processBootEpochVal = "boot_" + hex.EncodeToString(buf[:])
	})
	return processBootEpochVal
}

// TrackInFlightSend registers a live pre-send sent_as_user row ID while transport executes
// and returns an idempotent release function.
func TrackInFlightSend(rowID int64) func() {
	if rowID <= 0 {
		return func() {}
	}
	inFlightSendMu.Lock()
	inFlightSendRefs[rowID]++
	inFlightSendMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			inFlightSendMu.Lock()
			if n := inFlightSendRefs[rowID]; n <= 1 {
				delete(inFlightSendRefs, rowID)
			} else {
				inFlightSendRefs[rowID] = n - 1
			}
			inFlightSendMu.Unlock()
		})
	}
}

// IsSendInFlight reports whether rowID is currently executing in this process.
func IsSendInFlight(rowID int64) bool {
	if rowID <= 0 {
		return false
	}
	inFlightSendMu.RLock()
	_, ok := inFlightSendRefs[rowID]
	inFlightSendMu.RUnlock()
	return ok
}
