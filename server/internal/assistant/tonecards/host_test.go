package tonecards_test

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistant/tonecardstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// memSets is the store in memory: every revision saved, the same compare-and-set as Postgres.
type memSets struct {
	mu        sync.Mutex
	sets      []assistantwire.ToneSet // sets[i] is revision i+1
	approvals []assistantwire.ToneApprovalID
}

func (m *memSets) Current(context.Context) (assistantwire.ToneSet, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sets) == 0 {
		return assistantwire.ToneSet{Cards: []assistantwire.ToneCard{}, Bindings: []assistantwire.ToneBinding{}}, nil
	}
	return m.sets[len(m.sets)-1], nil
}

func (m *memSets) At(ctx context.Context, rev assistantwire.ToneRevision) (assistantwire.ToneSet, error) {
	if rev == 0 {
		return assistantwire.ToneSet{Cards: []assistantwire.ToneCard{}, Bindings: []assistantwire.ToneBinding{}}, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if rev < 0 || int(rev) > len(m.sets) {
		return assistantwire.ToneSet{}, tonecardstore.ErrNotFound
	}
	return m.sets[rev-1], nil
}

func (m *memSets) Save(_ context.Context, base assistantwire.ToneRevision, next assistantwire.ToneSet, _, _ string, approval assistantwire.ToneApprovalID) (assistantwire.ToneSet, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if int(base) != len(m.sets) || approval != "" && slices.Contains(m.approvals, approval) {
		return assistantwire.ToneSet{}, tonecardstore.ErrStale
	}
	m.approvals = append(m.approvals, approval)
	next.Revision = base + 1
	next.Cards = slices.Clone(next.Cards)
	next.Bindings = slices.Clone(next.Bindings)
	m.sets = append(m.sets, next)
	return next, nil
}

func (m *memSets) SavedBy(_ context.Context, approval assistantwire.ToneApprovalID) (assistantwire.ToneRevision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k := slices.Index(m.approvals, approval); approval != "" && k >= 0 {
		return assistantwire.ToneRevision(k + 1), nil
	}
	return 0, nil
}

func (m *memSets) CardVersion(_ context.Context, id assistantwire.ToneCardID) (v assistantwire.ToneCardVersion, _ error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, set := range m.sets {
		for _, c := range set.Cards {
			if c.ID == id {
				v = max(v, c.Version)
			}
		}
	}
	return v, nil
}

// fakeHost is the component's Host in its tests: a store, a clock the test moves, the owner's card kept in a list.
type fakeHost struct {
	mu      sync.Mutex
	store   tonecards.Sets
	now     time.Time
	name    string
	lang    assistantwire.ToneLang
	asks    []tonecards.Ask
	changed []assistantwire.ToneRevision
}

func newHost(store tonecards.Sets) *fakeHost {
	return &fakeHost{store: store, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), lang: assistantwire.ToneLangEN}
}

func (h *fakeHost) Store() tonecards.Sets { return h.store }

func (h *fakeHost) Now() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *fakeHost) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

func (h *fakeHost) Owner(context.Context) string { return "Alex" }

func (h *fakeHost) AssistantName(context.Context) string { return h.name }

func (h *fakeHost) Lang(context.Context) assistantwire.ToneLang { return h.lang }

func (h *fakeHost) AskOwner(_ context.Context, ask tonecards.Ask) (assistantwire.ToneApprovalID, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asks = append(h.asks, ask)
	return "ix_tone_proposal_test", nil
}

func (h *fakeHost) Proposal(_ context.Context, id assistantwire.ToneApprovalID) (assistantwire.ToneProposalStatus, error) {
	return assistantwire.ToneProposalStatus{Approval: id, State: assistantwire.ToneProposalApplied, Revision: 1}, nil
}

func (h *fakeHost) Changed(_ context.Context, rev assistantwire.ToneRevision) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changed = append(h.changed, rev)
}
