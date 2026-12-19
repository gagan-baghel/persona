package syncalgo

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/syncalgo/internal/wire"
)

const (
	pendingLinksMost       = 5000
	RecentLinkWindow       = 24 * time.Hour
	TransientLinkRetryWait = 15 * time.Minute
)

type LinkStatus = wire.LinkStatus

const (
	LinkPending      = wire.LinkPending
	LinkForbidden    = wire.LinkForbidden
	LinkScopeMissing = wire.LinkScopeMissing
	LinkFailed       = wire.LinkFailed
)

// linkRetryBackoff is the wait between automatic retries of forbidden (403) or scope_missing links when the binding's
// authorization has not visibly changed yet. Links are never permanently abandoned; the wait caps at 24 hours.
var linkRetryBackoff = []time.Duration{
	time.Hour,
	6 * time.Hour,
	24 * time.Hour,
}

type PendingLink = wire.PendingLink

// LinkRules applies the caller's discovery ranking and signal vocabulary
// when combining links. Missing fields in old queues imply a message mention.
type LinkRules struct {
	entryRank                           func(string) int
	canonicalSignals                    func([]string) []string
	messageEntry, searchEntry, mentions string
}

// NewLinkRules uses the same entry ranks and signal order as the caller's document index.
func NewLinkRules(rank func(string) int, signals func([]string) []string, messageEntry, searchEntry, mentions string) LinkRules {
	return LinkRules{
		entryRank: rank, canonicalSignals: signals,
		messageEntry: messageEntry, searchEntry: searchEntry, mentions: mentions,
	}
}

// CanonicalEntries normalizes discovery entries into a deduplicated slice ordered from strongest to weakest
// signal rank (with lexical tie-break) so entries[0] is always the strongest originating entry.
func (rules LinkRules) CanonicalEntries(entries []string) []string {
	var out []string
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" || slices.Contains(out, e) {
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b string) int {
		if ra, rb := rules.entryRank(a), rules.entryRank(b); ra != rb {
			return rb - ra
		}
		return strings.Compare(a, b)
	})
	return out
}

// Entries returns the canonical discovery entries for a queued link, defaulting to the message entry for
// message and external KB links (including legacy cursors persisted without Entries). A cursor entry carrying explicit
// non-mentions signals without Entries falls back to the search entry so it never synthesizes mentions.
func (rules LinkRules) Entries(it *PendingLink) []string {
	if it != nil {
		if entries := rules.CanonicalEntries(it.Entries); len(entries) > 0 {
			return entries
		}
		if sigs := rules.canonicalSignals(it.Signals); len(sigs) > 0 && !slices.Contains(sigs, rules.mentions) {
			return []string{rules.searchEntry}
		}
	}
	return []string{rules.messageEntry}
}

// CompactEntries canonicalizes entries for persistence, omitting the default message_link-only value.
func (rules LinkRules) CompactEntries(entries []string) []string {
	norm := rules.CanonicalEntries(entries)
	if len(norm) == 1 && norm[0] == rules.messageEntry {
		return nil
	}
	return norm
}

// Signals returns the canonical document signals for a queued link, defaulting to mentions for message
// and external KB links (including legacy cursors persisted without Signals).
func (rules LinkRules) Signals(it *PendingLink) []string {
	if it != nil {
		if sigs := rules.canonicalSignals(it.Signals); len(sigs) > 0 {
			return sigs
		}
	}
	return []string{rules.mentions}
}

// CompactSignals canonicalizes signals for persistence, omitting the default mentions-only value.
func (rules LinkRules) CompactSignals(signals []string) []string {
	sigs := rules.canonicalSignals(signals)
	if len(sigs) == 1 && sigs[0] == rules.mentions {
		return nil
	}
	return sigs
}

type PendingLinksState = wire.PendingLinksState
type LinkCandidate = wire.LinkCandidate
type LinkReference = wire.LinkReference

// ExternalLinks groups references by token, preferring a direct URL and
// the newest timestamp while retaining the first observed object type.
func ExternalLinks(refs []LinkReference) []LinkCandidate {
	var links []LinkCandidate
	index := map[string]int{}
	for _, ref := range refs {
		u := strings.TrimSpace(ref.URL)
		typ, tok, ok := DocLinkFromURL(u)
		if !ok {
			continue
		}
		if i, seen := index[tok]; seen {
			prev := &links[i]
			if ref.At.After(prev.MessageAt) {
				prev.MessageAt = ref.At
			}
			if strings.Contains(prev.URL, "/wiki/") && !strings.Contains(u, "/wiki/") {
				prev.URL = u
			}
			continue
		}
		index[tok] = len(links)
		links = append(links, LinkCandidate{Token: tok, ObjType: typ, URL: u, MessageAt: ref.At})
	}
	return links
}

// MergePendingLinks preserves existing tokens and aliases byte for byte on
// a no-op. A zero now makes all additions historical. Otherwise references
// within RecentLinkWindow have live priority.
func MergePendingLinks(existingCursor string, add []LinkCandidate, now time.Time) (string, int) {
	if len(add) == 0 {
		return existingCursor, 0
	}
	st := ParsePendingLinksState(existingCursor)
	byToken := map[string]*PendingLink{}
	byAlias := map[string]bool{}
	for i := range st.Items {
		it := &st.Items[i]
		if it.Token == "" || it.ObjType == "" {
			continue
		}
		byToken[it.Token] = it
		if it.Alias != "" {
			byAlias[it.Alias] = true
		}
	}
	added := 0
	for _, c := range add {
		if c.Token == "" || c.ObjType == "" {
			continue
		}
		if byToken[c.Token] != nil || byAlias[c.Token] {
			continue
		}
		msgAt := int64(0)
		if !c.MessageAt.IsZero() {
			msgAt = c.MessageAt.Unix()
		}
		byToken[c.Token] = &PendingLink{
			Token:     c.Token,
			ObjType:   c.ObjType,
			URL:       c.URL,
			MessageAt: msgAt,
			Backfill:  now.IsZero() || c.MessageAt.IsZero() || now.Sub(c.MessageAt) > RecentLinkWindow,
		}
		added++
	}
	if added == 0 {
		return existingCursor, 0
	}
	items := CollectAndTrimPendingLinks(byToken)
	raw, err := MarshalPendingLinksState(st.AuthEpoch, items)
	if err != nil {
		return existingCursor, 0
	}
	return raw, added
}

// ParsePendingLinksState treats missing or malformed queue metadata as an empty queue.
func ParsePendingLinksState(raw string) PendingLinksState {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return PendingLinksState{}
	}
	var st PendingLinksState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return PendingLinksState{}
	}
	return st
}

// MarshalPendingLinksState preserves the empty object used to clear a queue.
func MarshalPendingLinksState(epoch string, items []PendingLink) (string, error) {
	if len(items) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(PendingLinksState{AuthEpoch: epoch, Items: items})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// AuthEpoch fingerprints the binding's current user authorization (AuthorizedAt + sorted unique GrantedScopes).
// When the owner re-authorizes or gains new scopes, the epoch changes and blocked links wake up immediately.
func AuthEpoch(authorizedAt time.Time, grantedScopes []string) string {
	if authorizedAt.IsZero() && len(grantedScopes) == 0 {
		return ""
	}
	scopes := append([]string(nil), grantedScopes...)
	sort.Strings(scopes)
	uniq := scopes[:0]
	for _, s := range scopes {
		if s != "" && (len(uniq) == 0 || uniq[len(uniq)-1] != s) {
			uniq = append(uniq, s)
		}
	}
	var sb strings.Builder
	if !authorizedAt.IsZero() {
		sb.WriteString(strconv.FormatInt(authorizedAt.UTC().Unix(), 10))
	}
	sb.WriteByte('|')
	sb.WriteString(strings.Join(uniq, ","))
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:8])
}

// LinkRetryDelay returns the capped wait after a permission or scope failure.
func LinkRetryDelay(attempts int) time.Duration {
	if attempts <= 1 {
		return linkRetryBackoff[0]
	}
	idx := min(attempts-1, len(linkRetryBackoff)-1)
	return linkRetryBackoff[idx]
}

// Upsert merges a reference into the caller's queue and reports a change.
// A live reference newer than the last attempt clears a retry delay.
func (rules LinkRules) Upsert(links map[string]*PendingLink, item PendingLink, fromLiveRun bool) bool {
	if item.Token == "" || item.ObjType == "" {
		return false
	}
	cur := links[item.Token]
	if cur == nil {
		for _, existing := range links {
			if existing.Alias != "" && existing.Alias == item.Token {
				cur = existing
				break
			}
		}
	}
	if cur == nil {
		links[item.Token] = &item
		return true
	}
	changed := false
	if item.MessageAt > cur.MessageAt {
		cur.MessageAt = item.MessageAt
		changed = true
	}
	if !item.Backfill && cur.Backfill {
		cur.Backfill = false
		changed = true
	}
	if item.Alias != "" && cur.Alias == "" {
		cur.Alias = item.Alias
		changed = true
	}
	if item.Title != "" && cur.Title == "" {
		cur.Title = item.Title
		changed = true
	}
	if item.Edited > cur.Edited {
		cur.Edited = item.Edited
		changed = true
	}
	if item.URL != "" && (cur.URL == "" || (strings.Contains(cur.URL, "/wiki/") && !strings.Contains(item.URL, "/wiki/"))) {
		cur.URL = item.URL
		changed = true
	}
	if merged := rules.CompactEntries(append(rules.Entries(cur), rules.Entries(&item)...)); !slices.Equal(cur.Entries, merged) {
		cur.Entries = merged
		changed = true
	}
	if merged := rules.CompactSignals(append(rules.Signals(cur), rules.Signals(&item)...)); !slices.Equal(cur.Signals, merged) {
		cur.Signals = merged
		changed = true
	}
	if fromLiveRun && cur.Status != LinkPending && cur.RetryAfter != 0 && (item.MessageAt == 0 || item.MessageAt > cur.LastAttemptAt) {
		cur.RetryAfter = 0
		changed = true
	}
	return changed
}

// ResolveWiki combines the queued node with any existing direct link.
func (rules LinkRules) ResolveWiki(links map[string]*PendingLink, nodeToken string, doc PendingLink) *PendingLink {
	old := links[nodeToken]
	if old == nil {
		return nil
	}
	delete(links, nodeToken)

	merged := PendingLink{
		Token:     doc.Token,
		ObjType:   doc.ObjType,
		URL:       old.URL,
		Alias:     nodeToken,
		Title:     cmp.Or(old.Title, doc.Title),
		Entries:   rules.CompactEntries(rules.Entries(old)),
		Signals:   rules.CompactSignals(rules.Signals(old)),
		Edited:    max(old.Edited, doc.Edited),
		MessageAt: old.MessageAt,
		Backfill:  old.Backfill,
		Status:    old.Status,
		Reason:    old.Reason,
		Attempts:  old.Attempts,
	}
	if existing := links[doc.Token]; existing != nil {
		if merged.MessageAt > existing.MessageAt {
			existing.MessageAt = merged.MessageAt
		}
		if !merged.Backfill {
			existing.Backfill = false
		}
		if existing.Alias == "" {
			existing.Alias = nodeToken
		}
		if existing.Title == "" {
			existing.Title = merged.Title
		}
		if merged.Edited > existing.Edited {
			existing.Edited = merged.Edited
		}
		if existing.URL == "" {
			existing.URL = merged.URL
		}
		if entries := rules.CompactEntries(append(rules.Entries(existing), rules.Entries(&merged)...)); !slices.Equal(existing.Entries, entries) {
			existing.Entries = entries
		}
		if sigs := rules.CompactSignals(append(rules.Signals(existing), rules.Signals(&merged)...)); !slices.Equal(existing.Signals, sigs) {
			existing.Signals = sigs
		}
		if merged.Status == LinkPending && existing.Status != LinkPending {
			existing.RetryAfter = 0
		}
		return existing
	}
	links[doc.Token] = &merged
	return &merged
}

// comparePendingLinkPriority orders links for fetching:
// 1. Live / recent links (!Backfill) before historical backfill / remediation links (Backfill).
// 2. Fresh never-attempted links (Attempts == 0) before retries (Attempts > 0).
// 3. Newer message timestamps (MessageAt DESC) before older ones.
// 4. Deterministic token tie-breaker.
func comparePendingLinkPriority(a, b PendingLink) bool {
	if a.Backfill != b.Backfill {
		return !a.Backfill
	}
	aFresh := a.Attempts == 0 && a.Status == LinkPending
	bFresh := b.Attempts == 0 && b.Status == LinkPending
	if aFresh != bFresh {
		return aFresh
	}
	if a.MessageAt != b.MessageAt {
		return a.MessageAt > b.MessageAt
	}
	return a.Token < b.Token
}

// CollectAndTrimPendingLinks keeps the highest priority links for persistence, including deferred retries.
func CollectAndTrimPendingLinks(byToken map[string]*PendingLink) []PendingLink {
	items := make([]PendingLink, 0, len(byToken))
	for _, it := range byToken {
		items = append(items, *it)
	}
	sort.Slice(items, func(i, j int) bool {
		return comparePendingLinkPriority(items[i], items[j])
	})
	if len(items) > pendingLinksMost {
		items = items[:pendingLinksMost]
	}
	return items
}

// ReadyLinks returns the next page of due tokens in fetch order. The
// limit applies after excluding deferred retries.
func ReadyLinks(links map[string]*PendingLink, now time.Time, limit int) ([]string, bool) {
	nowSec := now.Unix()
	ready := make([]string, 0, len(links))
	for tok, it := range links {
		if it.RetryAfter > nowSec {
			continue
		}
		ready = append(ready, tok)
	}
	sort.Slice(ready, func(i, j int) bool {
		return comparePendingLinkPriority(*links[ready[i]], *links[ready[j]])
	})
	if len(ready) > limit {
		return ready[:limit], true
	}
	return ready, false
}
