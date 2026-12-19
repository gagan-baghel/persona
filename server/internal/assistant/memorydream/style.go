package memorydream

import (
	"cmp"
	"context"
	"encoding/json"
	"html"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
)

var styleProgressFallbackMu sync.Mutex

const (
	StyleMaxPages      = 10
	StyleMaxWatermarks = 1024
)

type StyleSentStore interface {
	SentAsUsers(ctx context.Context, before int64, limit int, connector string) ([]db.SentAsUser, int64, error)
}

var _ StyleSentStore = (*db.DB)(nil)

type StyleEntityProgress = assistantwire.MemoryDreamStyleEntityCheckpoint
type StyleProgress = assistantwire.MemoryDreamStyleCheckpoint

func ScanStyleSentRows(ctx context.Context, ledger StyleSentStore, cutoff time.Time) ([]db.SentAsUser, bool) {
	var (
		before int64
		out    []db.SentAsUser
	)
	for range StyleMaxPages {
		if ctx.Err() != nil {
			return nil, false
		}
		page, next, err := ledger.SentAsUsers(ctx, before, db.SentAsUserMost, "")
		if err != nil {
			return nil, false
		}
		reachedCutoff := false
		for _, row := range page {
			if !row.At.IsZero() && row.At.Before(cutoff) {
				reachedCutoff = true
				break
			}
			out = append(out, row)
		}
		if reachedCutoff || next <= 0 || next == before {
			break
		}
		before = next
	}
	return out, true
}

func NodeSentConversationMessagePath(p string) (string, bool) {
	segs := strings.Split(strings.Trim(strings.TrimSpace(p), "/"), "/")
	if len(segs) == 3 &&
		segs[0] == "conversations" && segs[1] != "" && segs[1] != "*" &&
		segs[2] == "messages" {
		return segs[1], true
	}
	if len(segs) == 5 &&
		segs[0] == "conversations" && segs[1] != "" && segs[1] != "*" &&
		segs[2] == "messages" && segs[3] != "" && segs[3] != "*" &&
		segs[4] == "replies" {
		return segs[1], true
	}
	return "", false
}

func NormalizeStylePrivacyText(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' { // i18n-ignore: ASCII fullwidth normalization for PII screening
			return r - '！' + '!' // i18n-ignore: ASCII fullwidth normalization for PII screening
		}
		return r
	}, html.UnescapeString(s))
}

func stripDreamStyleExplicitTruncationMarker(s string) (trimmed string, hadMarker bool) {
	trimmed = strings.TrimSpace(s)
	for _, suffix := range []string{"[Message truncated]", "[message truncated]", "[truncated]"} {
		if before, ok := strings.CutSuffix(trimmed, suffix); ok {
			return strings.TrimSpace(before), true
		}
	}
	return trimmed, false
}

func stripDreamStyleEllipsis(s string) (trimmed string, hadEllipsis bool) {
	trimmed = strings.TrimSpace(s)
	for _, suffix := range []string{"...", "…"} {
		if before, ok := strings.CutSuffix(trimmed, suffix); ok {
			return strings.TrimSpace(before), true
		}
	}
	return trimmed, false
}

func IsStyleTruncationPseudoDiff(rawBefore, rawAfter, normBefore, normAfter string, clippedMinRunes int) bool {
	bTrim, bExplicit := stripDreamStyleExplicitTruncationMarker(normBefore)
	aTrim, aExplicit := stripDreamStyleExplicitTruncationMarker(normAfter)
	if bExplicit || aExplicit {
		if bTrim == "" || aTrim == "" || bTrim == aTrim {
			return true
		}
		if bExplicit && strings.HasPrefix(aTrim, bTrim) {
			return true
		}
		if aExplicit && strings.HasPrefix(bTrim, aTrim) {
			return true
		}
	}

	rawBeforeRunes := utf8.RuneCountInString(rawBefore)
	rawAfterRunes := utf8.RuneCountInString(rawAfter)
	bEllipTrim, bHasEllip := stripDreamStyleEllipsis(normBefore)
	aEllipTrim, aHasEllip := stripDreamStyleEllipsis(normAfter)
	bClippedEllip := bHasEllip && rawBeforeRunes >= clippedMinRunes
	aClippedEllip := aHasEllip && rawAfterRunes >= clippedMinRunes
	if bClippedEllip && (bEllipTrim == "" || bEllipTrim == aEllipTrim || strings.HasPrefix(aEllipTrim, bEllipTrim)) {
		return true
	}
	if aClippedEllip && (aEllipTrim == "" || aEllipTrim == bEllipTrim || strings.HasPrefix(bEllipTrim, aEllipTrim)) {
		return true
	}

	if rawBeforeRunes >= connector.SentTextMost || rawAfterRunes >= connector.SentTextMost {
		if strings.HasPrefix(normBefore, normAfter) || strings.HasPrefix(normAfter, normBefore) {
			return true
		}
		if bHasEllip && bEllipTrim != "" && strings.HasPrefix(normAfter, bEllipTrim) {
			return true
		}
		if aHasEllip && aEllipTrim != "" && strings.HasPrefix(normBefore, aEllipTrim) {
			return true
		}
	}
	return false
}

// StyleLangWatermarkKey partitions an entity's style watermark by language so approving or
// rejecting edits in one language never swallows held edits in another language of a bilingual chat.
func StyleLangWatermarkKey(entityKey string, lang assistantwire.MemoryDreamProposalLang) string {
	if entityKey == "" || !lang.Valid() {
		return entityKey
	}
	return entityKey + "|lang:" + string(lang)
}

// GlobalBoundaryWatermarkKey partitions global boundary watermarks by pattern so one pattern
// never swallows pending edits belonging to another boundary pattern.
func GlobalBoundaryWatermarkKey(pattern assistantwire.MemoryDreamBoundaryPattern) string {
	if !pattern.Valid() {
		return GlobalBoundaryEntityKey
	}
	return GlobalBoundaryEntityKey + ":" + string(pattern)
}

func MaxStyleWatermark(progress StyleProgress, keys []string) int64 {
	var best int64
	for _, k := range keys {
		if st, ok := progress.Entities[k]; ok && st.LastProcessedID > best {
			best = st.LastProcessedID
		}
	}
	return best
}

// MaxStyleWatermarkForLang returns the effective watermark for (peerKeys, lang), honoring both
// legacy entity-level keys as a floor and the language-partitioned watermark key.
func MaxStyleWatermarkForLang(progress StyleProgress, peerKeys []string, lang assistantwire.MemoryDreamProposalLang) int64 {
	best := MaxStyleWatermark(progress, peerKeys)
	if !lang.Valid() {
		return best
	}
	for _, k := range peerKeys {
		if st, ok := progress.Entities[StyleLangWatermarkKey(k, lang)]; ok && st.LastProcessedID > best {
			best = st.LastProcessedID
		}
	}
	return best
}

// MaxGlobalBoundaryWatermark returns the effective watermark for a global boundary pattern,
// honoring the legacy global:action_boundary key as a floor.
func MaxGlobalBoundaryWatermark(progress StyleProgress, pattern assistantwire.MemoryDreamBoundaryPattern) int64 {
	best := MaxStyleWatermark(progress, []string{GlobalBoundaryEntityKey})
	if pattern.Valid() {
		if st, ok := progress.Entities[GlobalBoundaryWatermarkKey(pattern)]; ok && st.LastProcessedID > best {
			best = st.LastProcessedID
		}
	}
	return best
}

// UpdateStyleProgressCAS applies mutate to the style progress setting using optimistic CAS
// revision retries so concurrent background runs and user approve/reject decisions never lose updates.
func UpdateStyleProgressCAS(ctx context.Context, store Store, key string, mutate func(*StyleProgress) bool) error {
	if store == nil {
		return ErrUnavailable
	}
	if st, ok := store.(revisionStore); ok {
		for range 8 {
			var progress StyleProgress
			rev, _, err := st.SettingWithRevision(ctx, key, &progress)
			if err != nil {
				return err
			}
			if !mutate(&progress) {
				return nil
			}
			_, saved, err := st.CompareSettingsRevisions(ctx, map[string]int64{key: rev}, map[string]any{key: progress})
			if err != nil || saved {
				return err
			}
		}
		return ErrActive
	}
	styleProgressFallbackMu.Lock()
	defer styleProgressFallbackMu.Unlock()
	var progress StyleProgress
	if _, err := store.Setting(ctx, key, &progress); err != nil {
		return err
	}
	if !mutate(&progress) {
		return nil
	}
	return store.PutSetting(ctx, key, progress)
}

func SetStyleWatermark(progress *StyleProgress, key string, id int64, now time.Time, oldestScannedID int64, cutoff time.Time) {
	if progress == nil || key == "" || id <= 0 {
		return
	}
	if progress.Entities == nil {
		progress.Entities = map[string]StyleEntityProgress{}
	}
	cur := progress.Entities[key]
	if id < cur.LastProcessedID {
		id = cur.LastProcessedID
	}
	progress.Entities[key] = StyleEntityProgress{
		LastProcessedID: id,
		UpdatedAt:       now,
	}
	pruneDreamStyleWatermarks(progress, oldestScannedID, cutoff)
}

func dreamStyleWatermarkExpired(st StyleEntityProgress, oldestScannedID int64, cutoff time.Time) bool {
	if oldestScannedID > 0 && st.LastProcessedID < oldestScannedID {
		return true
	}
	if !cutoff.IsZero() && !st.UpdatedAt.IsZero() && st.UpdatedAt.Before(cutoff) {
		return true
	}
	return false
}

func pruneDreamStyleWatermarks(progress *StyleProgress, oldestScannedID int64, cutoff time.Time) {
	if progress == nil || len(progress.Entities) <= StyleMaxWatermarks {
		return
	}
	type entry struct {
		key     string
		st      StyleEntityProgress
		expired bool
	}
	entries := make([]entry, 0, len(progress.Entities))
	for k, v := range progress.Entities {
		entries = append(entries, entry{
			key:     k,
			st:      v,
			expired: dreamStyleWatermarkExpired(v, oldestScannedID, cutoff),
		})
	}
	// Evict out-of-window expired watermarks first so active entities within the current
	// scan window (at most floor(MaxPages*SentAsUserMost/MinEdits) = 666 < 1024) are never
	// prematurely dropped and re-distilled in a daily loop.
	slices.SortFunc(entries, func(a, b entry) int {
		if a.expired != b.expired {
			if a.expired {
				return -1
			}
			return 1
		}
		if !a.st.UpdatedAt.Equal(b.st.UpdatedAt) {
			if a.st.UpdatedAt.Before(b.st.UpdatedAt) {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.st.LastProcessedID, b.st.LastProcessedID); c != 0 {
			return c
		}
		return cmp.Compare(a.key, b.key)
	})
	drop := len(entries) - StyleMaxWatermarks
	for i := range drop {
		delete(progress.Entities, entries[i].key)
	}
}

// DecodeStringOrList decodes a JSON string or array of strings into trimmed non-empty entries.
func DecodeStringOrList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if s := strings.TrimSpace(single); s != "" {
			return []string{s}
		}
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		var out []string
		for _, item := range list {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
