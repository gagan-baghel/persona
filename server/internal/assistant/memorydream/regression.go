package memorydream

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/outboundscan"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

const (
	// RegressionPoolKey stores the CAS-protected FIFO ring buffer of anonymized fact/polarity regression cases.
	RegressionPoolKey = "assistant.memory_dream_regression_pool"
	// RegressionReportsKey stores body-free replay reports indexed by proposal fingerprint and execution versions.
	RegressionReportsKey = "assistant.memory_dream_regression_reports"
	// RegressionPoolCap bounds the ring buffer size.
	RegressionPoolCap = 64
)

var regressionFallbackMu sync.Mutex

// RegressionPool persists anonymized fact/polarity fixes separated from tone learning.
type RegressionPool struct{ store Store }

// RegressionPoolAt constructs a RegressionPool backed by store.
func RegressionPoolAt(store Store) RegressionPool { return RegressionPool{store: store} }

func (p RegressionPool) edit(ctx context.Context, change func(*assistantwire.MemoryDreamRegressionBook) (bool, error)) error {
	if p.store == nil {
		return ErrUnavailable
	}
	if st, ok := p.store.(revisionStore); ok {
		for range 8 {
			var book assistantwire.MemoryDreamRegressionBook
			rev, _, err := st.SettingWithRevision(ctx, RegressionPoolKey, &book)
			if err != nil {
				return err
			}
			write, err := change(&book)
			if err != nil || !write {
				return err
			}
			_, saved, err := st.CompareSettingsRevisions(ctx, map[string]int64{RegressionPoolKey: rev}, map[string]any{RegressionPoolKey: book})
			if err != nil || saved {
				return err
			}
		}
		return ErrActive
	}

	regressionFallbackMu.Lock()
	defer regressionFallbackMu.Unlock()
	var book assistantwire.MemoryDreamRegressionBook
	if _, err := p.store.Setting(ctx, RegressionPoolKey, &book); err != nil {
		return err
	}
	write, err := change(&book)
	if err != nil || !write {
		return err
	}
	return p.store.PutSetting(ctx, RegressionPoolKey, book)
}

func (p RegressionPool) load(ctx context.Context) (assistantwire.MemoryDreamRegressionBook, error) {
	var book assistantwire.MemoryDreamRegressionBook
	if p.store == nil {
		return book, ErrUnavailable
	}
	_, err := p.store.Setting(ctx, RegressionPoolKey, &book)
	return book, err
}

// Append sanitizes, deduplicates, and appends anonymized regression cases into the bounded ring buffer.
func (p RegressionPool) Append(ctx context.Context, incoming []assistantwire.MemoryDreamRegressionCase) (int, error) {
	if len(incoming) == 0 {
		return 0, nil
	}
	added := 0
	err := p.edit(ctx, func(book *assistantwire.MemoryDreamRegressionBook) (bool, error) {
		added = 0
		seenID := make(map[assistantwire.MemoryDreamRegressionID]bool, len(book.Cases))
		seenPair := make(map[string]bool, len(book.Cases))
		for _, c := range book.Cases {
			seenID[c.ID] = true
			seenPair[regressionDedupKey(c)] = true
		}
		changed := false
		for _, raw := range incoming {
			clean, ok := sanitizeRegressionCase(raw)
			if !ok {
				continue
			}
			pairKey := regressionDedupKey(clean)
			if seenID[clean.ID] || seenPair[pairKey] {
				continue
			}
			seenID[clean.ID] = true
			seenPair[pairKey] = true
			book.Cases = append(book.Cases, clean)
			added++
			changed = true
		}
		if len(book.Cases) > RegressionPoolCap {
			book.Cases = book.Cases[len(book.Cases)-RegressionPoolCap:]
		}
		return changed, nil
	})
	return added, err
}

// List returns a copy of all stored anonymized regression cases (oldest -> newest).
func (p RegressionPool) List(ctx context.Context) ([]assistantwire.MemoryDreamRegressionCase, error) {
	book, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	return slices.Clone(book.Cases), nil
}

// Count returns the number of stored anonymized regression cases.
func (p RegressionPool) Count(ctx context.Context) (int, error) {
	book, err := p.load(ctx)
	if err != nil {
		return 0, err
	}
	return len(book.Cases), nil
}

func sanitizeRegressionCase(c assistantwire.MemoryDreamRegressionCase) (assistantwire.MemoryDreamRegressionCase, bool) {
	if strings.TrimSpace(string(c.ID)) == "" {
		return assistantwire.MemoryDreamRegressionCase{}, false
	}
	before, okB := outboundvoice.AnonymizeDreamText(c.BeforeMasked)
	after, okA := outboundvoice.AnonymizeDreamText(c.AfterMasked)
	if !okB || !okA || before == after {
		return assistantwire.MemoryDreamRegressionCase{}, false
	}
	before = outboundvoice.ClipDreamRegressionText(before)
	after = outboundvoice.ClipDreamRegressionText(after)
	if before == "" || after == "" || kb.PrivateProfileLine(before) || kb.PrivateProfileLine(after) {
		return assistantwire.MemoryDreamRegressionCase{}, false
	}
	if outboundscan.HasSignal(NormalizeStylePrivacyText(before)) || outboundscan.HasSignal(NormalizeStylePrivacyText(after)) {
		return assistantwire.MemoryDreamRegressionCase{}, false
	}
	lang := c.Lang
	if !lang.Valid() {
		lang = assistantwire.MemoryDreamProposalLangZh
	}
	originKind := c.OriginKind
	if !originKind.Valid() {
		originKind = assistantwire.MemoryDreamRegressionOriginKindUnknown
	}
	editReason := c.EditReason
	if editReason != "" && !editReason.Valid() {
		editReason = ""
	}
	codes := slices.Clone(c.HardBlockCodes)
	slices.Sort(codes)
	codes = slices.Compact(codes)
	return assistantwire.MemoryDreamRegressionCase{
		ID:             c.ID,
		Lang:           lang,
		OriginKind:     originKind,
		EditReason:     editReason,
		HardBlockCodes: codes,
		BeforeMasked:   before,
		AfterMasked:    after,
		RecordedAt:     strings.TrimSpace(c.RecordedAt),
	}, true
}

func regressionDedupKey(c assistantwire.MemoryDreamRegressionCase) string {
	return string(c.Lang) + "\x00" + strings.ToLower(strings.TrimSpace(c.BeforeMasked)) + "\x00" + strings.ToLower(strings.TrimSpace(c.AfterMasked))
}
