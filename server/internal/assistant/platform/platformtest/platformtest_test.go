package platformtest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMemStoreKeepsSettingsAsJSON(t *testing.T) {
	ctx := t.Context()
	var m platformtest.MemStore
	type pref struct {
		On bool `json:"on"`
	}
	if err := m.PutSetting(ctx, "kb.prefs", pref{On: true}); err != nil {
		t.Fatal(err)
	}
	var got pref
	if ok, err := m.Setting(ctx, "kb.prefs", &got); !ok || err != nil || !got.On {
		t.Fatalf("Setting = %v, %v, %+v; want the value written", ok, err, got)
	}
	if raw, _ := m.Raw("kb.prefs"); string(raw) != `{"on":true}` {
		t.Errorf("Raw = %s, want the JSON", raw)
	}
	if ok, _ := m.Setting(ctx, "missing", &got); ok {
		t.Error("a key never written reads")
	}
	prefix, err := m.SettingsPrefix(ctx, "kb.")
	if err != nil || len(prefix) != 1 {
		t.Errorf("SettingsPrefix = %v, %v; want the one key", prefix, err)
	}
	boom := errors.New("boom")
	m.FailKey("kb.prefs", boom)
	if _, err := m.Setting(ctx, "kb.prefs", &got); !errors.Is(err, boom) {
		t.Errorf("a failed key read %v, want boom", err)
	}
	m.FailKey("kb.prefs", nil)
	m.FailPuts(boom)
	if err := m.PutSetting(ctx, "other", 1); !errors.Is(err, boom) || m.Puts() != 1 {
		t.Errorf("a failed write gave %v with %d writes, want boom and still 1", err, m.Puts())
	}
	if _, err := m.TaskPlan(ctx, "p"); !errors.Is(err, platformtest.ErrNoPlans) {
		t.Errorf("TaskPlan = %v, want ErrNoPlans", err)
	}
}

func TestChannelStoreRefusesExpectedSettingsRevisions(t *testing.T) {
	ctx := t.Context()
	var store platformtest.ChannelStore
	seq, err := store.InsertChannelAdmission(ctx, db.ChannelAdmission{MessageID: "first", Payload: []byte("request")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	row, err := store.ChannelAdmission(ctx, seq)
	if err != nil {
		t.Fatal(err)
	}
	row.State = assistantwire.ChannelDelivered
	values := map[string]any{"test.setting": "changed"}
	if saved, err := store.UpdateChannelAdmission(ctx, row, values, map[string]int64{"test.setting": 0}); err == nil || saved {
		t.Fatalf("unsupported revision check: saved=%t, err=%v", saved, err)
	}
	got, err := store.ChannelAdmission(ctx, seq)
	if err != nil || got.State != assistantwire.ChannelAccepted || got.Revision != row.Revision || string(got.Payload) != "request" || store.Puts() != 0 {
		t.Fatalf("refusal changed the receipt or settings: receipt=%+v, puts=%d, err=%v", got, store.Puts(), err)
	}
	if saved, err := store.UpdateChannelAdmission(ctx, row, values, map[string]int64{}); err != nil || !saved {
		t.Fatalf("update with no expected revisions: saved=%t, err=%v", saved, err)
	}
}

func TestMemStoreHelpersForWrappingStores(t *testing.T) {
	ctx := t.Context()
	var m platformtest.MemStore
	if got := m.RawPrefix(""); got == nil || len(got) != 0 {
		t.Errorf("RawPrefix of an empty store = %v, want an empty map", got)
	}
	m.SetRaw("a.one", []byte(`1`))
	m.SetRaw("b.two", []byte(`{`))
	boom := errors.New("boom")
	m.FailSettings(boom)
	m.FailKey("a.one", boom)
	if got := m.RawPrefix("a."); len(got) != 1 || string(got["a.one"]) != "1" {
		t.Errorf("RawPrefix(a.) = %q, want a.one past the failures", got)
	}
	if read, write := m.Failures(); !errors.Is(read, boom) || write != nil {
		t.Errorf("Failures = %v, %v; want boom, nil", read, write)
	}
	m.FailSettings(nil)
	if err := m.PutSetting(ctx, "a.one", 2); err != nil {
		t.Fatal(err)
	}
	if puts, raw := m.PutsAndRaw("a.one"); puts != 1 || string(raw) != "2" {
		t.Errorf("PutsAndRaw = %d, %s; want 1, 2", puts, raw)
	}
	if puts, raw := m.PutsAndRaw("missing"); puts != 1 || raw != nil {
		t.Errorf("PutsAndRaw of a missing key = %d, %q", puts, raw)
	}
	rows := []db.ModelRoutingRow{{TodoID: "t1"}}
	m.SetModelRoutings(rows)
	rows[0].TodoID = "changed"
	if got := m.ModelRoutings(); len(got) != 1 || got[0].TodoID != "t1" {
		t.Errorf("ModelRoutings after SetModelRoutings = %+v", got)
	}
	m.SetModelRoutings(nil)
	if got := m.ModelRoutings(); len(got) != 0 {
		t.Errorf("SetModelRoutings(nil) left %+v", got)
	}
	for _, id := range []string{"p2", "p1"} {
		if err := m.PutPlacement(ctx, db.PlacementRow{ID: id, Decision: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.Placements(); len(got) != 2 || got[0].ID != "p1" || got[1].ID != "p2" {
		t.Errorf("Placements = %+v, want p1, p2", got)
	}
	resume := m.Stall()
	read := make(chan struct{})
	go func() {
		m.Raw("a.one")
		close(read)
	}()
	select {
	case <-read:
		t.Fatal("a read went through a stalled store")
	case <-time.After(20 * time.Millisecond):
	}
	resume()
	resume()
	<-read
}

func TestFakeBaseAnswersAndRecords(t *testing.T) {
	ctx := context.Background()
	b := platformtest.NewBase(t)
	b.SetHello(assistantwire.Hello{Locale: "ja"})
	if got := b.Lang(ctx); got != i18n.Lang("ja") {
		t.Errorf("Lang = %q, want the hello's locale", got)
	}
	if err := b.Call(ctx, "mac", "session.get", nil, nil); !errors.Is(err, assistantwire.ErrNoDevice) {
		t.Errorf("an unanswered call gave %v, want ErrNoDevice", err)
	}
	b.HandleCalls(func(_ context.Context, device, method string, _ any) (any, error) {
		return map[string]string{"device": device, "method": method}, nil
	})
	var out struct{ Device, Method string }
	if err := b.Call(ctx, "mac", "session.get", nil, &out); err != nil || out.Device != "mac" || out.Method != "session.get" {
		t.Errorf("Call read %+v, %v; want the handler's answer", out, err)
	}
	if _, err := b.Sessions(ctx, "pc"); !errors.Is(err, assistantwire.ErrNoDevice) {
		t.Errorf("Sessions of an unknown machine = %v, want ErrNoDevice", err)
	}
	b.SetDevices(assistantwire.Device{ID: "mac"})
	b.SetSessions("mac", proto.Session{SessionID: "s1"})
	if s, ok := b.Session(ctx, "mac", "s1"); !ok || s.SessionID != "s1" {
		t.Errorf("Session = %+v, %v; want s1", s, ok)
	}
	if _, ok := b.Device(ctx, "mac"); !ok {
		t.Error("Device does not find mac")
	}
	b.Logf("kb: %d", 1)
	b.Event(ctx, map[string]any{"type": "kb_changed"})
	b.Push(ctx, assistantwire.Notification{Title: "t"})
	b.Publish(ctx)
	if len(b.Logs()) != 1 || b.Logs()[0] != "kb: 1" || len(b.Events()) != 1 || len(b.Pushes()) != 1 || b.Publishes() != 1 {
		t.Errorf("recorded %q, %v, %v, %d", b.Logs(), b.Events(), b.Pushes(), b.Publishes())
	}
	if b.MemStore() == nil || b.Store() == nil {
		t.Error("NewBase has no MemStore")
	}
}
