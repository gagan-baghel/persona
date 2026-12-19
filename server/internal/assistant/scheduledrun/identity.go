package scheduledrun

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// DispatchWaitID identifies one admitted scheduled occurrence.
func DispatchWaitID(taskID string, due, startedAt time.Time) string {
	sum := sha256.Sum256([]byte(taskID + "\x00" + due.UTC().Format(time.RFC3339Nano) + "\x00" + startedAt.UTC().Format(time.RFC3339Nano)))
	return "dispatch_" + hex.EncodeToString(sum[:12])
}

// ReceiptWaitID identifies one durable task-receipt recheck.
func ReceiptWaitID(machine, sid string, at time.Time) string {
	sum := sha256.Sum256([]byte(machine + "\x00" + sid + "\x00" + at.UTC().Format(time.RFC3339Nano)))
	return "receipt_" + hex.EncodeToString(sum[:12])
}
