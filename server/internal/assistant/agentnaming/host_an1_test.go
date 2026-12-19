package agentnaming

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/testhome"
	"github.com/nwverse/persona/server/internal/testkit"
)

// The naming tests that left the root (#7891) ran on a root Service over the root's fake hub, built by namingFixture
// (the root's testkit_fleet_test.go): one machine "server" listing one Claude Code session, three lines of dialogue,
// and a hello whose models send the naming's inbox.triage purpose to the test's model server. Here they run on
// hostAN1, which answers what the naming asks of that Service the way the Service answered it there.

// TestMain gives every test here what the root package's TestMain gave the moved ones: a throw-away HOME (testhome),
// so nothing may write the default ~/.persona, and the root's five minutes per test, so a moved test that hangs still
// fails by name (#24464). The rest of the root's TestMain (its database, the inbox memo check and its shortened waits)
// is about code these tests do not reach.
func TestMain(m *testing.M) {
	testkit.LimitEachTest(5 * time.Minute)
	os.Exit(testhome.Main(m.Run))
}

// fakeHubAN1 is the part of the root's fake hub (fake_test.go) these tests reach: its hello, each machine's sessions,
// the dialogue items every session.items read gets, and every node call made.
type fakeHubAN1 struct {
	mu       sync.Mutex
	hello    assistantwire.Hello
	sessions map[string][]proto.Session
	items    []proto.Item
	calls    []assistantwire.DeviceCall
}

// setSessions sets machine's sessions, as the root fake hub's setSessions does.
func (f *fakeHubAN1) setSessions(machine string, list ...proto.Session) {
	f.mu.Lock()
	f.sessions[machine] = slices.Clone(list)
	f.mu.Unlock()
}

// deviceCall is the root fake hub's deviceCall for the two node methods the naming calls here: the call is noted, a
// machine the hub has no sessions for is no device, session.get answers the machine's row by its id and session.items
// the items (none of these tests pages them, adds sent items or turns pages on). Any other method is noted and fails:
// the root's hub answered more, which no moved test reaches.
func (f *fakeHubAN1) deviceCall(p assistantwire.DeviceCall) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, p)
	list, ok := f.sessions[p.Device]
	if !ok {
		return nil, fmt.Errorf("%w %q", assistantwire.ErrNoDevice, p.Device)
	}
	var a map[string]any
	_ = json.Unmarshal(p.Params, &a)
	switch p.Method {
	case assistantwire.DeviceSessionGet:
		for _, s := range list {
			if s.SessionID == a["session_id"] {
				return json.Marshal(map[string]any{"session": s, "ok": true})
			}
		}
		return json.Marshal(map[string]any{"ok": false})
	case assistantwire.DeviceSessionItems:
		return json.Marshal(map[string]any{"items": f.items})
	}
	return nil, fmt.Errorf("agentnaming test: the fake hub does not answer %s", p.Method)
}

// helloNow is the hub's hello now.
func (f *fakeHubAN1) helloNow() assistantwire.Hello {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hello
}

// hostAN1 is the naming's Host here: the hub's hello, its node calls and a models component of its own, as each root
// Service has, over fakeHost (host_test.go). What these tests reach of fakeHost answers as namingFixture's Service did:
// it has no devices, so FleetOn is false, FleetMachine knows no "server" and PublishSessions does nothing; no main
// conversation is set, so IsMain is false; and no naming setting is saved, so NamingPrefs is the defaults,
// NewPrefs(true, 1, 0).
type hostAN1 struct {
	fakeHost
	hub    *fakeHubAN1
	models *models.Component
}

func (h hostAN1) Hello(context.Context) assistantwire.Hello { return h.hub.helloNow() }

// Lang is the root Service's lang: the hub's hello's locale, else the default.
func (h hostAN1) Lang(ctx context.Context) i18n.Lang {
	return i18n.Lang(h.Hello(ctx).Locale).Or(i18n.Default)
}

func (h hostAN1) Models() *models.Component { return h.models }

// Call is the root Service's call as it reaches the hub here: the params as JSON, the hub's answer read into out. On
// namingFixture's Service nothing on the way changes these calls: its memStore keeps no logical conversations, no
// durable history and no deleted conversation, and it has no devices of its own.
func (h hostAN1) Call(_ context.Context, device, method string, params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	res, err := h.hub.deviceCall(assistantwire.DeviceCall{Device: device, Method: method, Params: raw})
	if err != nil || out == nil || len(res) == 0 {
		return err
	}
	return json.Unmarshal(res, out)
}

// Session is the root Service's session (service.go): the row the node's session.get answers.
func (h hostAN1) Session(ctx context.Context, machine, id string) (proto.Session, bool) {
	var res struct {
		Session proto.Session `json:"session"`
		OK      bool          `json:"ok"`
	}
	if err := h.Call(ctx, machine, assistantwire.DeviceSessionGet, map[string]any{"session_id": id}, &res); err != nil {
		return proto.Session{}, false
	}
	return res.Session, res.OK
}

// modelsHostAN1 is the models component's Host under hostAN1. In the root both components take the platform from the
// same Service, so what the models component asks of the platform goes to the naming's host. Nothing else of models.Host
// is reached by these tests; the rest is the nil Host.
type modelsHostAN1 struct {
	models.Host
	service hostAN1
}

func (h *modelsHostAN1) Store() platform.Store                         { return h.service.Store() }
func (h *modelsHostAN1) Hello(ctx context.Context) assistantwire.Hello { return h.service.Hello(ctx) }
func (h *modelsHostAN1) Lang(ctx context.Context) i18n.Lang            { return h.service.Lang(ctx) }
func (h *modelsHostAN1) Logf(format string, args ...any)               { h.service.Logf(format, args...) }

// newComponentOnAN1 is the root's newServiceOn as the naming sees it: a component on f with st as its database.
func newComponentOnAN1(t testing.TB, f *fakeHubAN1, st platform.Store) *Component {
	t.Helper()
	b := platformtest.NewBase(t)
	b.SetStore(st)
	h := hostAN1{fakeHost: fakeHost{b}, hub: f}
	h.models = models.New(&modelsHostAN1{service: h})
	return New(h)
}

// namingFixtureAN1 is the root's namingFixture (testkit_fleet_test.go), on hostAN1.
func namingFixtureAN1(t *testing.T, answer func(http.ResponseWriter, *http.Request)) (*Component, *fakeHubAN1, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe (node/ports.go), not a naming call
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		answer(w, r)
	}))
	t.Cleanup(model.Close)
	f := &fakeHubAN1{sessions: map[string][]proto.Session{"server": nil}}
	f.hello.Assistant.MachineID = "server"
	// Different configured defaults prove that the sorting purpose is used, not title processing.
	f.hello.Models.AI = ai.Config{BaseURL: model.URL, APIKey: "fixture", Model: "processing"}
	f.hello.Models.TriageAI = &ai.Config{BaseURL: model.URL, APIKey: "fixture", Model: "sorting", ReasoningEffort: "off"}
	f.sessions["server"] = []proto.Session{func() proto.Session {
		c := proto.Session{SessionID: "s1", Title: "◐ Claude Code", TitleSource: proto.TitleSourcePrompt, Status: proto.StatusWorking, UpdatedAt: time.Now()}
		c.SetOutputTokens(123)
		return c
	}()}
	f.items = []proto.Item{{Seq: 1, Role: "user", Kind: proto.KindText, Text: "用中文工作，最后用中文汇报。修复 PDF 导出时丢失图片的问题。"}, {Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "正在检查导出图片的路径。"}, {Seq: 3, Role: "user", Kind: proto.KindText, Text: "先保证导出文件里能看到图片。"}}
	return newComponentOnAN1(t, f, &platformtest.MemStore{}), f, calls
}

// namingReplyAN1 is the root's namingReply (testkit_fleet_test.go): a model's answer of text.
func namingReplyAN1(w http.ResponseWriter, text string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "stop_reason": "end_turn", "usage": map[string]int{"input_tokens": 100, "output_tokens": 10}})
}

// ledgerRecordAN1 is the record the book holds under key, read as the root's tests read it through the LedgerRecord
// hook: the store is not read.
func ledgerRecordAN1(c *Component, key string) Record {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.records[key]
}

// failingAgentNameStoreAN1 began as the root's failingAgentNameStore, now the storeOver of the "ledger write" case in
// agent_naming_test.go: the ledger's writes fail.
type failingAgentNameStoreAN1 struct{ platform.Store }

func (f failingAgentNameStoreAN1) Setting(ctx context.Context, key string, v any) (bool, error) {
	if f.Store == nil {
		return false, nil
	}
	return f.Store.Setting(ctx, key, v)
}
func (f failingAgentNameStoreAN1) PutSetting(ctx context.Context, key string, v any) error {
	if key == LedgerKey {
		return errors.New("synthetic ledger write failure")
	}
	if f.Store == nil {
		return nil
	}
	return f.Store.PutSetting(ctx, key, v)
}
