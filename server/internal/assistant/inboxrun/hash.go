package inboxrun

import (
	"crypto/sha1"
	"encoding/hex"
)

// hashKey returns a stable 16-hex-char key for one record. It mirrors the
// root package's connectorInboxItemID shape so ids stay readable and unique
// per source when combined with the source id.
func hashKey(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// ItemID builds the inbox item id for a command source record. It matches the
// root's connectorInboxItemID: source+":"+sha1(thread+"\n"+last)[:8], where the
// thread is ThreadFor and last is the record key.
func ItemID(sourceID, recordKey string) string {
	thread := ThreadFor(sourceID, recordKey)
	sum := sha1.Sum([]byte(thread + "\n" + recordKey))
	return SourceID + ":" + hex.EncodeToString(sum[:8])
}

// ConnectorItemID mirrors the root's connectorInboxItemID formula for any
// source, so the root's id helper can be a one-line forward and call sites stay.
func ConnectorItemID(source, thread, last string) string {
	sum := sha1.Sum([]byte(thread + "\n" + last))
	return source + ":" + hex.EncodeToString(sum[:8])
}
