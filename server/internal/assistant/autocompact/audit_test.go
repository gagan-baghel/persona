package autocompact

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/maincompact"
	"github.com/nwverse/persona/server/internal/assistant/matter/truth"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type probeHost struct {
	*fakeHost
	summary string
	result  chan string
}

func (h *probeHost) AuditConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, nil
}
func (h *probeHost) AuditRead(ctx context.Context, device, method string, params, out any) error {
	return h.Call(ctx, device, method, params, out)
}

func (h *probeHost) Call(ctx context.Context, device, method string, params, out any) error {
	if method == assistantwire.DeviceAssistantHandoff {
		b, _ := json.Marshal(map[string]string{"summary": h.summary})
		return json.Unmarshal(b, out)
	}
	return h.fakeHost.Call(ctx, device, method, params, out)
}
func (h *probeHost) AuditWaits(ctx context.Context, mid, sid, text string) { h.result <- text }

func TestBoundaryProbe(t *testing.T) {
	now := time.Now()
	h := &probeHost{&fakeHost{hasSession: true}, "Waiting for the user: approval", make(chan string, 1)}
	c := New(h, &maincompact.Book{})
	ref := maincompact.NewRef("box", "main")
	for _, items := range [][]proto.Item{nil, {{Kind: proto.KindText, Text: h.summary}}, {{Kind: proto.KindNotice, Compact: &proto.Compact{}, TS: now.Add(-time.Hour)}}} {
		h.items = items
		c.audit(t.Context(), ref, h, now)
		if len(h.result) != 0 {
			t.Fatal("missing or stale boundary")
		}
	}
	h.items = []proto.Item{{Kind: proto.KindNotice, Compact: &proto.Compact{}, TS: now}}
	h.questions = []proto.Interaction{{SessionID: "main"}}
	c.audit(t.Context(), ref, h, now)
	h.questions = nil
	h.hasSession = false
	c.audit(t.Context(), ref, h, now)
	if len(h.result) != 0 {
		t.Fatal("pending interaction or unknown session")
	}
	h.hasSession = true
	observe := func(state string) {
		c.ObserveSessions(t.Context(), "box", []string{"main"}, []proto.Session{{SessionID: "main", Compaction: &proto.Compaction{State: state, StartedAt: now}}})
	}
	observe(proto.CompactionRunning)
	observe(proto.CompactionDone)
	select {
	case v := <-h.result:
		if v != h.summary {
			t.Fatal(v)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing audit")
	}
}

type receiptBook struct {
	mu  sync.Mutex
	raw json.RawMessage
}

func (s *receiptBook) UpdateSetting(ctx context.Context, key string, edit func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := edit(s.raw)
	if next != nil {
		s.raw = next
	}
	return s.raw, err
}

type scan func(*truth.Projection)

func (f scan) ReadWaits(_ context.Context, p *truth.Projection) { f(p) }

func TestCorrectOnlyCompleteAndOnce(t *testing.T) {
	st := &receiptBook{}
	ctx := t.Context()
	var calls atomic.Int32
	const summary = "Waiting for user: private-marker"
	run := func(w truth.Projection) {
		Correct(ctx, st, w, "box", "main", summary, "en", func(key, text string) error {
			if strings.Contains(key+text, "private-marker") {
				t.Error("leaked summary")
			}
			if calls.Add(1) == 1 {
				return errors.New("enqueue failed")
			}
			return nil
		})
	}
	for _, src := range []string{"questions", "plans", "agents", "acceptance", "a2a", "timeout", "todos"} {
		run(truth.Read(ctx, scan(func(p *truth.Projection) { p.Missing(src) })))
	}
	run(truth.Projection{})
	run(truth.Read(ctx, scan(func(p *truth.Projection) { p.Ask("one") })))
	if calls.Load() != 0 {
		t.Fatal("invalid wake")
	}
	w := truth.Read(ctx, scan(func(*truth.Projection) {}))
	run(w)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { run(w) })
	}
	wg.Wait()
	if calls.Load() != 2 || strings.Contains(string(st.raw), "private-marker") {
		t.Fatal(calls.Load(), string(st.raw))
	}
}

type rotatingProbe struct {
	*probeHost
	current *db.LogicalConversation
}

func (h *rotatingProbe) AuditConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return h.current, nil
}
func (h *rotatingProbe) AuditRead(ctx context.Context, device, method string, params, out any) error {
	if device != "physical" || params.(map[string]any)["session_id"] != "active" {
		return errors.New("stale source")
	}
	if method == assistantwire.DeviceAssistantHandoff {
		h.current.Epoch++
	}
	return h.probeHost.AuditRead(ctx, device, method, params, out)
}
func TestAuditRejectsRotation(t *testing.T) {
	now := time.Now()
	h := &rotatingProbe{&probeHost{&fakeHost{hasSession: true, items: []proto.Item{{Kind: proto.KindNotice, Compact: &proto.Compact{}, TS: now}}}, "Waiting for user approval", make(chan string, 1)}, &db.LogicalConversation{MachineID: "box", SessionID: "main", Epoch: 2, Segments: []logwire.Segment{{MachineID: "physical", SessionID: "active", State: "active"}}}}
	New(h, &maincompact.Book{}).audit(t.Context(), maincompact.NewRef("box", "main"), h, now)
	if h.current.Epoch != 3 || len(h.result) != 0 {
		t.Fatal("audit used a stale or unpinned source")
	}
}

type aliasProbe struct{ *probeHost }

func (h aliasProbe) AuditConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return &db.LogicalConversation{MachineID: "alias", SessionID: "main", Epoch: 2, Segments: []logwire.Segment{{MachineID: "physical", SessionID: "active", State: "active"}}}, nil
}

func TestAuditPhysicalInteractionAndAlias(t *testing.T) {
	now := time.Now()
	host := &fakeHost{hasSession: true, items: []proto.Item{{Kind: proto.KindNotice, Compact: &proto.Compact{}, TS: now}}}
	h := aliasProbe{&probeHost{host, "Waiting for user approval", make(chan string, 2)}}
	c := New(h, &maincompact.Book{})
	host.questions = []proto.Interaction{{MachineID: "physical", SessionID: "active"}}
	c.audit(t.Context(), maincompact.NewRef("box", "main"), h, now)
	if len(h.result) != 0 {
		t.Fatal("unfolded question on active segment")
	}
	host.questions = nil
	c.audit(t.Context(), maincompact.NewRef("box", "main"), h, now)
	if len(h.result) != 1 {
		t.Fatal("validated alias was rejected")
	}
}

func TestAuditAlternatingClaimsAndLegacyKey(t *testing.T) {
	st := &receiptBook{}
	ctx := t.Context()
	w := truth.Read(ctx, scan(func(*truth.Projection) {}))
	var keys []string
	run := func(claim string) {
		Correct(ctx, st, w, "box", "main", "Waiting for user: "+claim, "en", func(key, text string) error {
			keys = append(keys, key)
			return nil
		})
	}
	run("first")
	if len(keys) != 1 {
		t.Fatal(keys)
	}
	st.raw, _ = json.Marshal(keys[0])
	run("first")
	run("second")
	run("first")
	run("second")
	if len(keys) != 2 {
		t.Fatal(keys)
	}
}
