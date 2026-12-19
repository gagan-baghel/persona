package approvaldurable

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// preparedRow is one prepared_approvals row as preparedStore keeps it.
type preparedRow struct {
	state                string
	createdAt, expiresAt time.Time
	envelope             []byte
}

// preparedStore is the platform's MemStore with the prepared_approvals rows and the interaction history in memory,
// so the component's store side runs without a database.
type preparedStore struct {
	*platformtest.MemStore
	rows    map[string]preparedRow
	records map[string]*db.InteractionRecord
}

var (
	_ preparedApprovalStore = (*preparedStore)(nil)
	_ interactionRecords    = (*preparedStore)(nil)
)

func newPreparedStore() *preparedStore {
	return &preparedStore{MemStore: &platformtest.MemStore{}, rows: map[string]preparedRow{}, records: map[string]*db.InteractionRecord{}}
}

func (s *preparedStore) SavePreparedApproval(_ context.Context, id string, createdAt, expiresAt time.Time, _, _, _, _, _ string, envelope []byte) error {
	s.rows[id] = preparedRow{state: db.PreparedApprovalPending, createdAt: createdAt, expiresAt: expiresAt, envelope: envelope}
	return nil
}

func (s *preparedStore) UpdatePreparedApprovalExpiry(_ context.Context, id string, _, expiresAt time.Time, envelope []byte) error {
	row := s.rows[id]
	row.expiresAt, row.envelope = expiresAt, envelope
	s.rows[id] = row
	return nil
}

func (s *preparedStore) GetPreparedApproval(_ context.Context, id string) (string, time.Time, time.Time, []byte, bool, error) {
	row, ok := s.rows[id]
	return row.state, row.createdAt, row.expiresAt, row.envelope, ok, nil
}

func (s *preparedStore) ClaimPreparedApprovalExecution(_ context.Context, id string, _, _ time.Time) (bool, string, error) {
	row, ok := s.rows[id]
	if !ok || row.state != db.PreparedApprovalPending {
		return false, row.state, nil
	}
	row.state = db.PreparedApprovalExecuting
	s.rows[id] = row
	return true, row.state, nil
}

func (s *preparedStore) FinishPreparedApproval(_ context.Context, id string, _ time.Time, state string) error {
	row := s.rows[id]
	row.state = state
	s.rows[id] = row
	return nil
}

func (s *preparedStore) ScanPreparedApprovalsByState(_ context.Context, state string, visit func(string, time.Time, time.Time, []byte) error) error {
	for _, id := range slices.Sorted(maps.Keys(s.rows)) {
		if row := s.rows[id]; row.state == state {
			if err := visit(id, row.createdAt, row.expiresAt, row.envelope); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *preparedStore) InteractionRecord(_ context.Context, id string) (*db.InteractionRecord, error) {
	return s.records[id], nil
}

// storedHost is a fakeHost on a preparedStore.
func storedHost(t *testing.T) (*fakeHost, *preparedStore) {
	h := newFakeHost(t)
	st := newPreparedStore()
	h.SetStore(st)
	return h, st
}

// sendCard is a message_send card on machine m1's session s1 and its durable descriptor (outbound_messages.go builds
// the root's, with the send's arguments and meta).
func sendCard(t *testing.T, id string, created, expires time.Time) (proto.Interaction, *approvalops.Durable) {
	t.Helper()
	ix := proto.Interaction{ID: id, Kind: proto.IxPermission, MachineID: "m1", SessionID: "s1", ToolName: "message_send", CreatedAt: created, ExpiresAt: expires, Resumable: true}
	d, err := approvalops.NewDurable(approvalops.FamilyMessageSend, "message_send", json.RawMessage(`{"channel":"mail","text":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	d = d.WithOrigin("m1", "s1").WithOccurrence(id, created, expires).WithOutcomeText("replaced", "denied", "unanswered")
	return ix, &d
}

// run carries answer r to durable card d out with d's family's executor, as a restored card's answer does.
func run(c *Component, d approvalops.Durable, r proto.Resolution) (string, error) {
	entry, ok := c.preparedExecutorFor(d.Family())
	if !ok {
		return "", approvalops.ErrNotApplied
	}
	return entry.execute(context.Background(), d, r)
}

func allow() proto.Resolution {
	yes := true
	return proto.Resolution{Allow: &yes}
}

// A card's descriptor is saved with its occurrence and an idempotency token of its own; a family without an executor,
// or a store without prepared approvals, keeps the card in memory only.
func TestPersistSavesTheCardsOccurrence(t *testing.T) {
	h, st := storedHost(t)
	c := New(h)
	created := time.Now().UTC().Truncate(time.Microsecond)
	ix, d := sendCard(t, "ix1", created, created.Add(time.Hour))
	saved, ok := c.Persist(context.Background(), ix, approvalops.Operation{Durable: d})
	if !ok || saved == nil {
		t.Fatal("the message_send card's descriptor was not saved")
	}
	if saved.InteractionID() != "ix1" || !saved.CreatedAt().Equal(created) || saved.IdempotencyToken() != "prep:ix1:"+created.Format(time.RFC3339Nano) {
		t.Fatalf("saved %s at %v with token %q", saved.InteractionID(), saved.CreatedAt(), saved.IdempotencyToken())
	}
	var stored approvalops.Durable
	if row, found := st.rows["ix1"]; !found || row.state != db.PreparedApprovalPending || json.Unmarshal(row.envelope, &stored) != nil {
		t.Fatalf("row %+v found %v", row, found)
	}
	if stored.Family() != approvalops.FamilyMessageSend || stored.MachineID() != "m1" {
		t.Fatalf("stored %s from %s", stored.Family(), stored.MachineID())
	}

	ext, err := approvalops.NewDurable(approvalops.FamilyExtConnector, "connector", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Persist(context.Background(), proto.Interaction{ID: "ix2"}, approvalops.Operation{Durable: &ext}); ok {
		t.Fatal("a family without an executor was saved")
	}
	plain := newFakeHost(t)
	if _, ok := New(plain).Persist(context.Background(), ix, approvalops.Operation{Durable: d}); ok {
		t.Fatal("saved on a store without prepared approvals")
	}
}

// A claim runs an answer once: the second claim is no longer claimable, and a row an execution began is uncertain.
func TestClaimRunsAnAnswerOnce(t *testing.T) {
	h, st := storedHost(t)
	c := New(h)
	created := time.Now().UTC()
	ix, d := sendCard(t, "ix1", created, created.Add(time.Hour))
	if err := c.Claim(context.Background(), ix, nil); err != nil {
		t.Fatalf("a card without a descriptor: %v", err)
	}
	st.rows["ix1"] = preparedRow{state: db.PreparedApprovalPending, createdAt: created}
	if err := c.Claim(context.Background(), ix, d); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := c.Claim(context.Background(), ix, d); !errors.Is(err, ErrExecutionUncertain) {
		t.Fatalf("claim of an executing row: %v, want ErrExecutionUncertain", err)
	}
	c.Finish(context.Background(), ix, d, TerminalState("resolved"))
	if got := st.rows["ix1"].state; got != db.PreparedApprovalCompleted {
		t.Fatalf("finished row %q", got)
	}
	if err := c.Claim(context.Background(), ix, d); !errors.Is(err, approvalops.ErrNotApplied) || errors.Is(err, ErrExecutionUncertain) {
		t.Fatalf("claim of a completed row: %v, want ErrNotApplied", err)
	}
}

func TestTerminalState(t *testing.T) {
	for status, want := range map[string]string{
		"resolved":  db.PreparedApprovalCompleted,
		"denied":    db.PreparedApprovalDenied,
		"expired":   db.PreparedApprovalExpired,
		"failed":    db.PreparedApprovalFailed,
		"cancelled": db.PreparedApprovalCancelled,
		"":          db.PreparedApprovalCancelled,
	} {
		if got := TerminalState(status); got != want {
			t.Errorf("TerminalState(%q) = %q, want %q", status, got, want)
		}
	}
}

// A restart never runs an interrupted execution again: the row and the card fail, the apps and the conversation are
// told, and an execution this manager still runs is left alone.
func TestReconcileInterruptedFailsClosed(t *testing.T) {
	h, st := storedHost(t)
	c := New(h)
	created := time.Now().UTC().Truncate(time.Microsecond)
	for _, id := range []string{"gone", "live"} {
		_, d := sendCard(t, id, created, created.Add(time.Hour))
		env, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		st.rows[id] = preparedRow{state: db.PreparedApprovalExecuting, createdAt: created, envelope: env}
	}
	h.live["live"] = created
	c.ReconcileInterrupted(context.Background())
	if got := st.rows["gone"].state; got != db.PreparedApprovalFailed {
		t.Fatalf("interrupted row %q, want failed", got)
	}
	if got := st.rows["live"].state; got != db.PreparedApprovalExecuting {
		t.Fatalf("the live execution's row %q", got)
	}
	want := []string{"end gone failed by " + db.EndedByCleared, "resolved gone", "journal gone failed finalized"}
	if !slices.Equal(h.asked, want) {
		t.Fatalf("asked %q, want %q", h.asked, want)
	}
}

// A waiting card comes back with its family's executor and the earlier of its two deadlines; one that never waited
// past the call's own wait gets the waiting window from its creation; a row that already ran or ended does not.
func TestRestoreLocked(t *testing.T) {
	h, st := storedHost(t)
	c := New(h)
	ctx := context.Background()
	created := time.Now().UTC().Truncate(time.Microsecond)
	ix, d := sendCard(t, "ix1", created, created.Add(time.Hour))
	env, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}

	if snap, err := c.ReadForRestore(ctx, st, ix); err != nil || snap.Found() {
		t.Fatalf("no row: %+v %v", snap, err)
	}
	if keep, _, cleanup := c.RestoreLocked(ix, RestoreSnapshot{}, nil); !keep || cleanup != "" {
		t.Fatalf("a card without a row: keep %v cleanup %q", keep, cleanup)
	}

	st.rows["ix1"] = preparedRow{state: db.PreparedApprovalPending, createdAt: created, expiresAt: created.Add(30 * time.Minute), envelope: env}
	snap, err := c.ReadForRestore(ctx, st, ix)
	if err != nil || !snap.Found() || snap.HasJournal() {
		t.Fatalf("pending row: found %v journal %v err %v", snap.Found(), snap.HasJournal(), err)
	}
	var armed approvalops.Operation
	var deadline time.Time
	keep, promote, cleanup := c.RestoreLocked(ix, snap, func(op approvalops.Operation, at time.Time) { armed, deadline = op, at })
	if !keep || cleanup != "" || !promote.IsZero() || !deadline.Equal(created.Add(30*time.Minute)) {
		t.Fatalf("keep %v promote %v cleanup %q deadline %v", keep, promote, cleanup, deadline)
	}
	if out, err := armed.Apply(ctx, allow()); err != nil || out != `{"sent":true}` {
		t.Fatalf("the restored card's answer: %q %v", out, err)
	}
	armed.Discard(ctx, "denied")
	want := []string{"send m1/s1 ix1", "discard send ix1 denied"}
	if !slices.Equal(h.asked, want) {
		t.Fatalf("asked %q, want %q", h.asked, want)
	}

	h.window = 2 * time.Hour
	if _, promote, _ := c.RestoreLocked(ix, snap, func(approvalops.Operation, time.Time) {}); !promote.Equal(created.Add(2 * time.Hour)) {
		t.Fatalf("promoted to %v, want the waiting window from creation", promote)
	}
	h.journal = true
	if snap, _ = c.ReadForRestore(ctx, st, ix); !snap.HasJournal() {
		t.Fatal("the journal's entry was not read")
	}
	if _, promote, _ := c.RestoreLocked(ix, snap, func(approvalops.Operation, time.Time) {}); !promote.IsZero() {
		t.Fatalf("a card past the call's wait promoted to %v", promote)
	}

	st.rows["ix1"] = preparedRow{state: db.PreparedApprovalExecuting, createdAt: created, expiresAt: created.Add(time.Hour), envelope: env}
	snap, _ = c.ReadForRestore(ctx, st, ix)
	if keep, _, cleanup := c.RestoreLocked(ix, snap, nil); keep || cleanup != db.PreparedApprovalExecuting {
		t.Fatalf("an executing row: keep %v cleanup %q", keep, cleanup)
	}
	st.rows["ix1"] = preparedRow{state: db.PreparedApprovalPending, createdAt: created, expiresAt: created.Add(-time.Minute), envelope: env}
	snap, _ = c.ReadForRestore(ctx, st, ix)
	if keep, _, cleanup := c.RestoreLocked(ix, snap, nil); keep || cleanup != db.PreparedApprovalExpired {
		t.Fatalf("an expired row: keep %v cleanup %q", keep, cleanup)
	}

	ix.ToolName = "restores_itself"
	if snap, _ := c.ReadForRestore(ctx, st, ix); snap.Found() {
		t.Fatal("read the row of a card that comes back by itself")
	}
}

// A card that cannot come back ends in its row, its history and, once the call stopped waiting, its journal.
func TestFinalizeUnrestoredEndsTheCard(t *testing.T) {
	h, st := storedHost(t)
	c := New(h)
	ctx := context.Background()
	created := time.Now().UTC().Truncate(time.Microsecond)
	ix, d := sendCard(t, "ix1", created, created.Add(-time.Minute))
	env, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	st.rows["ix1"] = preparedRow{state: db.PreparedApprovalPending, createdAt: created, expiresAt: created.Add(-time.Minute), envelope: env}
	h.journal = true
	snap, err := c.ReadForRestore(ctx, st, ix)
	if err != nil {
		t.Fatal(err)
	}
	c.FinalizeUnrestored(ctx, ix, snap, db.PreparedApprovalExpired)
	if got := st.rows["ix1"].state; got != db.PreparedApprovalExpired {
		t.Fatalf("row %q, want expired", got)
	}
	want := []string{"end ix1 expired", "resolved ix1", "journal ix1 expired finalized"}
	if !slices.Equal(h.asked, want) {
		t.Fatalf("asked %q, want %q", h.asked, want)
	}
}

// An own setting's card carries out only the owner's own yes, with what its card proposed; a sensitive change is
// never durable.
func TestAssistantSettingNeedsTheOwnersYes(t *testing.T) {
	h := newFakeHost(t)
	c := New(h)
	call := assistantwire.ToolCall{MachineID: "m1", SessionID: "s1"}
	card := proto.Interaction{ID: "ix1", CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour).UTC()}
	if BuildAssistantSetting(call, "persona_settings", "set", "k", json.RawMessage(`1`), i18n.Lang("en"), "p", "dg", true, false, card, "", "", "") != nil {
		t.Fatal("a sensitive change got a durable descriptor")
	}
	d := BuildAssistantSetting(call, "persona_settings", "set", "k", json.RawMessage(`1`), i18n.Lang("en"), "p", "dg", false, false, card, "", "", "")
	if d == nil {
		t.Fatal("no durable descriptor")
	}
	if _, err := run(c, *d, proto.Resolution{Dismiss: true}); !errors.Is(err, approvalops.ErrNotApplied) {
		t.Fatalf("a dismissed card: %v, want ErrNotApplied", err)
	}
	if len(h.asked) != 0 {
		t.Fatalf("a dismissed card asked %q", h.asked)
	}
	if out, err := run(c, *d, allow()); err != nil || out != "ok" {
		t.Fatalf("an allowed card: %q %v", out, err)
	}
	if want := []string{"own m1/s1 set k=1 en p dg"}; !slices.Equal(h.asked, want) {
		t.Fatalf("asked %q, want %q", h.asked, want)
	}
}

// A setting the hub keeps is applied or discarded by the hub, by card, and only an owner's own allow applies it.
func TestHubSettingGoesToTheHub(t *testing.T) {
	h := newFakeHost(t)
	h.hubKeeps = true
	c := New(h)
	d := BuildHubSetting(proto.Interaction{ID: "ix1", MachineID: "m1", SessionID: "s1"}, "", "", "")
	if d == nil || d.ToolName() != "persona_settings" {
		t.Fatalf("descriptor %+v", d)
	}
	if _, err := run(c, *d, proto.Resolution{Dismiss: true}); !errors.Is(err, approvalops.ErrNotApplied) {
		t.Fatalf("a dismissed card: %v, want ErrNotApplied", err)
	}
	if len(h.asked) != 0 {
		t.Fatalf("a dismissed card asked %q", h.asked)
	}
	if out, err := run(c, *d, allow()); err != nil || out != "applied" {
		t.Fatalf("applied %q %v", out, err)
	}
	entry, _ := c.preparedExecutorFor(approvalops.FamilyHubSetting)
	entry.discard(context.Background(), *d, "expired")
	if want := []string{"hub apply ix1", "hub discard ix1 expired"}; !slices.Equal(h.asked, want) {
		t.Fatalf("asked %q, want %q", h.asked, want)
	}
}
