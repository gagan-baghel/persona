package extmgr

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/proto"
)

// originCapturingConnector records what actions.do would be sent with: serve.CallFromContext(ctx) is exactly the
// call_from proc.Conn.DoRef puts on the wire, and the owner-caller mark the hub-side gate reads.
type originCapturingConnector struct {
	toggleStatusConnector
	mu    sync.Mutex
	froms []serve.CallFrom
	owner []bool
}

func (c *originCapturingConnector) Do(ctx context.Context, name string, args json.RawMessage) (string, error) {
	c.mu.Lock()
	c.froms = append(c.froms, serve.CallFromContext(ctx))
	c.owner = append(c.owner, connector.OwnerCallerOf(ctx))
	c.mu.Unlock()
	return c.toggleStatusConnector.Do(ctx, name, args)
}

func (c *originCapturingConnector) only(t *testing.T) (serve.CallFrom, bool) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.froms) != 1 {
		t.Fatalf("actions.do calls = %d, want 1", len(c.froms))
	}
	return c.froms[0], c.owner[0]
}

func newOriginTestManager(t *testing.T) (*Manager, *originCapturingConnector) {
	t.Helper()
	h := newTestManager(t)
	h.store = newSentLedgerStore()
	c := &originCapturingConnector{toggleStatusConnector: toggleStatusConnector{status: connector.Status{State: connector.StateOK}}}
	h.connectors = h.newConnectors(nil)
	h.registerConnectors()
	if err := h.addConnector(c); err != nil {
		t.Fatal(err)
	}
	return h, c
}

// foreignResolutionCtx is what an owner-resolution request may carry: another device, another conversation and an
// owner mark. None of it may reach the approved write.
func foreignResolutionCtx() context.Context {
	ctx := connector.WithCallContext(context.Background(), connector.CallContext{
		Track: "other", TrackKind: "other-kind", Categories: []string{"other"},
		ConversationID: "conv-resolver", OriginDeviceID: "dev_resolver",
	})
	return connector.WithOwnerCaller(ctx)
}

type originCase struct {
	name      string
	ctx       func() context.Context
	wantFrom  serve.CallFrom
	wantOwner bool
}

func originCases() []originCase {
	cats := func(c ...string) *[]string { s := append([]string{}, c...); return &s }
	full := func(categories []string) func() context.Context {
		return func() context.Context {
			ctx := connector.WithCallContext(context.Background(), connector.CallContext{
				Track: "main", TrackKind: "main", Categories: categories,
				ConversationID: "conv1", OriginDeviceID: "dev_phone",
			})
			return connector.WithOwnerCaller(ctx)
		}
	}
	return []originCase{
		{
			name:      "categories known",
			ctx:       full([]string{"work", "family"}),
			wantFrom:  serve.CallFrom{Track: "main", TrackKind: "main", Categories: cats("work", "family"), ConversationID: "conv1", OriginDeviceID: "dev_phone"},
			wantOwner: true,
		},
		{
			name:      "categories empty is general",
			ctx:       full([]string{}),
			wantFrom:  serve.CallFrom{Track: "main", TrackKind: "main", Categories: cats(), ConversationID: "conv1", OriginDeviceID: "dev_phone"},
			wantOwner: true,
		},
		{
			name:      "categories nil is not known",
			ctx:       full(nil),
			wantFrom:  serve.CallFrom{Track: "main", TrackKind: "main", ConversationID: "conv1", OriginDeviceID: "dev_phone"},
			wantOwner: true,
		},
		{
			// A background (unattended) owner call: no origin device, and it must stay without one.
			name: "background call without origin device",
			ctx: func() context.Context {
				ctx := connector.WithCallContext(context.Background(), connector.CallContext{Track: "main", Categories: []string{}})
				return connector.WithOwnerCaller(ctx)
			},
			wantFrom:  serve.CallFrom{Track: "main", Categories: cats()},
			wantOwner: true,
		},
		{
			// No CallContext and no owner mark at all (a node's agent call): nothing may be invented on replay.
			name:      "no call context",
			ctx:       func() context.Context { return connector.WithoutOwnerCaller(context.Background()) },
			wantFrom:  serve.CallFrom{},
			wantOwner: false,
		},
	}
}

func checkOrigin(t *testing.T, c *originCapturingConnector, tc originCase) {
	t.Helper()
	got, owner := c.only(t)
	if !reflect.DeepEqual(got, tc.wantFrom) {
		t.Fatalf("actions.do call_from = %s, want %s", originJSON(t, got), originJSON(t, tc.wantFrom))
	}
	if (got.Categories == nil) != (tc.wantFrom.Categories == nil) {
		t.Fatalf("categories nil = %v, want %v", got.Categories == nil, tc.wantFrom.Categories == nil)
	}
	if owner != tc.wantOwner {
		t.Fatalf("owner caller = %v, want %v", owner, tc.wantOwner)
	}
	// The wire form keeps the nil/[] difference and carries the origin device only when the call had one.
	raw := originJSON(t, got)
	var wire map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &wire)
	if _, ok := wire["categories"]; ok != (tc.wantFrom.Categories != nil) {
		t.Fatalf("wire categories present = %v in %s", ok, raw)
	}
	if _, ok := wire["origin_device_id"]; ok != (tc.wantFrom.OriginDeviceID != "") {
		t.Fatalf("wire origin_device_id present = %v in %s", ok, raw)
	}
}

func originJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

const originArgs = `{"channel":"general","text":"hello team"}`

// The card is answered inside the turn, but the coordinator runs Apply with the resolution's context.
func TestConnectorApprovalKeepsCallContextSynchronous(t *testing.T) {
	for _, tc := range originCases() {
		t.Run(tc.name, func(t *testing.T) {
			h, c := newOriginTestManager(t)
			allow := true
			h.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
				text, err := op.Apply(foreignResolutionCtx(), proto.Resolution{Allow: &allow})
				return approval.Outcome{Text: text}, err
			}
			res := h.callConnector(tc.ctx(), asker{machine: "box", session: "conv1"}, "sample_post", json.RawMessage(originArgs))
			if res.IsError {
				t.Fatalf("callConnector = %+v", res)
			}
			checkOrigin(t, c, tc)
		})
	}
}

// The legacy one-shot Ask path runs Apply with the original ctx; the restore must not disturb it.
func TestConnectorApprovalKeepsCallContextLegacyAsk(t *testing.T) {
	for _, tc := range originCases() {
		t.Run(tc.name, func(t *testing.T) {
			h, c := newOriginTestManager(t)
			allow := true
			h.opts.Ask = func(context.Context, proto.Interaction) (proto.Resolution, error) {
				return proto.Resolution{Allow: &allow}, nil
			}
			res := h.callConnector(tc.ctx(), asker{machine: "box", session: "conv1"}, "sample_post", json.RawMessage(originArgs))
			if res.IsError {
				t.Fatalf("callConnector = %+v", res)
			}
			checkOrigin(t, c, tc)
		})
	}
}

// The turn detaches after 75s; the owner approves later and Apply runs on a clean background context (or one that
// carries the resolver's own context).
func TestConnectorApprovalKeepsCallContextAfterDetach(t *testing.T) {
	for _, applyCtx := range []struct {
		name string
		ctx  func() context.Context
	}{{"background", context.Background}, {"resolver context", foreignResolutionCtx}} {
		for _, tc := range originCases() {
			t.Run(applyCtx.name+"/"+tc.name, func(t *testing.T) {
				h, c := newOriginTestManager(t)
				var op approval.Operation
				h.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, captured approval.Operation) (approval.Outcome, error) {
					op = captured
					return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
				}
				callCtx, cancel := context.WithCancel(tc.ctx())
				res := h.callConnector(callCtx, asker{machine: "box", session: "conv1"}, "sample_post", json.RawMessage(originArgs))
				cancel()
				if res.IsError || res.Content[0].Text != approval.WaitingText {
					t.Fatalf("detached result = %+v", res)
				}
				allow := true
				if _, err := op.Apply(applyCtx.ctx(), proto.Resolution{Allow: &allow}); err != nil {
					t.Fatalf("late Apply: %v", err)
				}
				checkOrigin(t, c, tc)
			})
		}
	}
}

// The card outlives a manager restart: the durable descriptor is serialized, decoded on a fresh manager and replayed.
func TestConnectorApprovalKeepsCallContextAcrossRestart(t *testing.T) {
	for _, tc := range originCases() {
		t.Run(tc.name, func(t *testing.T) {
			h1, c1 := newOriginTestManager(t)
			var raw []byte
			h1.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
				if op.Durable == nil {
					t.Fatal("no durable descriptor")
				}
				var err error
				if raw, err = json.Marshal(*op.Durable); err != nil {
					t.Fatalf("marshal durable: %v", err)
				}
				return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
			}
			h1.callConnector(tc.ctx(), asker{machine: "box", session: "conv1"}, "sample_post", json.RawMessage(originArgs))
			if c1.applied.Load() != 0 {
				t.Fatal("write ran before approval")
			}
			var restored approval.Durable
			if err := json.Unmarshal(raw, &restored); err != nil {
				t.Fatalf("unmarshal durable: %v", err)
			}
			h2, c2 := newOriginTestManager(t)
			allow := true
			if _, err := h2.ExecuteDurableApproval(foreignResolutionCtx(), restored, proto.Resolution{Allow: &allow}); err != nil {
				t.Fatalf("ExecuteDurableApproval: %v", err)
			}
			checkOrigin(t, c2, tc)
		})
	}
}

// A descriptor persisted before the call-context fields existed still replays, with no CallContext and no owner
// mark: the replay never invents an origin device or upgrades the caller.
func TestConnectorDurableWithoutCallContextFieldsStaysEmpty(t *testing.T) {
	d, err := approval.NewDurable(approval.FamilyExtConnector, "sample_post", json.RawMessage(originArgs))
	if err != nil {
		t.Fatal(err)
	}
	legacyMeta := json.RawMessage(`{"connector_id":"sample","through_summary":"Post sample update","card_summary":"Post sample update"}`)
	if d, err = d.WithMeta(legacyMeta); err != nil {
		t.Fatal(err)
	}
	d = d.WithOrigin("box", "conv1").WithPolicy(proto.DecisionOutward, false, false).WithOccurrence("ix_legacy", time.Now().UTC(), time.Now().UTC().Add(15*time.Minute))
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var restored approval.Durable
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	h, c := newOriginTestManager(t)
	allow := true
	if _, err := h.ExecuteDurableApproval(foreignResolutionCtx(), restored, proto.Resolution{Allow: &allow}); err != nil {
		t.Fatalf("ExecuteDurableApproval: %v", err)
	}
	checkOrigin(t, c, originCase{wantFrom: serve.CallFrom{}, wantOwner: false})
}

// The snapshot is a copy: a caller changing its categories slice after the call cannot change what is sent.
func TestConnectorCallOriginSnapshotIsACopy(t *testing.T) {
	cats := []string{"work"}
	o := snapshotConnectorCallOrigin(connector.WithCallContext(context.Background(), connector.CallContext{Categories: cats}))
	m := o.meta()
	cats[0] = "changed"
	if !slices.Equal(o.cc.Categories, []string{"work"}) || !slices.Equal(*m.CallCategories, []string{"work"}) {
		t.Fatalf("snapshot follows the caller's slice: %v / %v", o.cc.Categories, *m.CallCategories)
	}
	back := m.origin()
	(*m.CallCategories)[0] = "changed"
	if !slices.Equal(back.cc.Categories, []string{"work"}) {
		t.Fatalf("restored origin shares the persisted slice: %v", back.cc.Categories)
	}
}
