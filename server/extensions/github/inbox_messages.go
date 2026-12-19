package github

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/github/internal/wire"
)

const MessageLastPrefix = "gh-message:"

type MessageRecord = wire.MessageRecord
type MessageHead = wire.MessageHead

// Keep the IDs at the newest message time, including ones subsequently deleted. A timestamp alone loses same-second
// messages; recomputing from only surviving messages replays older ones. IDs are scoped by kind, not compared across APIs.
func newestMessageLast(messages []move, previous string) (last, newestID string) {
	previous = UnmarkedLast(previous)
	var head MessageHead
	if strings.HasPrefix(previous, MessageLastPrefix) {
		_ = json.Unmarshal([]byte(strings.TrimPrefix(previous, MessageLastPrefix)), &head)
	}
	known := make(map[string]bool, len(head.IDs))
	for _, id := range head.IDs {
		known[string(id)] = true
	}
	for _, message := range messages {
		if message.at.IsZero() || message.at.Before(head.At) {
			continue
		}
		if message.at.After(head.At) {
			head.At, known = message.at, map[string]bool{}
		}
		if !known[message.id] {
			newestID = message.id
		}
		known[message.id] = true
	}
	if head.At.IsZero() {
		return "", ""
	}
	head.IDs = make([]wire.MessageID, 0, len(known))
	for id := range known {
		head.IDs = append(head.IDs, wire.MessageID(id))
	}
	slices.Sort(head.IDs)
	raw, _ := json.Marshal(head)
	return MessageLastPrefix + string(raw), newestID
}

// MergeCursors updates the account's stored high-water marks in the same write.
func MergeCursors(records, updates map[string]MessageRecord, epoch uint64, now time.Time) map[string]MessageRecord {
	if records == nil {
		records = make(map[string]MessageRecord, len(updates))
	}
	for thread, record := range updates {
		records[thread] = record
	}
	cutoff := now.Add(-ForgetAfter)
	for key, record := range records {
		if LastEpoch(record.Last) != epoch || record.Seen.Before(cutoff) {
			delete(records, key)
		}
	}
	return records
}

func reviewVerb(state string) string {
	switch state {
	case "APPROVED":
		return "批准了" // i18n-ignore: existing GitHub review data
	case "CHANGES_REQUESTED":
		return "要求修改" // i18n-ignore: existing GitHub review data
	case "COMMENTED":
		return "评审了" // i18n-ignore: existing GitHub review data
	}
	return ""
}
