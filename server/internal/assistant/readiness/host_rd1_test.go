package readiness

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/turnrecovery"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/modelretry"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// The root package's Service as the readiness tests that moved here from it built one (#7891): on the root's fake hub
// (fake_test.go's fakeHub) with the machine "server", an in-memory store or none, no device layer (Service.devs nil:
// no fleet), and the root's settings saved by withSettings. Those tests built the Service only to reach this component
// and the models behind it; they run on hostRD1 instead, so a change to the readiness runs them without compiling the
// root.
//
// Each Host method answers what the root's (readiness_wire.go's readinessHost, models_wire.go's modelsHost) answers
// for that Service, and the hub keeps the fake hub's field names, so the moved tests set and read them as they did.
// Both Hosts are embedded nil, deeper than the hub's FakeBase, and only what these tests reach is answered: a method
// that neither these types nor the FakeBase answer panics instead of answering a guess (SendModel, the send path's
// model, is one: the tests that probe the main conversation's next turn stay in the root). A method the FakeBase has
// and these types do not falls back to the FakeBase: besides its store and its log, those are Location, AppCall,
// Session, NodeSession, DecoratedSession, RequestLang, Publish, Event, Push, RunCtx and WebBase. Of those the tests
// reach only Event (the models' launcher health record), which the FakeBase keeps and no test reads.

// hubRD1 is the root's fake hub as these tests reach it: its hello, the machines with their sessions, and on each a
// node that answers devices.list, sessions.list, launchers.list, launchers.check, claude.auth_status and node.doctor as
// the fake hub's nodes do. Its FakeBase holds the store and the log. A second Service made on the hub (a restart)
// shares all of it, as the root's second Service on the same fake hub did.
type hubRD1 struct {
	*platformtest.FakeBase

	mu sync.Mutex
	// hello is the hub's manager.hello answer; settings are the root Settings a Service made on the hub starts with
	// (withSettings).
	hello    assistantwire.Hello
	settings *settingsRD1
	// devices, when set, is what devices.list answers instead of one online machine per key of sessions, the machines
	// the hub has, each with its sessions.
	devices  []assistantwire.Device
	sessions map[string][]proto.Session
	// The nodes: launchers.list's answer (nil: the list fails), a machine's own list over it, and every call made.
	launcherList []proto.Launcher
	zshrc        map[string][]proto.Launcher
	calls        []assistantwire.DeviceCall
	// checked are the launchers.check calls asked for, by "machine/launcher".
	checked []string
	// doctor is each machine's node.doctor claude-version detail (none: the report has no such check), doctorState its
	// state ("unanswered": no version came this time).
	doctor      map[string]string
	doctorState map[string]string
	// auth is claude.auth_status's answer by "machine/launcher" (nil: the node has no such method), and the questions
	// it got; authBy, when set, answers from the full params; authHold, when set, holds the answer until it is closed.
	auth       map[string]proto.ClaudeAuthStatus
	authBy     func(device string, params map[string]any) proto.ClaudeAuthStatus
	authAsked  []string
	authParams []map[string]any
	authHold   chan struct{}
}

// newFakeHubRD1 is the root's newFakeHub: the hub with no machine yet.
func newFakeHubRD1() *hubRD1 {
	return &hubRD1{sessions: map[string][]proto.Session{}}
}

// withMachine adds the assistant's machine "server" (no sessions yet).
func (f *hubRD1) withMachine() *hubRD1 {
	f.sessions["server"] = nil
	f.hello.Assistant.MachineID = "server"
	return f
}

// setSessions replaces the sessions machine has (fakeHub.setSessions).
func (f *hubRD1) setSessions(machine string, list ...proto.Session) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[machine] = list
}

// fakeModel is the root fake hub's fakeModel, which withSettings gives every Service: the hello's model connection,
// which the models read, points at a loopback Messages API with a key of its own. None of these tests asks it
// anything (it would answer with an empty reply).
func (f *hubRD1) fakeModel(t testing.TB) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hello.Models.AI.BaseURL != "" {
		return
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" { // a node's port probe, not this test's client
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": ""}}, "stop_reason": "end_turn"})
	}))
	t.Cleanup(srv.Close)
	key := filepath.Join(t.TempDir(), "key")
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	if err := os.WriteFile(key, []byte(hex.EncodeToString(b)), 0o600); err != nil {
		t.Fatal(err)
	}
	f.hello.Models.AI = ai.Config{BaseURL: srv.URL, APIKeyFile: key, Model: "fake"}
}

// The hub's side of platform.Base, as the root's Service reads it from its fake hub (platform_host.go).

func (f *hubRD1) Hello(context.Context) assistantwire.Hello {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hello
}

// Lang is the root's lang: the hello's locale, else the default.
func (f *hubRD1) Lang(ctx context.Context) i18n.Lang {
	return i18n.Lang(f.Hello(ctx).Locale).Or(i18n.Default)
}

// DeviceList is devices.list's answer, asked of the hub (the root's devices).
func (f *hubRD1) DeviceList(ctx context.Context) []assistantwire.Device {
	var reply struct {
		Devices []assistantwire.Device `json:"devices"`
	}
	if err := f.Call(ctx, assistantwire.DeviceAll, assistantwire.DeviceDevicesList, map[string]any{}, &reply); err != nil {
		f.Logf("assistant: devices: %v", err)
	}
	return reply.Devices
}

func (f *hubRD1) Device(ctx context.Context, id string) (assistantwire.Device, bool) {
	for _, d := range f.DeviceList(ctx) {
		if d.ID == id {
			return d, true
		}
	}
	return assistantwire.Device{}, false
}

// Sessions are sessions.list's answer (the root's sessions, with no fleet and no deleted conversation recorded: the
// root's deletionRows hands the list back as it is).
func (f *hubRD1) Sessions(ctx context.Context, machine string) ([]proto.Session, error) {
	var res struct {
		Sessions []proto.Session `json:"sessions"`
	}
	err := f.Call(ctx, machine, assistantwire.DeviceSessionsList, map[string]any{}, &res)
	return res.Sessions, err
}

func (f *hubRD1) Call(ctx context.Context, device, method string, params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	res, err := f.deviceCall(ctx, assistantwire.DeviceCall{Device: device, Method: method, Params: raw})
	if err != nil || out == nil || len(res) == 0 {
		return err
	}
	return json.Unmarshal(res, out)
}

// deviceCall is the fake hub's answer to the node calls these tests make (fakeHub.deviceCall).
func (f *hubRD1) deviceCall(ctx context.Context, p assistantwire.DeviceCall) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, p)
	if p.Device == assistantwire.DeviceAll && p.Method == assistantwire.DeviceDevicesList {
		devices := f.devices
		if devices == nil {
			devices = []assistantwire.Device{}
			for id := range f.sessions {
				devices = append(devices, assistantwire.Device{ID: id, Name: id, Online: true, Reachable: true})
			}
		}
		return json.Marshal(map[string]any{"devices": devices, "complete": false, "others": []string(nil)})
	}
	list, ok := f.sessions[p.Device]
	if !ok {
		return nil, fmt.Errorf("%w %q", assistantwire.ErrNoDevice, p.Device)
	}
	var a map[string]any
	_ = json.Unmarshal(p.Params, &a)
	name, _ := a["name"].(string)
	switch p.Method {
	case assistantwire.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": slices.Clone(list), "muted": []string(nil)})
	case assistantwire.DeviceLaunchersCheck: // none of these tests probes: a check asked for is noted, and works
		f.checked = append(f.checked, p.Device+"/"+name)
		turn := a["assistant_turn"] == true && launcherAgentRD1(name) == "claude"
		return json.Marshal(proto.LauncherCheck{OK: true, Agent: launcherAgentRD1(name), Model: "m", Answer: "ok", AssistantTurn: turn})
	case assistantwire.DeviceLaunchersList:
		if l, ok := f.zshrc[p.Device]; ok {
			return json.Marshal(map[string]any{"launchers": l})
		}
		if f.launcherList == nil {
			return nil, errors.New("no launcher list here")
		}
		return json.Marshal(map[string]any{"launchers": f.launcherList})
	case assistantwire.DeviceClaudeAuthStatus:
		f.authAsked = append(f.authAsked, p.Device+"/"+name)
		f.authParams = append(f.authParams, maps.Clone(a))
		if hold := f.authHold; hold != nil {
			f.mu.Unlock()
			select {
			case <-hold:
			case <-ctx.Done():
			}
			f.mu.Lock()
		}
		if f.authBy != nil {
			return json.Marshal(f.authBy(p.Device, a))
		}
		if f.auth == nil {
			return nil, errors.New("unknown method claude.auth_status")
		}
		st, ok := f.auth[p.Device+"/"+name]
		if !ok {
			st = proto.ClaudeAuthStatus{State: proto.ClaudeAuthUnknown, Reason: proto.ClaudeAuthUnreadable}
		}
		return json.Marshal(st)
	case deviceNodeDoctor:
		checks := []map[string]string{}
		if detail, ok := f.doctor[p.Device]; ok {
			checks = append(checks, map[string]string{"name": "claude-version", "status": "ok", "state": f.doctorState[p.Device], "detail": detail})
		}
		return json.Marshal(map[string]any{"ok": true, "checks": checks})
	}
	return json.RawMessage(`{}`), nil
}

// launcherAgentRD1 is the fake hub's launcherAgent: the agent a launcher its nodes list starts, by its name.
func launcherAgentRD1(name string) string {
	for _, other := range []string{"codex", "gemini", "traex"} {
		if strings.HasPrefix(name, other) {
			return other
		}
	}
	return "claude"
}

// settingsRD1 are the fields of the root's Settings (profile.go) these tests and the components read, saved under the
// root's key as the root saves them.
type settingsRD1 struct {
	MachineID             string          `json:"machine_id"`
	Launcher              string          `json:"launcher"`
	DefaultPermissionMode string          `json:"default_permission_mode,omitempty"`
	Main                  string          `json:"main,omitempty"`
	MainMachineID         string          `json:"main_machine_id,omitempty"`
	Former                []formerMainRD1 `json:"former_main,omitempty"`
	CollaborationRoles    *bool           `json:"collaboration_roles,omitempty"`
	LimitFallbacks        []string        `json:"limit_fallbacks,omitempty"`
}

// formerMainRD1 is the root's FormerMain: a main conversation that was replaced, and until when it was the main one.
type formerMainRD1 struct {
	MachineID string    `json:"machine_id"`
	SessionID string    `json:"session_id"`
	Until     time.Time `json:"until"`
}

// settingsKeyRD1 is the setting the root keeps its own settings in (profile.go's settingsKey).
const settingsKeyRD1 = "assistant"

// settingsFreshRD1 is the root's settingsFresh: how long the settings read last are used before they are read again.
const settingsFreshRD1 = 5 * time.Second

// settingsBookRD1 is the root's settingsBook (profile.go): the settings read last, when, and a count of the saves, so
// a read begun before a save does not replace what it saved. Each Service has its own.
type settingsBookRD1 struct {
	change sync.Mutex
	mu     sync.Mutex
	cached *settingsRD1
	at     time.Time
	gen    uint64
}

// hostRD1 is one root Service on the hub: the readiness's Host, with the Service's own models component, settings
// book and routes (its mux: a second Service on the hub serves its own, as the root's did).
type hostRD1 struct {
	nilHostRD1
	*hubRD1
	models *models.Component
	prefs  *settingsBookRD1
	mux    *http.ServeMux
}

// nilHostRD1 holds the nil Host deeper than the hub's FakeBase, so the hub's methods and its FakeBase's win over it.
type nilHostRD1 struct{ nilHostInnerRD1 }

type nilHostInnerRD1 struct{ Host }

var _ Host = (*hostRD1)(nil)

// Handle serves the readiness's routes on this Service's own mux.
func (h *hostRD1) Handle(pattern string, fn http.HandlerFunc) { h.mux.HandleFunc(pattern, fn) }

// savedSettings is the root's savedSettings: the settings as saved (zero when never written), kept settingsFresh;
// false when the store cannot be read.
func (h *hostRD1) savedSettings(ctx context.Context) (settingsRD1, bool) {
	b := h.prefs
	st := h.Store()
	b.mu.Lock()
	if b.cached != nil && (st == nil || time.Since(b.at) < settingsFreshRD1) {
		v := *b.cached
		b.mu.Unlock()
		return v, true
	}
	gen := b.gen
	b.mu.Unlock()
	var v settingsRD1
	if st != nil {
		if _, err := st.Setting(ctx, settingsKeyRD1, &v); err != nil {
			h.Logf("assistant: settings: %v", err)
			return settingsRD1{}, false
		}
	}
	b.mu.Lock()
	if b.gen == gen {
		b.cached, b.at = &v, time.Now()
	} else if b.cached != nil {
		v = *b.cached
	}
	b.mu.Unlock()
	return v, true
}

// settingsLastGood is the root's settingsLastGood: savedSettings, or after a failed read the settings read last.
func (h *hostRD1) settingsLastGood(ctx context.Context) (settingsRD1, bool) {
	if v, ok := h.savedSettings(ctx); ok {
		return v, true
	}
	h.prefs.mu.Lock()
	defer h.prefs.mu.Unlock()
	if h.prefs.cached == nil {
		return settingsRD1{}, false
	}
	return *h.prefs.cached, true
}

// effective is the root's effective: the hello's machine and launcher where the saved settings name none.
func (h *hostRD1) effective(ctx context.Context, v settingsRD1) settingsRD1 {
	def := h.Hello(ctx).Assistant
	if v.MachineID == "" || !slices.Contains(def.Machines, v.MachineID) {
		v.MachineID = def.MachineID
	}
	v.Launcher = cmp.Or(v.Launcher, def.Launcher, "claude")
	return v
}

// settingsNow is the root's settings: the settings in effect.
func (h *hostRD1) settingsNow(ctx context.Context) settingsRD1 {
	v, _ := h.settingsLastGood(ctx)
	return h.effective(ctx, v)
}

// updateSettings is the root's updateSettings: the saved settings changed by fn and saved (errAssistantSettingsUnread
// when they cannot be read).
func (h *hostRD1) updateSettings(ctx context.Context, fn func(*settingsRD1)) error {
	b := h.prefs
	b.change.Lock()
	defer b.change.Unlock()
	b.mu.Lock()
	b.at = time.Time{}
	b.mu.Unlock()
	v, ok := h.savedSettings(ctx)
	if !ok {
		return errors.New("the assistant's settings could not be read")
	}
	fn(&v)
	if st := h.Store(); st != nil {
		if err := st.PutSetting(ctx, settingsKeyRD1, v); err != nil {
			return err
		}
	}
	b.mu.Lock()
	b.cached, b.at = &v, time.Now()
	b.gen++
	b.mu.Unlock()
	return nil
}

// profileChanged is what the root's ProfileChanged does that these components see: the settings are read again, and
// the models' launcher lists are dropped.
func (h *hostRD1) profileChanged(context.Context) {
	h.prefs.mu.Lock()
	h.prefs.at = time.Time{}
	h.prefs.mu.Unlock()
	h.models.InvalidateLauncherListCache("")
}

// The readiness's Host, as readiness_wire.go's readinessHost answers it.

// HistoryTimeout is the root's historyTimeout (fleet_ix.go), which no moved test shortens.
func (h *hostRD1) HistoryTimeout() time.Duration { return 5 * time.Second }

func (h *hostRD1) LatestTurnError(sess proto.Session) (text, kind string) {
	return latestTurnErrorRD1(sess)
}

func (h *hostRD1) MainChat(ctx context.Context) (machine, conversation string, replaced bool) {
	v := h.settingsNow(ctx)
	return v.MachineID, v.Main, len(v.Former) > 0
}

// MainLauncherNow is the root's mainLauncherNow (profile.go).
func (h *hostRD1) MainLauncherNow(ctx context.Context) string {
	binding, err := h.models.ResolveModel(ctx, models.PurposeMain)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(binding.Provider, "launcher.")
}

// MainSession is the root's readinessMain (readiness_wire.go) for a Service with no fleet: the main conversation as
// its machine's sessions.list has it, its turn error read off its last words and coded. With no fleet there are no
// upstream marks, so putUpstreamTurn changes nothing.
func (h *hostRD1) MainSession(ctx context.Context, machine, main string) (proto.Session, bool) {
	if main == "" {
		return proto.Session{}, false
	}
	list, _ := h.Sessions(ctx, machine)
	for _, sess := range list {
		if sess.SessionID == main {
			if text, kind := turnErrorRD1(sess); text != "" && sess.TurnError == "" {
				sess.TurnError, sess.TurnErrorKind = text, kind
			}
			sess.TurnErrorCode = sessionTurnErrorCodeRD1(sess)
			return sess, true
		}
	}
	return proto.Session{}, false
}

func (h *hostRD1) Models() *models.Component { return h.models }

func (h *hostRD1) SessionTurnErrorCode(sess proto.Session) string {
	return sessionTurnErrorCodeRD1(sess)
}

func (h *hostRD1) TurnErrorCode(text string) string { return turnErrorCodeRD1(text) }

// modelsHostRD1 is the models' Host of one Service (models_wire.go's modelsHost), sharing its settings.
type modelsHostRD1 struct {
	nilModelsHostRD1
	*hostRD1
}

// nilModelsHostRD1 holds the models' nil Host deeper than everything hostRD1 answers, its FakeBase's included.
type nilModelsHostRD1 struct{ nilModelsMidRD1 }

type nilModelsMidRD1 struct{ nilModelsInnerRD1 }

type nilModelsInnerRD1 struct{ models.Host }

var _ models.Host = (*modelsHostRD1)(nil)

// HistoryTimeout is the root's historyTimeout here too.
func (h *modelsHostRD1) HistoryTimeout() time.Duration { return 5 * time.Second }

// DeviceLayer and PhysicalDeviceLayer are Service.devs: none.
func (h *modelsHostRD1) DeviceLayer() models.DeviceLayer { return nil }

func (h *modelsHostRD1) PhysicalDeviceLayer() models.DeviceLayer { return nil }

// Canonical is the root's canonical with no device layer: every machine is its own name.
func (h *modelsHostRD1) Canonical(machine string) string { return machine }

// Settings is the root's modelSettings: the settings in effect, the main conversation's computer the one confirmed
// else the assistant's (mainRouteMachine), collaboration roles on only when saved on.
func (h *modelsHostRD1) Settings(ctx context.Context) models.SettingsView {
	v := h.settingsNow(ctx)
	roles := v.CollaborationRoles != nil && *v.CollaborationRoles
	return models.NewSettingsView(v.MachineID, v.Main, cmp.Or(v.MainMachineID, v.MachineID), v.Launcher, v.DefaultPermissionMode,
		v.LimitFallbacks, roles)
}

// LogicalPickConversation is the root's logicalPickConversation: the store (the root's memStore) keeps no logical
// conversations, so there is none.
func (h *modelsHostRD1) LogicalPickConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, nil
}

// NodeSessionsWhere is the root's nodeSessionsWhere with no device layer: no session listed.
func (h *modelsHostRD1) NodeSessionsWhere(string, func(*proto.Session) bool) ([]proto.Session, int) {
	return nil, 0
}

// InRequestDeviceMemo and WithoutRequestDeviceMemo are the root's for a request relayed as these tests make one: no
// device memo is on it (the root's serveHTTP puts none there).
func (h *modelsHostRD1) InRequestDeviceMemo(context.Context) bool { return false }

func (h *modelsHostRD1) WithoutRequestDeviceMemo(ctx context.Context) context.Context { return ctx }

// The root's fixtures the moved tests use, for the readiness on hostRD1.

// newServiceOnRD1 is the root's newServiceOn: a Service on f with st as its database (nil: none), as New and
// withSettings make one for these components: the models with their secret and every discovered launcher allowed, the
// readiness with its routes, and f.settings saved as the Service's own.
func newServiceOnRD1(t testing.TB, f *hubRD1, st platform.Store) *Component {
	t.Helper()
	if f.FakeBase == nil {
		f.FakeBase = platformtest.NewBase(t)
	}
	f.SetStore(st)
	h := &hostRD1{hubRD1: f, prefs: &settingsBookRD1{}, mux: http.NewServeMux()}
	h.models = models.New(&modelsHostRD1{hostRD1: h})
	h.models.SetModelsSecret(secretkey.NewWithFallback(""))
	c := New(h)
	c.Routes()
	f.fakeModel(t)
	h.models.AllowAllDiscovered(true) // the root's withSettings: the fake hub's synthetic launchers start everywhere
	f.mu.Lock()
	saved := f.settings
	f.mu.Unlock()
	if saved != nil {
		setSettingsRD1(t, c, func(v *settingsRD1) { *v = *saved })
	}
	return c
}

// newStorelessServiceRD1 is the root's newStorelessService: a Service on f with no database.
func newStorelessServiceRD1(t testing.TB, f *hubRD1) *Component {
	t.Helper()
	return newServiceOnRD1(t, f, nil)
}

// readyMachineRD1 is the root's readyMachine (testkit_conversation_test.go): a hub with the assistant's machine
// "server" on Claude Code 2.1.308, its main conversation m1.
func readyMachineRD1(t *testing.T, main ...proto.Session) (*hubRD1, *Component, *platformtest.MemStore) {
	t.Helper()
	f := newFakeHubRD1().withMachine()
	f.doctor = map[string]string{"server": "2.1.308，支持 --plugin-dir"}
	f.settings = &settingsRD1{Main: "m1"}
	if len(main) > 0 {
		f.setSessions("server", main...)
	}
	st := &platformtest.MemStore{}
	return f, newServiceOnRD1(t, f, st), st
}

// setSettingsRD1 is the root's setSettings: s's Service's own settings changed, and the profile change told.
func setSettingsRD1(t testing.TB, s *Component, fn func(*settingsRD1)) {
	t.Helper()
	h := s.host.(*hostRD1)
	if err := h.updateSettings(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
	h.profileChanged(context.Background())
}

// setModelRD1 is the root's setModel: purpose set to b in the model configuration of s's Service.
func setModelRD1(t *testing.T, s *Component, purpose string, b assistantwire.ModelBinding) {
	t.Helper()
	m := s.host.Models()
	r, err := m.ModelRecord(context.Background(), purpose)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SaveModel(context.Background(), purpose, models.ModelRecord{Revision: r.Revision, Binding: b}); err != nil {
		t.Fatal(err)
	}
}

// serveRD1 is the root's serveHTTP (bus.go) for a request to s's routes, as the hub relays it: lang its
// Accept-Language, which the request's context then carries (withRequestLang), and an error written in it, else in the
// user's language (the root's recorder).
func serveRD1(s *Component, method, path, query, lang, body string) *httptest.ResponseRecorder {
	target := path
	if query != "" {
		target += "?" + query
	}
	r := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
	r.ContentLength = int64(len(body))
	if lang != "" {
		r.Header.Set("Accept-Language", lang)
	}
	if l := i18n.FromRequest(r); l != "" {
		r = r.WithContext(i18n.With(r.Context(), l))
	}
	h := s.host.(*hostRD1)
	w := &recorderRD1{ResponseRecorder: httptest.NewRecorder(), lang: i18n.FromRequest(r).Or(h.Lang(r.Context()))}
	h.mux.ServeHTTP(w, r)
	return w.ResponseRecorder
}

// recorderRD1 is the root's recorder as the routes see it: a response that knows the language its errors are in
// (i18n.Carrier).
type recorderRD1 struct {
	*httptest.ResponseRecorder
	lang i18n.Lang
}

func (w *recorderRD1) Lang() i18n.Lang { return w.lang }

// getReadinessRD1 is the root's getReadiness: GET /api/v1/assistant/readiness (query: its query string) as the hub
// relays it, in lang.
func getReadinessRD1(t *testing.T, s *Component, query, lang string) Readiness {
	t.Helper()
	res := serveRD1(s, http.MethodGet, "/api/v1/assistant/readiness", query, lang, "")
	if res.Code != 200 {
		t.Fatalf("readiness: %d %s", res.Code, res.Body)
	}
	var out Readiness
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatalf("readiness: %s", res.Body)
	}
	return out
}

// readinessStepRD1 is the root's readinessStep: the step id of r.
func readinessStepRD1(t *testing.T, r Readiness, id string) ReadinessStep {
	t.Helper()
	for _, st := range r.Steps {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("no step %s in %+v", id, r.Steps)
	return ReadinessStep{}
}

// serveJSONRD1 is the root's serveJSON: method path with body to s's routes in lang, its status and JSON body.
func serveJSONRD1(t *testing.T, s *Component, method, path, lang, body string) (int, map[string]any) {
	t.Helper()
	res := serveRD1(s, method, path, "", lang, body)
	var out map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: %s", method, path, res.Body)
	}
	return res.Code, out
}

// nextOfRD1 is the root's nextOf (readiness_test.go): r's next step, "" when none.
func nextOfRD1(r Readiness) string {
	if r.Next == nil {
		return ""
	}
	return *r.Next
}

// seedReadinessFailureRD1 is the root's seedReadinessFailure (readiness_recovery_test.go): a failed probe of server's
// claude at at kept in the record.
func seedReadinessFailureRD1(t *testing.T, s *Component, at time.Time) {
	t.Helper()
	if err := s.Update(context.Background(), func(r *Record) {
		r.Probe = &Probe{Machine: "server", Launcher: "claude", At: at,
			Check: proto.LauncherCheck{Error: "Invalid API key"}}
	}); err != nil {
		t.Fatal(err)
	}
}

// waitForRD1 is the root's waitFor (testkit_task_test.go): it returns as soon as ok holds.
func waitForRD1(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(min(time.Since(start)+time.Millisecond, 10*time.Millisecond)) { // sleep-ok: poll interval of a deadline loop, doubling from 1 ms to 10 ms: most conditions hold within a few ms (#26136)
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// forgetRecordRD1 forgets the record s read from the settings, as a manager that could not read it has none (the
// root's tests called it through the component's ForgetRecord hook).
func forgetRecordRD1(s *Component) {
	s.ready.mu.Lock()
	s.ready.loaded, s.ready.rec = false, Record{}
	s.ready.mu.Unlock()
}

// authAsksInFlightRD1 is how many sign-in status questions s has on their way (the AuthAsksInFlight hook).
func authAsksInFlightRD1(s *Component) int {
	s.ready.mu.Lock()
	defer s.ready.mu.Unlock()
	return len(s.ready.authIn)
}

// limitTextRD1 is the root's limitText (testkit_fleet_test.go): Claude Code's words for a session limit.
const limitTextRD1 = "You've hit your session limit · resets 4:20pm (UTC)"

// The root's turn errors (fleet.go, turn_error_desync.go), copied as they are: what the root's Host answers the
// readiness with, and what readinessMain decorates the main conversation with.

// turnErrorRD1 is fleet.go's turnError.
func turnErrorRD1(sess proto.Session) (text, kind string) {
	if sess.State != proto.StateUnread && sess.State != proto.StateIdle {
		return "", ""
	}
	return latestTurnErrorRD1(sess)
}

// latestTurnErrorRD1 is fleet.go's latestTurnError.
func latestTurnErrorRD1(sess proto.Session) (text, kind string) {
	kind = strings.TrimSpace(sess.TurnErrorKind)
	if text := strings.TrimSpace(sess.TurnError); text != "" {
		return text, kind
	}
	if text := strings.TrimSpace(sess.LastText); assistantwire.CutOff(text) {
		return text, kind
	}
	if kind != "" {
		return "", kind
	}
	return "", ""
}

// rateLimitedRD1 is fleet.go's rateLimited.
var rateLimitedRD1 = lazyre.New(`(?i)\b429\b|rate[ _-]?limit|too many requests|usage limit`)

// turnErrorCodeRD1 is fleet.go's turnErrorCode.
func turnErrorCodeRD1(text string) string {
	if code := proto.UnrecoverableTurnErrorCode(text); code != "" {
		return code
	}
	t := strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(strings.ToLower(t), "not logged in"):
		return proto.TurnErrorNotLoggedIn
	case strings.Contains(t, "There's an issue with the selected model"):
		return proto.TurnErrorModelRoute
	case assistantwire.ToolSearchRefused(t):
		// Before the classes below: a gateway's words for it may say "not supported" next to "model". The node resent
		// the turn once with every tool loaded and starts the conversation that way from now on (#10365).
		return proto.TurnErrorToolSearchUnsupported
	case assistantwire.ImageLimitErrorText(t):
		// Accumulated pictures pushed the request past the model API's size or multi-image limit (#13045).
		return proto.TurnErrorImagesTooLarge
	case assistantwire.ContextTooLongErrorText(t):
		// The conversation's input exceeded the context/gateway length ceiling, including the numeric
		// "prompt length <N> exceeds max length <M>" forms (#24951). After the image class (an image overflow can
		// also phrase a size limit) and before account-exhausted/launcher classes, preserving the shared chain's
		// precedence ToolSearchRefused -> Image -> ContextTooLong -> AccountExhausted -> ClassifyLauncherError.
		return proto.TurnErrorContextTooLong
	case modelretry.AccountExhausted(t):
		// Explicit upstream account-pool exhaustion (#13372): ahead of model_route in case the message also names the model.
		return proto.TurnErrorUpstreamUnavailable
	case modelretry.CapacityUnavailable(t):
		// Transient upstream model-capacity shortage (#26409): ahead of model_route in case the message also names the model.
		return proto.TurnErrorCapacityUnavailable
	}
	switch models.ClassifyLauncherError(t) { // the launcher health checks' classes (launcher_health.go)
	case models.ErrKindUsageLimit:
		return proto.TurnErrorRateLimited
	case models.ErrKindUpstream:
		return proto.TurnErrorUpstreamUnavailable
	case models.ErrKindAuth:
		return proto.TurnErrorAuthFailed
	case models.ErrKindModelRoute:
		return proto.TurnErrorModelRoute
	}
	if rateLimitedRD1.MatchString(t) {
		return proto.TurnErrorRateLimited
	}
	return ""
}

// fallbackModelMissingRD1 is fleet.go's fallbackModelMissing.
var fallbackModelMissingRD1 = lazyre.New(`(?i)\b404\b|\bmodel_not_found\b`)

// sessionTurnErrorCodeRD1 is fleet.go's sessionTurnErrorCode.
func sessionTurnErrorCodeRD1(c proto.Session) string {
	if c.TurnError == "" && c.TurnErrorCode != proto.TurnErrorRateLimited {
		return ""
	}
	code := turnErrorCodeRD1(c.TurnError)
	if proto.UnrecoverableTurnErrorCode(c.TurnError) != "" {
		return code
	}
	if c.TurnErrorKind == proto.TurnErrorUsageLimit || code == "" && c.TurnErrorCode == proto.TurnErrorRateLimited {
		return proto.TurnErrorRateLimited
	}
	if f := c.ModelFallback; f != nil && f.Subtype == "model_refusal_fallback" && f.FallbackModel != "" {
		if c.TurnErrorCode == proto.TurnErrorModelFallbackUnavailable ||
			c.TurnErrorKind != proto.TurnErrorTransient && fallbackModelMissingRD1.MatchString(c.TurnError) &&
				(code == proto.TurnErrorModelRoute || strings.Contains(strings.ToLower(c.TurnError), "model_not_found")) {
			return proto.TurnErrorModelFallbackUnavailable
		}
	}
	// Preserve the runtime's own runtime_step_desync (#18239): its words match no other code.
	if code == "" && runtimeStepDesyncRD1(c) {
		return proto.TurnErrorRuntimeStepDesync
	}
	// turn_error_desync.go's upstreamInvalidArgument: the runtime's bare 400 keeps its code over a 400's words.
	if c.TurnErrorCode == proto.TurnErrorUpstreamInvalidArgument && c.TurnErrorKind == proto.TurnErrorTransient &&
		turnrecovery.InvalidArgumentWords(c.TurnError) {
		return proto.TurnErrorUpstreamInvalidArgument
	}
	// Preserve structured capacity_unavailable (#26409), including on a 503 whose words also
	// matched model_route, while keeping auth, sign-in, 429 and tool-search codes ahead of it.
	if c.TurnErrorCode == proto.TurnErrorCapacityUnavailable &&
		(code == "" || code == proto.TurnErrorCapacityUnavailable ||
			(code == proto.TurnErrorModelRoute && modelretry.UpstreamServerError(c.TurnError))) {
		return proto.TurnErrorCapacityUnavailable
	}
	// Preserve a node's transcript-streak upstream_unavailable code (#13372), including on a 503 whose words also
	// matched model_route, while keeping auth, sign-in, 429 and tool-search codes ahead of it.
	if c.TurnErrorCode == proto.TurnErrorUpstreamUnavailable &&
		(code == "" || code == proto.TurnErrorUpstreamUnavailable ||
			(code == proto.TurnErrorModelRoute && modelretry.UpstreamServerError(c.TurnError))) {
		return proto.TurnErrorUpstreamUnavailable
	}
	return code
}

// desyncErrorRD1 is turn_error_desync.go's desyncError.
var desyncErrorRD1 = lazyre.New(`^agent executor error: expected (?:pending )?tool step at index \d+, got (?:status CORTEX_STEP_STATUS_[A-Z_]+|CORTEX_STEP_TYPE_[A-Z_]+)\b`)

// runtimeStepDesyncRD1 is turn_error_desync.go's runtimeStepDesync.
func runtimeStepDesyncRD1(c proto.Session) bool {
	return c.TurnErrorCode == proto.TurnErrorRuntimeStepDesync && c.TurnErrorKind == proto.TurnErrorTransient &&
		desyncErrorRD1.MatchString(strings.TrimSpace(c.TurnError))
}
