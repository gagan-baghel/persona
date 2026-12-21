package larksync

import (
	"time"

	"github.com/nwverse/persona/server/extensions/lark/syncalgo"
)

const namesRetryAfter = syncalgo.NamesRetryAfter

// Only the current round owns the member list. Its progress records the
// next page and the senders checked on every preceding page.
type namesProgress struct{ *syncalgo.NamesProgress }

func parseNamesProgress(raw string, now time.Time) *namesProgress {
	return &namesProgress{syncalgo.ParseNamesProgress(raw, now)}
}

func tried(m map[string]int64, key string) bool { return syncalgo.Tried(m, key) }

func mark(m *map[string]int64, key string, now time.Time) { syncalgo.Mark(m, key, now) }

func (p *namesProgress) scanFor(chatID string, wanted []string) *syncalgo.MemberScan {
	return syncalgo.ScanFor(p.NamesProgress, chatID, wanted)
}

func (p *namesProgress) keepScan(chatID string, l *chatMemberList, seen []string, startedAt int64) {
	syncalgo.KeepScan(p.NamesProgress, chatID, syncalgo.MemberScan{Next: l.next, Pages: l.pages, Done: l.done, Seen: seen, At: startedAt})
}

func (p *namesProgress) encode() string { return syncalgo.EncodeNamesProgress(p.NamesProgress) }
