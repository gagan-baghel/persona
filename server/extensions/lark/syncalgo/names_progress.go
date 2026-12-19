package syncalgo

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/syncalgo/internal/wire"
)

// Each scan resumes on its next page only for senders checked on all earlier
// pages. Keep misses and finished scans for one retry interval, never the member list.
const (
	NamesRetryAfter   = 7 * 24 * time.Hour // a lookup that found nothing, or a scan that ended, is tried again after this
	namesProgressMost = 5000               // entries of each kind kept, the newest first
	memberScansMost   = 500                // member list scans kept
)

type NamesProgress = wire.NamesProgress
type MemberScan = wire.MemberScan

// ParseNamesProgress reads a stored progress, dropping what is older than NamesRetryAfter; anything unreadable is a
// fresh start (a round never fails on metadata).
func ParseNamesProgress(raw string, now time.Time) *NamesProgress {
	p := &NamesProgress{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), p)
	}
	cutoff := now.Add(-NamesRetryAfter).Unix()
	for id, s := range p.Scans {
		if s == nil || s.At < cutoff {
			delete(p.Scans, id)
		}
	}
	for _, m := range []map[string]int64{p.Contact, p.Message, p.Mention} {
		for k, at := range m {
			if at < cutoff {
				delete(m, k)
			}
		}
	}
	return p
}

// Tried says whether key of m found nothing within NamesRetryAfter.
func Tried(m map[string]int64, key string) bool {
	_, ok := m[key]
	return ok
}

// Mark records that key found nothing at now.
func Mark(m *map[string]int64, key string, now time.Time) {
	if *m == nil {
		*m = map[string]int64{}
	}
	(*m)[key] = now.Unix()
}

// ScanFor is the stored scan of chatID usable for the senders wanted now (sorted), or nil when there is none or it
// was not checked for one of them.
func ScanFor(p *NamesProgress, chatID string, wanted []string) *MemberScan {
	s := p.Scans[chatID]
	if s == nil {
		return nil
	}
	for _, id := range wanted {
		if _, found := slices.BinarySearch(s.Seen, id); !found {
			return nil
		}
	}
	return s
}

// KeepScan remembers a page boundary and the sorted sender IDs checked so far.
func KeepScan(p *NamesProgress, chatID string, scan MemberScan) {
	if p.Scans == nil {
		p.Scans = map[string]*MemberScan{}
	}
	p.Scans[chatID] = &scan
}

// EncodeNamesProgress returns the progress to store, trimmed to its limits, or "" when there is nothing in it.
func EncodeNamesProgress(p *NamesProgress) string {
	trim := func(m map[string]int64, most int) map[string]int64 {
		if len(m) <= most {
			return m
		}
		keys := slices.Collect(maps.Keys(m))
		slices.SortFunc(keys, func(a, b string) int {
			return cmp.Or(cmp.Compare(m[b], m[a]), cmp.Compare(a, b))
		})
		out := make(map[string]int64, most)
		for _, k := range keys[:most] {
			out[k] = m[k]
		}
		return out
	}
	p.Contact = trim(p.Contact, namesProgressMost)
	p.Message = trim(p.Message, namesProgressMost)
	p.Mention = trim(p.Mention, namesProgressMost)
	if len(p.Scans) > memberScansMost {
		ats := map[string]int64{}
		for id, s := range p.Scans {
			ats[id] = s.At
		}
		kept := trim(ats, memberScansMost)
		for id := range p.Scans {
			if _, ok := kept[id]; !ok {
				delete(p.Scans, id)
			}
		}
	}
	if len(p.Scans) == 0 && len(p.Contact) == 0 && len(p.Message) == 0 && len(p.Mention) == 0 {
		return ""
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return string(raw)
}
