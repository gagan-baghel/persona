package skillimport

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// fakeHost is the skill import's Host for these tests: the assistant's computer and id, the settings' change lock,
// and the cards it was asked to put up, answered with answer.
type fakeHost struct {
	*platformtest.FakeBase
	machine string
	id      string
	change  sync.Mutex
	mu      sync.Mutex
	asked   []proto.Interaction
	answer  proto.Resolution
	// lockedAtAsk: the change lock was held while a card waited.
	lockedAtAsk bool
}

var _ Host = (*fakeHost)(nil)

// errNoMachine stands in for the root's error when the assistant has no computer.
var errNoMachine = errors.New("no assistant machine")

func (h *fakeHost) Ask(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, ix)
	if h.change.TryLock() {
		h.change.Unlock()
	} else {
		h.lockedAtAsk = true
	}
	return h.answer, nil
}

func (h *fakeHost) AssistantMachine(context.Context) string { return h.machine }

func (h *fakeHost) MissingAssistantMachine(context.Context) error { return errNoMachine }

func (h *fakeHost) AssistantCwd(d assistantwire.Device) string {
	return d.Home + "/.persona/assistant-" + h.id
}

func (h *fakeHost) AssistantRel() string { return ".persona/assistant-" + h.id }

func (h *fakeHost) AssistantID() string { return h.id }

func (h *fakeHost) SettingsChange() sync.Locker { return &h.change }

// nodeCall is one skills.import call the fake node received, and whether the settings' change lock was held for it.
type nodeCall struct {
	device string
	params map[string]any
	locked bool
}

// importRig is a component on a fake host whose computer "server" answers skills.import with answer (nil: an empty
// result), recording each call.
func importRig(t *testing.T, answer func(op string) (any, error)) (*Component, *fakeHost, func() []nodeCall) {
	t.Helper()
	h := &fakeHost{FakeBase: platformtest.NewBase(t), machine: "server", id: "example"}
	h.SetDevices(assistantwire.Device{ID: "server", Home: "/home/example", Name: "Example computer"})
	var mu sync.Mutex
	var calls []nodeCall
	h.HandleCalls(func(_ context.Context, device, method string, params any) (any, error) {
		if method != "skills.import" {
			return nil, errors.New("unexpected method " + method)
		}
		raw, _ := json.Marshal(params)
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		locked := !h.change.TryLock()
		if !locked {
			h.change.Unlock()
		}
		mu.Lock()
		calls = append(calls, nodeCall{device, p, locked})
		mu.Unlock()
		op, _ := p["op"].(string)
		if answer == nil {
			return assistantskills.ImportResult{}, nil
		}
		return answer(op)
	})
	return New(h), h, func() []nodeCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]nodeCall(nil), calls...)
	}
}

// environment is the target's environment for the rig's computer and id.
func environment(id string) string {
	scope := id + "\x00server"
	sum := sha256.Sum256([]byte(scope + "\x00/home/example/.persona/assistant-" + id))
	return hex.EncodeToString(sum[:])
}

func post(c *Component, body, role string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/skills/import", strings.NewReader(body))
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	w := httptest.NewRecorder()
	c.ImportSkill(w, r)
	return w
}

// errorCode is the code of an error body apierr wrote.
func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	return body.Code
}

func TestArguments(t *testing.T) {
	archive := base64.StdEncoding.EncodeToString([]byte("PK"))
	for raw, ok := range map[string]bool{
		`{"op":"preview","archive":"` + archive + `"}`:                                   true,
		`{"op":"install","archive":"` + archive + `","reference":"r","environment":"e"}`: true,
		`{"op":"undo","reference":"r","environment":"e"}`:                                true,
		`{"op":"cancel","reference":"r","environment":"e"}`:                              true,
		`{"op":"status","reference":"r","environment":"e"}`:                              true,
		`null`:                            false,
		`[]`:                              false,
		`{"op":"preview","archive":null}`: false,
		`{"op":"preview","archive":"` + archive + `","path":"/arbitrary"}`: false,
		`{"op":"preview","archive":"` + archive + `"} {}`:                  false,
		`{"op":"remove","reference":"r","environment":"e"}`:                false,
		`{"op":"preview"}`: false,
		`{"op":"preview","archive":"` + archive + `","reference":"r"}`:                       false,
		`{"op":"preview","archive":"` + archive + `","environment":"e"}`:                     false,
		`{"op":"install","reference":"r","environment":"e"}`:                                 false,
		`{"op":"undo","archive":"` + archive + `","reference":"r","environment":"e"}`:        false,
		`{"op":"status","environment":"e"}`:                                                  false,
		`{"op":"status","reference":"r"}`:                                                    false,
		`{"op":"status","reference":"` + strings.Repeat("r", 257) + `","environment":"e"}`:   false,
		`{"op":"status","reference":"r","environment":"` + strings.Repeat("e", 129) + `"}`:   false,
		`{"op":"status","reference":"` + strings.Repeat("r", 256) + `","environment":"e"}`:   true,
		`{"op":"status","reference":"r","environment":"` + strings.Repeat("e", 128) + `"}`:   true,
		`{"op":"preview","archive":"` + strings.Repeat("A", 6<<20) + `"}`:                    false,
		`{"op":"status","reference":"r","environment":"e","archive":"` + archive + `"}`:      false,
		`{"op":"cancel","reference":"r","environment":"e","machine_id":"other"}`:             false,
		`{"op":"cancel","reference":"r","environment":"e","dir":"/arbitrary","scope":"any"}`: false,
	} {
		in, err := skillImportArguments(json.RawMessage(raw))
		if (err == nil) != ok {
			t.Errorf("%.80s: %v, want ok %v", raw, err, ok)
		}
		if err != nil && err.Error() != "skill_import_request" {
			t.Errorf("%.80s: %v, want skill_import_request", raw, err)
		}
		if ok && err == nil && in.Op == "" {
			t.Errorf("%.80s: no operation read", raw)
		}
	}
}

func TestOperations(t *testing.T) {
	for _, op := range []string{"preview", "install", "cancel", "undo", "status"} {
		if !validSkillImport(skillImportInput{ImportRequest: assistantskills.ImportRequest{Op: op}}) {
			t.Errorf("%s refused", op)
		}
	}
	for _, op := range []string{"", "delete", "Preview", "list"} {
		if validSkillImport(skillImportInput{ImportRequest: assistantskills.ImportRequest{Op: op}}) {
			t.Errorf("%q accepted", op)
		}
	}
}

func TestNodeErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{errors.New("unknown method skills.import"), "node_outdated"},
		{&rpc.Error{Code: "unknown_method", Message: "private implementation detail"}, "node_outdated"},
		{&rpc.Error{Message: "unknown method skills.import"}, "node_outdated"},
		{&rpc.Error{Code: "skill_zip_path", Message: "private filesystem detail"}, "skill_zip_path"},
		{&rpc.Error{Code: "no_machine", Message: "kept"}, "no_machine"},
		{errors.New("private transport detail"), "internal"},
		{context.DeadlineExceeded, "timeout"},
	} {
		got := cleanSkillImportError(tc.err)
		var coded *rpc.Error
		if !errors.As(got, &coded) || coded.Code != tc.code {
			t.Errorf("%v: %v, want code %s", tc.err, got, tc.code)
			continue
		}
		if strings.Contains(coded.Message, "private") {
			t.Errorf("%v: the node's detail leaks: %q", tc.err, coded.Message)
		}
	}
	if got := cleanSkillImportError(apierr.ErrOffline); got != apierr.ErrOffline {
		t.Errorf("offline: %v, want it unchanged", got)
	}
}

func TestErrorStatuses(t *testing.T) {
	for code, status := range map[string]int{
		"node_outdated":             http.StatusConflict,
		"skill_conflict":            http.StatusConflict,
		"skill_import_expired":      http.StatusConflict,
		"skill_import_changed":      http.StatusConflict,
		"skill_environment_changed": http.StatusConflict,
		"skill_undo_changed":        http.StatusConflict,
		"skill_import_busy":         http.StatusTooManyRequests,
		"skill_import_io":           http.StatusInternalServerError,
		"skill_import_request":      http.StatusBadRequest,
		"skill_zip_path":            http.StatusUnprocessableEntity,
		"skill_metadata":            http.StatusUnprocessableEntity,
	} {
		w := httptest.NewRecorder()
		writeSkillImportError(w, &rpc.Error{Code: code, Message: code})
		if w.Code != status || errorCode(t, w) != code {
			t.Errorf("%s: %d %s, want %d", code, w.Code, w.Body, status)
		}
	}
	w := httptest.NewRecorder()
	writeSkillImportError(w, apierr.ErrOffline)
	want := httptest.NewRecorder()
	apierr.Call(want, apierr.ErrOffline)
	if w.Code != want.Code || w.Body.String() != want.Body.String() {
		t.Errorf("offline: %d %s, want apierr.Call's %d %s", w.Code, w.Body, want.Code, want.Body)
	}
}

func TestRouteTargetsTheAssistantsDirectory(t *testing.T) {
	c, _, calls := importRig(t, func(string) (any, error) {
		return assistantskills.ImportResult{Status: "previewed", Name: "example-skill", Reference: "opaque"}, nil
	})
	w := post(c, `{"op":"preview","archive":"UEs="}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	var out skillImportOutput
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Name != "example-skill" || out.Reference != "opaque" || out.Machine != "Example computer" || out.Environment != environment("example") {
		t.Fatalf("answer: %+v", out)
	}
	got := calls()
	if len(got) != 1 || got[0].device != "server" || !got[0].locked {
		t.Fatalf("calls: %+v", got)
	}
	want := map[string]any{"dir": ".persona/assistant-example", "scope": "example\x00server", "op": "preview", "archive": "UEs=", "reference": ""}
	if len(got[0].params) != len(want) {
		t.Fatalf("params: %+v, want %+v", got[0].params, want)
	}
	for k, v := range want {
		if got[0].params[k] != v {
			t.Errorf("params[%s] = %v, want %v", k, got[0].params[k], v)
		}
	}
}

func TestRouteScopesTheBuiltInManager(t *testing.T) {
	c, h, calls := importRig(t, nil)
	h.id = ""
	if w := post(c, `{"op":"preview","archive":"UEs="}`, ""); w.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	if got := calls(); len(got) != 1 || got[0].params["scope"] != assistantwire.AssistantID+"\x00server" {
		t.Fatalf("calls: %+v", got)
	}
}

func TestRouteRefusals(t *testing.T) {
	c, h, calls := importRig(t, nil)
	for _, role := range []string{"answer", "read", "extension"} {
		if w := post(c, `{"op":"preview","archive":"UEs="}`, role); w.Code != http.StatusForbidden {
			t.Errorf("role %q: %d %s", role, w.Code, w.Body)
		}
	}
	for _, body := range []string{
		`{"op":"preview","path":"/arbitrary"}`, `{"op":"preview","machine_id":"other"}`, `{"op":"preview","dir":"/x"}`,
		`{"op":"preview"} {}`, `{"op":"remove"}`, `not json`,
	} {
		if w := post(c, body, ""); w.Code != http.StatusBadRequest || errorCode(t, w) != "skill_import_request" {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	large := `{"op":"preview","archive":"` + strings.Repeat("A", 6<<20) + `"}`
	if w := post(c, large, ""); w.Code != http.StatusRequestEntityTooLarge || errorCode(t, w) != "skill_import_request" {
		t.Errorf("large: %d %.200s", w.Code, w.Body)
	}
	if w := post(c, `{"op":"install","archive":"UEs=","reference":"r","environment":"another"}`, ""); w.Code != http.StatusConflict ||
		errorCode(t, w) != "skill_environment_changed" {
		t.Errorf("stale environment: %d %s", w.Code, w.Body)
	}
	h.machine = ""
	if w := post(c, `{"op":"preview","archive":"UEs="}`, ""); w.Code < 400 || !strings.Contains(w.Body.String(), errNoMachine.Error()) {
		t.Errorf("no computer: %d %s", w.Code, w.Body)
	}
	h.machine = "server"
	h.SetDevices(assistantwire.Device{ID: "server", Name: "Example computer"})
	if w := post(c, `{"op":"preview","archive":"UEs="}`, ""); w.Code < 400 || !strings.Contains(w.Body.String(), errNoMachine.Error()) {
		t.Errorf("no home: %d %s", w.Code, w.Body)
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("a refused request reached the node: %+v", got)
	}
}

func TestToolInstallAsksWithTheReceipt(t *testing.T) {
	expires := time.Now().Add(time.Minute)
	c, h, calls := importRig(t, func(op string) (any, error) {
		switch op {
		case "status":
			return assistantskills.ImportResult{Status: "previewed", Name: "example-skill", Files: 2, Bytes: 10, ExpiresAt: expires}, nil
		case "install":
			return assistantskills.ImportResult{Status: "installed", Name: "example-skill", Reference: "undo-1"}, nil
		}
		return nil, errors.New("unexpected " + op)
	})
	allow := true
	h.answer = proto.Resolution{Allow: &allow}
	env := environment("example")
	raw := `{"op":"install","archive":"UEs=","reference":"r1","environment":"` + env + `"}`
	text, err := c.Tool(t.Context(), "server", "c1", json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	var out skillImportOutput
	if err := json.Unmarshal([]byte(text), &out); err != nil || out.Status != "installed" || out.Reference != "undo-1" || out.Environment != env {
		t.Fatalf("answer %s: %v", text, err)
	}
	if len(h.asked) != 1 || h.lockedAtAsk {
		t.Fatalf("cards: %+v, lock held while asking: %v", h.asked, h.lockedAtAsk)
	}
	card := h.asked[0]
	if !strings.HasPrefix(card.ID, "ix_") || len(card.ID) != len("ix_")+12 || card.CreatedAt.IsZero() || !card.ExpiresAt.Equal(expires) ||
		!strings.Contains(card.Summary, "example-skill") || !strings.Contains(card.Summary, "Example computer") {
		t.Fatalf("card: %+v (receipt expires %v)", card, expires)
	}
	// The rest of the card is compared whole, so a field it gains or loses fails here.
	rest := card
	rest.ID, rest.CreatedAt, rest.ExpiresAt, rest.Summary = "", time.Time{}, time.Time{}, ""
	want := proto.Interaction{MachineID: "server", SessionID: "c1", SessionTitle: "Persona", Kind: proto.IxPermission,
		ToolName: "skill_import", DecisionClass: proto.DecisionIrreversible,
		ToolInput: json.RawMessage(`{"bytes":10,"files":2,"machine":"Example computer","name":"example-skill"}`)}
	if !reflect.DeepEqual(rest, want) {
		t.Fatalf("card:\n%+v\nwant:\n%+v", rest, want)
	}
	got := calls()
	if len(got) != 2 || got[0].params["op"] != "status" || got[0].params["reference"] != "r1" || got[1].params["op"] != "install" ||
		!got[0].locked || !got[1].locked {
		t.Fatalf("calls: %+v", got)
	}
}

func TestToolRefusals(t *testing.T) {
	receipt := "previewed"
	c, h, calls := importRig(t, func(op string) (any, error) {
		if op == "status" {
			return assistantskills.ImportResult{Status: receipt, Name: "example-skill", ExpiresAt: time.Now().Add(time.Minute)}, nil
		}
		return nil, errors.New("private transport detail")
	})
	env := environment("example")
	install := json.RawMessage(`{"op":"install","archive":"UEs=","reference":"r1","environment":"` + env + `"}`)
	h.answer = proto.Resolution{Allow: new(bool)}
	if text, err := c.Tool(t.Context(), "server", "c1", install); err != nil || text != "The user declined the change: nothing changed." {
		t.Fatalf("declined: %q %v", text, err)
	}
	if _, err := c.Tool(t.Context(), "", "", install); err == nil || !strings.Contains(err.Error(), "calling conversation") {
		t.Fatalf("no conversation: %v", err)
	}
	receipt = "installed"
	if _, err := c.Tool(t.Context(), "server", "c1", install); err == nil || !strings.HasPrefix(err.Error(), "skill_import_changed") {
		t.Fatalf("changed receipt: %v", err)
	}
	for _, got := range calls() {
		if got.params["op"] != "status" {
			t.Fatalf("an unapproved install reached the node: %+v", got)
		}
	}
	allow := true
	h.answer, receipt = proto.Resolution{Allow: &allow}, "previewed"
	_, err := c.Tool(t.Context(), "server", "c1", install)
	if err == nil || !strings.HasPrefix(err.Error(), "internal: the outcome may be unknown") || strings.Contains(err.Error(), "private") {
		t.Fatalf("failed install: %v", err)
	}
	_, err = c.Tool(t.Context(), "server", "c1", json.RawMessage(`{"op":"cancel","reference":"r1","environment":"`+env+`"}`))
	if err == nil || !strings.HasPrefix(err.Error(), "internal: no installation or undo was requested") {
		t.Fatalf("failed cancel: %v", err)
	}
	if _, err := c.Tool(t.Context(), "server", "c1", json.RawMessage(`{"op":"install"}`)); err == nil || err.Error() != "skill_import_request" {
		t.Fatalf("bad arguments: %v", err)
	}
}
