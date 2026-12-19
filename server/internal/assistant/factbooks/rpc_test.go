package factbooks

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// fakeStore is the in-memory ledger seam for component tests; it mimics the db primitive's normalization and the
// conflict/not-found mapping the root adapter performs.
type fakeStore struct {
	entries  map[string]proto.AssistantEntry
	writes   []assistantwire.FactbookStoreWrite
	next     assistantwire.FactbookStoreWritten
	writeErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{entries: map[string]proto.AssistantEntry{}}
}

func (s *fakeStore) Entry(_ context.Context, id string) (proto.AssistantEntry, error) {
	e, ok := s.entries[id]
	if !ok {
		return proto.AssistantEntry{}, ErrNotFound
	}
	return e, nil
}

func (s *fakeStore) WriteManaged(_ context.Context, w assistantwire.FactbookStoreWrite) (assistantwire.FactbookStoreWritten, error) {
	s.writes = append(s.writes, w)
	if s.writeErr != nil {
		return assistantwire.FactbookStoreWritten{}, s.writeErr
	}
	if s.next.Deduplicated || s.next.Entry.ID != "" {
		return s.next, nil
	}
	e := w.Entry
	db.NormalizeAssistantEntry(&e) // the real primitive normalizes before storing
	s.entries[string(e.ID)] = e
	return assistantwire.FactbookStoreWritten{Entry: e, ReplacedIDs: s.next.ReplacedIDs}, nil
}

type fakeHost struct {
	configs []assistantwire.FactbookConfig
	store   *fakeStore
	events  []assistantwire.AssistantEntriesChanged
}

func (h *fakeHost) Configs(context.Context) []assistantwire.FactbookConfig { return h.configs }
func (h *fakeHost) Store() Store                                           { return h.store }
func (h *fakeHost) EmitChange(_ context.Context, ev assistantwire.AssistantEntriesChanged) {
	h.events = append(h.events, ev)
}

func testConfigs() []assistantwire.FactbookConfig {
	return []assistantwire.FactbookConfig{
		{Slug: "open-book", Title: "Open", ExtensionSelfWrite: true},
		{Slug: "closed-book", Title: "Closed"},
		{Slug: "allow-book", Title: "Allow", ExtensionSelfWrite: true, AllowedExtensions: []string{"allowed-ext"}},
		{Slug: "other-book", Title: "Other", ExtensionSelfWrite: true},
	}
}

func testFact(book, slot string) proto.AssistantEntry {
	return proto.AssistantEntry{
		Type: "fact", Text: "value " + slot, By: "user", Trust: "user_verbatim",
		Fact: &proto.AssistantFactEntry{Book: book, Slot: slot, Kind: "state", Value: "v",
			VT: &proto.AssistantFactValidTime{F: "2026-12", P: "month"}},
	}
}

func writerCtx(ext string) context.Context {
	return assistantwire.WithEntriesWriter(context.Background(), ext, false)
}

func rpcCodeOf(err error) string {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

func TestWriteEntryHappyPathStampsExtensionAndEmits(t *testing.T) {
	h := &fakeHost{configs: testConfigs(), store: newFakeStore()}
	p := assistantwire.EntriesWriteParams{Entry: testFact("open-book", "career.level"), IdempotencyKey: "k1"}
	out, err := WriteEntry(writerCtx("ext-a"), h, p, time.Now())
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if out.ID != assistantwire.LedgerEntryID(out.Entry.ID) || out.HeadID != out.ID || out.Deduplicated {
		t.Fatalf("result ids: %+v", out)
	}
	if len(h.store.writes) != 1 {
		t.Fatalf("store writes = %d", len(h.store.writes))
	}
	stored := h.store.writes[0].Entry
	if stored.By != "ext-a" || stored.Trust != "agent" {
		t.Fatalf("publisher not stamped: by=%q trust=%q", stored.By, stored.Trust)
	}
	if stored.Source.UI != "" {
		t.Fatalf("owner UI source must be cleared: %+v", stored.Source)
	}
	if !slices.Contains(out.Entry.Tag, "factbook:open-book") {
		t.Fatalf("factbook tag not normalized on the stored result: %v", out.Entry.Tag)
	}
	if out.Entry.Fact == nil || out.Entry.Fact.Book != "open-book" || string(out.Entry.Fact.Kind) != "state" {
		t.Fatalf("fact payload: %+v", out.Entry.Fact)
	}
	if len(h.events) != 1 || h.events[0].Factbook != "open-book" || h.events[0].Rulebook != "" ||
		h.events[0].Status != "active" || h.events[0].RecordID != string(out.ID) {
		t.Fatalf("events: %+v", h.events)
	}
	// Record id is stable per extension+key and distinct across extensions/keys.
	if RecordID("write", "ext-a", "k1") != RecordID("write", "ext-a", "k1") ||
		RecordID("write", "ext-a", "k1") == RecordID("write", "ext-b", "k1") ||
		RecordID("write", "ext-a", "k1") == RecordID("write", "ext-a", "k2") ||
		RecordID("write", "ext-a", "") == RecordID("write", "ext-a", "") {
		t.Fatal("record id derivation not stable/distinct/random")
	}
}

func TestWriteEntryAuthorizationMatrix(t *testing.T) {
	cases := map[string]struct {
		ctx  context.Context
		book string
		ext  string
		want string
	}{
		"no identity":       {context.Background(), "open-book", "", "permission_denied"},
		"unknown book":      {writerCtx("ext-a"), "missing-book", "ext-a", "permission_denied"},
		"switch off":        {writerCtx("ext-a"), "closed-book", "ext-a", "permission_denied"},
		"allowlist miss":    {writerCtx("other-ext"), "allow-book", "other-ext", "permission_denied"},
		"allowlist hit":     {writerCtx("allowed-ext"), "allow-book", "allowed-ext", ""},
		"open book any ext": {writerCtx("any-ext"), "open-book", "any-ext", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := &fakeHost{configs: testConfigs(), store: newFakeStore()}
			p := assistantwire.EntriesWriteParams{Entry: testFact(tc.book, "s"), IdempotencyKey: "k"}
			_, err := WriteEntry(tc.ctx, h, p, time.Now())
			if tc.want == "" {
				if err != nil {
					t.Fatalf("expected success, got %v", err)
				}
				if len(h.store.writes) != 1 {
					t.Fatal("expected one store write")
				}
				return
			}
			if code := rpcCodeOf(err); code != tc.want {
				t.Fatalf("code = %q, want %q (err=%v)", code, tc.want, err)
			}
			if len(h.store.writes) != 0 {
				t.Fatal("denied write reached the store")
			}
		})
	}
}

func TestWriteEntryShapeAndBoundaryRejections(t *testing.T) {
	now := time.Now()
	cases := map[string]func() proto.AssistantEntry{
		"no fact part": func() proto.AssistantEntry {
			e := testFact("open-book", "s")
			e.Fact = nil
			return e
		},
		"rule part": func() proto.AssistantEntry {
			e := testFact("open-book", "s")
			e.Rule = &proto.AssistantEntryRule{Rulebook: "open-book", Key: "k"}
			return e
		},
		"decision part": func() proto.AssistantEntry {
			e := testFact("open-book", "s")
			e.Decision = &proto.AssistantEntryDecision{Options: []string{"a"}, Selected: []string{"a"}}
			return e
		},
		"wrong type": func() proto.AssistantEntry {
			e := testFact("open-book", "s")
			e.Type = "rule"
			return e
		},
		"past expiry": func() proto.AssistantEntry {
			e := testFact("open-book", "s")
			e.ExpiresAt = now.Add(-time.Hour)
			return e
		},
		"oversized value": func() proto.AssistantEntry {
			e := testFact("open-book", "s")
			e.Fact.Value = string(make([]byte, 2049))
			return e
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			h := &fakeHost{configs: testConfigs(), store: newFakeStore()}
			p := assistantwire.EntriesWriteParams{Entry: mk(), IdempotencyKey: "k"}
			_, err := WriteEntry(writerCtx("ext-a"), h, p, now)
			if code := rpcCodeOf(err); code != CodeInvalidParams {
				t.Fatalf("code = %q, want %q (err=%v)", code, CodeInvalidParams, err)
			}
			if len(h.store.writes) != 0 {
				t.Fatal("invalid entry reached the store")
			}
		})
	}
	// A malformed book slug that names no configured book is refused at the book lookup as permission_denied (the
	// same ordering as the rulebook path); the slug shape itself is rejected by the db validation tests.
	t.Run("malformed unconfigured book denied", func(t *testing.T) {
		h := &fakeHost{configs: testConfigs(), store: newFakeStore()}
		e := testFact("../x", "s")
		_, err := WriteEntry(writerCtx("ext-a"), h, assistantwire.EntriesWriteParams{Entry: e}, now)
		if code := rpcCodeOf(err); code != "permission_denied" {
			t.Fatalf("code = %q, want permission_denied (err=%v)", code, err)
		}
		if len(h.store.writes) != 0 {
			t.Fatal("denied write reached the store")
		}
	})
	// A future expiry is accepted.
	h := &fakeHost{configs: testConfigs(), store: newFakeStore()}
	e := testFact("open-book", "s")
	e.ExpiresAt = now.Add(time.Hour)
	if _, err := WriteEntry(writerCtx("ext-a"), h, assistantwire.EntriesWriteParams{Entry: e}, now); err != nil {
		t.Fatalf("future expiry rejected: %v", err)
	}
}

func TestWriteEntryScopeChecks(t *testing.T) {
	t.Run("cross-book replace denied", func(t *testing.T) {
		store := newFakeStore()
		other := testFact("other-book", "x")
		other.ID = "entry-other"
		db.NormalizeAssistantEntry(&other)
		store.entries["entry-other"] = other
		h := &fakeHost{configs: testConfigs(), store: store}
		p := assistantwire.EntriesWriteParams{Entry: testFact("open-book", "s"), ReplaceIDs: []assistantwire.LedgerEntryID{"entry-other"}}
		_, err := WriteEntry(writerCtx("ext-a"), h, p, time.Now())
		if rpcCodeOf(err) != "permission_denied" {
			t.Fatalf("cross-book replace: %v", err)
		}
	})
	t.Run("rule predecessor denied", func(t *testing.T) {
		store := newFakeStore()
		rule := proto.AssistantEntry{ID: "entry-rule", Type: "rule", By: "agent", Trust: "agent", Status: "active",
			Rule: &proto.AssistantEntryRule{Rulebook: "open-book", Key: "k"}}
		store.entries["entry-rule"] = rule
		h := &fakeHost{configs: testConfigs(), store: store}
		e := testFact("open-book", "s")
		e.Supersedes = "entry-rule"
		p := assistantwire.EntriesWriteParams{Entry: e}
		_, err := WriteEntry(writerCtx("ext-a"), h, p, time.Now())
		if rpcCodeOf(err) != "permission_denied" {
			t.Fatalf("rule predecessor: %v", err)
		}
	})
	t.Run("missing predecessor not found", func(t *testing.T) {
		h := &fakeHost{configs: testConfigs(), store: newFakeStore()}
		e := testFact("open-book", "s")
		e.Supersedes = "entry-missing"
		p := assistantwire.EntriesWriteParams{Entry: e}
		_, err := WriteEntry(writerCtx("ext-a"), h, p, time.Now())
		if rpcCodeOf(err) != "not_found" {
			t.Fatalf("missing predecessor: %v", err)
		}
	})
	t.Run("conflict mapped to rpc conflict", func(t *testing.T) {
		store := newFakeStore()
		store.writeErr = &assistantwire.FactbookConflict{CurrentHeadID: "head-2", ExistingID: "head-1", Reason: "the entry was changed"}
		h := &fakeHost{configs: testConfigs(), store: store}
		p := assistantwire.EntriesWriteParams{Entry: testFact("open-book", "s")}
		_, err := WriteEntry(writerCtx("ext-a"), h, p, time.Now())
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != assistantwire.CodeConflict {
			t.Fatalf("conflict not mapped: %v", err)
		}
	})
	t.Run("idempotent replay across books conflict", func(t *testing.T) {
		store := newFakeStore()
		store.next = assistantwire.FactbookStoreWritten{Deduplicated: true, Entry: proto.AssistantEntry{Fact: &proto.AssistantFactEntry{Book: "other-book"}}}
		h := &fakeHost{configs: testConfigs(), store: store}
		p := assistantwire.EntriesWriteParams{Entry: testFact("open-book", "s"), IdempotencyKey: "k"}
		_, err := WriteEntry(writerCtx("ext-a"), h, p, time.Now())
		if rpcCodeOf(err) != assistantwire.CodeConflict {
			t.Fatalf("cross-book idempotent replay: %v", err)
		}
	})
}

func TestWithdrawEntry(t *testing.T) {
	target := testFact("open-book", "career.level")
	target.ID = "entry-head"
	// A stored fact always carries the scope the write path defaulted (executor assistant); the synthetic target
	// mirrors that so the withdrawal's ledger validation sees a realistic row.
	target.Scope = proto.AssistantEntryScope{Executor: "assistant", Machine: []string{}, Project: []string{}}
	vtPtr := target.Fact.VT
	h := &fakeHost{configs: testConfigs(), store: newFakeStore()}
	p := assistantwire.EntriesWithdrawParams{ID: "entry-head", Status: assistantwire.EntryWithdrawSuperseded,
		Reason: "corrected", ExpectedHeadID: "entry-head", IdempotencyKey: "wd1"}
	out, err := WithdrawEntry(writerCtx("ext-a"), h, p, target)
	if err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if out.Entry.Supersedes != "entry-head" || out.Entry.Status != "superseded" || out.Entry.Text != "corrected" ||
		out.Entry.By != "ext-a" || out.Entry.Trust != "agent" || out.Entry.Fact == nil || out.Entry.Fact.Book != "open-book" {
		t.Fatalf("withdrawal record: %+v", out.Entry)
	}
	w := h.store.writes[0]
	if w.Entry.Fact.VT == vtPtr {
		t.Fatal("withdrawal shares the target's VT pointer; must deep-copy")
	}
	if w.Entry.Fact.VT == nil || w.Entry.Fact.VT.F != "2026-12" {
		t.Fatalf("deep-copied VT wrong: %+v", w.Entry.Fact.VT)
	}
	if len(h.events) != 1 || h.events[0].Factbook != "open-book" || h.events[0].Status != "superseded" ||
		h.events[0].ID != "entry-head" || h.events[0].RecordID != string(out.ID) {
		t.Fatalf("withdraw event: %+v", h.events)
	}

	// Policy denials.
	for name, ctx := range map[string]context.Context{
		"no identity": writerCtx(""),
		"switch off":  writerCtx("ext-a"),
	} {
		cfgs := testConfigs()
		if name == "switch off" {
			target2 := testFact("closed-book", "s")
			target2.ID = "entry-closed"
			h2 := &fakeHost{configs: cfgs, store: newFakeStore()}
			_, err := WithdrawEntry(writerCtx("ext-a"), h2, assistantwire.EntriesWithdrawParams{Status: assistantwire.EntryWithdrawWrong, Reason: "x"}, target2)
			if rpcCodeOf(err) != "permission_denied" {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		h2 := &fakeHost{configs: cfgs, store: newFakeStore()}
		_, err := WithdrawEntry(ctx, h2, assistantwire.EntriesWithdrawParams{Status: assistantwire.EntryWithdrawWrong, Reason: "x"}, target)
		if rpcCodeOf(err) != "permission_denied" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Over-long reason is invalid params.
	h3 := &fakeHost{configs: testConfigs(), store: newFakeStore()}
	big := strings.Repeat("x", MaxWithdrawReason+1)
	_, err = WithdrawEntry(writerCtx("ext-a"), h3, assistantwire.EntriesWithdrawParams{Status: assistantwire.EntryWithdrawWrong, Reason: big}, target)
	if rpcCodeOf(err) != CodeInvalidParams {
		t.Fatalf("long reason: %v", err)
	}
}

func TestScopeForDefaults(t *testing.T) {
	cfg := assistantwire.FactbookConfig{Scope: assistantwire.RulebookScope{Executor: "system", Machine: []string{"m1"}, Project: []string{"p1"}, Personal: true}}
	got := ScopeFor(cfg, proto.AssistantEntryScope{})
	if got.Executor != "system" || !slices.Equal(got.Machine, []string{"m1"}) || !slices.Equal(got.Project, []string{"p1"}) || !got.Personal {
		t.Fatalf("cfg scope not applied: %+v", got)
	}
	got = ScopeFor(assistantwire.FactbookConfig{}, proto.AssistantEntryScope{Executor: "any", Personal: true})
	if got.Executor != "any" || !got.Personal {
		t.Fatalf("entry scope overridden: %+v", got)
	}
	got = ScopeFor(assistantwire.FactbookConfig{}, proto.AssistantEntryScope{})
	if got.Executor != "assistant" {
		t.Fatalf("default executor = %q", got.Executor)
	}
}
