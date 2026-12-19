package extmgr

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// computerFillHarness is a manager with the fake provider installed, Cua Driver on for a Mac whose node stages fills
// as a node does, and the assistant's side faked.
type computerFillHarness struct {
	t         *testing.T
	h         *Manager
	m         *Machine
	seen      func() (int, []computerCallSeen)
	mu        sync.Mutex
	ready     error
	approve   func(card proto.SecretHandoffInput) (string, string)
	cards     []proto.SecretHandoffInput
	cardSites []string
	cardItems [][]string
	staged    [][]byte
	logs      []string
	providers string
}

func newComputerFillHarness(t *testing.T) *computerFillHarness {
	h, _ := extensionTestHub(t)
	f := &computerFillHarness{t: t, h: h, approve: func(proto.SecretHandoffInput) (string, string) { return "device:phone-1", "" }}
	logf := h.opts.Logf
	h.opts.Logf = func(format string, args ...any) {
		f.mu.Lock()
		f.logs = append(f.logs, fmt.Sprintf(format, args...))
		f.mu.Unlock()
		logf(format, args...)
	}
	ctx := context.Background()
	f.providers = filepath.Join(t.TempDir(), "calls.jsonl")
	mux := h.routes()
	_, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", h.cfg.Token, `{"source": "dir:`+secretProviderPackage(t, "example-vault", "exv", f.providers)+`"}`)
	if c, body := call(t, mux, "POST", "/api/v1/plugins/-/install", h.cfg.Token, fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); c != 200 {
		t.Fatalf("install: %d %v", c, body)
	}
	waitLong(t, "the provider found", func() bool { _, ok := h.SecretProviderOf("exv://Example/item/ok"); return ok })
	f.m, f.seen = computerMac(t, h, "mac")
	f.m.mu.Lock()
	f.m.info.Capabilities = append(f.m.info.Capabilities, nodeproto.ComputerSecretFill)
	f.m.mu.Unlock()
	if err := h.extensions.reg.SetEnabled(ctx, cuaExtensionID, true, "test"); err != nil {
		t.Fatal(err)
	}
	// app_approval on: the fill card stands for it, so no app card is asked here
	if err := h.extensions.reg.SetConfig(ctx, cuaExtensionID, json.RawMessage(`{"machines": ["mac"], "app_approval": true}`), "test"); err != nil {
		t.Fatal(err)
	}
	var priv *ecdh.PrivateKey
	fakeNoLockMu.Lock()
	fakeApps["mac"] = `{"apps": [{"name": "Example Sign In", "bundle_id": "com.example.SignIn", "running": true},
		{"name": "Safari", "bundle_id": "com.apple.Safari"}, {"name": "Terminal", "bundle_id": "com.apple.Terminal"}]}`
	fakeStage["mac"] = func(raw json.RawMessage) (any, error) {
		var sp proto.SecretStageParams
		_ = json.Unmarshal(raw, &sp)
		if !sp.Fill {
			return nil, fmt.Errorf("a stage without fill")
		}
		if sp.Check {
			priv, _ = ecdh.P256().GenerateKey(rand.Reader)
			return proto.SecretStageResult{Key: base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()), KeyID: "k1"}, nil
		}
		values, err := proto.OpenSecretFill(priv, sp.KeyID, sp.Sealed)
		if err != nil {
			return nil, err
		}
		f.mu.Lock()
		f.staged = values
		f.mu.Unlock()
		return proto.SecretStageResult{Ticket: "ticket-1", ExpiresAt: time.Now().Add(time.Minute)}, nil
	}
	fakeNoLockMu.Unlock()
	t.Cleanup(func() {
		fakeNoLockMu.Lock()
		delete(fakeApps, "mac")
		delete(fakeStage, "mac")
		fakeNoLockMu.Unlock()
	})
	h.opts.SecretFillReady = func(context.Context, string) error { return f.ready }
	h.opts.ApproveSecretFill = func(_ context.Context, _, _, machine, site string, items []string, card proto.SecretHandoffInput) (string, string, error) {
		f.mu.Lock()
		f.cards, f.cardSites, f.cardItems = append(f.cards, card), append(f.cardSites, site), append(f.cardItems, items)
		f.mu.Unlock()
		by, answer := f.approve(card)
		return by, answer, nil
	}
	return f
}

func (f *computerFillHarness) run(args string) proto.ToolResult {
	return f.h.callComputerTool(context.Background(), "conv-0001-abcdef", "computer_run", json.RawMessage(args))
}

func (f *computerFillHarness) noValues(what, text string) {
	f.t.Helper()
	for _, v := range fillTestValues {
		if strings.Contains(text, v) {
			f.t.Fatalf("%s holds a value:\n%s", what, text)
		}
	}
}

// resolves are the fake provider's resolutions so far.
func (f *computerFillHarness) resolves() []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(readFile(f.t, f.providers), "\n") {
		var c struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &c) == nil && c.Method == "resolve" {
			out = append(out, c.Params)
		}
	}
	return out
}

const computerFillTestSteps = `[{"type_text": {"role": "textfield", "name": "Username", "secret": "exv://Example/Site Login/username"}},
	{"set_value": {"role": "AXSecureTextField", "name": "Password", "secret": "exv://Example/Site Login/password"}},
	{"click": {"role": "button", "name": "Sign In"}}]`

func TestComputerRunFillsAnAppAfterTheCard(t *testing.T) {
	f := newComputerFillHarness(t)
	out := f.run(`{"machine": "mac", "app": "Example Sign In", "steps": ` + computerFillTestSteps + `, "observe": {}}`)
	if out.IsError {
		t.Fatalf("fill: %+v", out)
	}
	if len(f.cards) != 1 || f.cardSites[0] != "app://com.example.signin" || !slices.Equal(f.cardItems[0], []string{"exv://Example/Site Login"}) {
		t.Fatalf("card %+v for %v %v", f.cards, f.cardSites, f.cardItems)
	}
	c := f.cards[0]
	card, _ := json.Marshal(c)
	if c.App != "Example Sign In" || c.AppID != "com.example.SignIn" || c.Agent != "Example Sign In" || c.Site != "" || c.MachineName != "mac" ||
		len(c.Variables) != 2 || c.Variables[1].Name != "password" || strings.Contains(string(card), "exv://") {
		t.Fatalf("the card: %s", card)
	}
	f.noValues("the card", string(card))
	resolves := f.resolves()
	if len(resolves) != 2 {
		t.Fatalf("resolved %d times", len(resolves))
	}
	for _, r := range resolves {
		if p, _ := r["purpose"].(map[string]any); p["kind"] != "fill" || p["id"] != "app://com.example.signin" || p["machine"] != "mac" {
			t.Fatalf("purpose %v", r["purpose"])
		}
	}
	if len(f.staged) != 2 || string(f.staged[0]) != fillTestValues["username"] || string(f.staged[1]) != fillTestValues["password"] {
		t.Fatalf("the node was given %d values", len(f.staged))
	}
	_, calls := f.seen()
	var runs []computerCallSeen
	for i, c := range calls {
		raw, _ := json.Marshal(c)
		f.noValues("a computer call", string(raw))
		if c.Tool == "run_steps" {
			runs = append(runs, c)
			if i == 0 || calls[i-1].Tool != "list_windows" || calls[i-1].Session != "persona-conv-000" {
				t.Fatalf("the conversation's session is looked at again right before: %+v", calls)
			}
		}
	}
	if len(runs) != 1 {
		t.Fatalf("run_steps calls: %+v", runs)
	}
	r := runs[0]
	want := proto.ComputerSecretFill{Ticket: "ticket-1", App: "com.example.SignIn", Items: []proto.BrowserSecretItem{
		{Ref: "exv://Example/Site Login/username", Kind: "text"}, {Ref: "exv://Example/Site Login/password", Kind: "concealed"}}}
	if r.Secrets == nil || r.Secrets.Ticket != want.Ticket || r.Secrets.App != want.App || !slices.Equal(r.Secrets.Items, want.Items) ||
		r.Args["app"] != "com.example.SignIn" || r.Args["pid"] != nil || r.Args["observe"] == nil || r.Session != "persona-conv-000" {
		t.Fatalf("run_steps: %+v %+v", r.Args, r.Secrets)
	}
	result, _ := json.Marshal(out)
	f.noValues("the tool's answer", string(result))
	f.noValues("the log", strings.Join(f.logs, "\n"))
}

func TestComputerRunRefusesAFillBeforeTheCard(t *testing.T) {
	steps := computerFillTestSteps
	for _, c := range []struct{ name, args, want string }{
		{"a script", `{"machine": "mac", "script": "await cua.type('exv://Example/Site Login/password')"}`, "a script cannot take secret references"},
		{"a pid", `{"machine": "mac", "app": "Example Sign In", "pid": 42, "steps": ` + steps + `}`, "not a process or window"},
		{"no app", `{"machine": "mac", "steps": ` + steps + `}`, "name the app"},
		{"an unknown app", `{"machine": "mac", "app": "Nowhere", "steps": ` + steps + `}`, "does not know an app"},
		{"a browser", `{"machine": "mac", "app": "Safari", "steps": ` + steps + `}`, "browser_run"},
		{"a terminal", `{"machine": "mac", "app": "Terminal", "steps": ` + steps + `}`, "does not fill secrets into Terminal"},
		{"a secret that is not a string", `{"machine": "mac", "app": "Example Sign In", "steps": [{"type_text": {"secret": 7}}]}`, "secret is a reference"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newComputerFillHarness(t)
			out := f.run(c.args)
			if !out.IsError || !strings.Contains(out.Content[0].Text, c.want) || !strings.HasPrefix(out.Content[0].Text, "Nothing was filled") {
				t.Fatalf("want a refusal with %q: %+v", c.want, out)
			}
			if len(f.cards) != 0 || len(f.resolves()) != 0 || f.staged != nil {
				t.Fatal("a card was asked or a value read")
			}
		})
	}
	t.Run("the node is older", func(t *testing.T) {
		f := newComputerFillHarness(t)
		f.m.mu.Lock()
		f.m.info.Capabilities = slices.DeleteFunc(f.m.info.Capabilities, func(c string) bool { return c == nodeproto.ComputerSecretFill })
		f.m.mu.Unlock()
		if out := f.run(`{"machine": "mac", "app": "Example Sign In", "steps": ` + steps + `}`); !out.IsError || !strings.Contains(out.Content[0].Text, "older than filling apps") {
			t.Fatalf("%+v", out)
		}
	})
	t.Run("the assistant cannot", func(t *testing.T) {
		f := newComputerFillHarness(t)
		f.ready = fmt.Errorf("the hub is older than secret hand-offs")
		if out := f.run(`{"machine": "mac", "app": "Example Sign In", "steps": ` + steps + `}`); !out.IsError || !strings.Contains(out.Content[0].Text, "older than secret hand-offs") {
			t.Fatalf("%+v", out)
		}
	})
}

func TestComputerRunFillDeclinedReadsNothing(t *testing.T) {
	f := newComputerFillHarness(t)
	f.approve = func(proto.SecretHandoffInput) (string, string) { return "", "The user declined filling these secrets." }
	out := f.run(`{"machine": "mac", "app": "Example Sign In", "steps": ` + computerFillTestSteps + `}`)
	if !out.IsError || !strings.Contains(out.Content[0].Text, "declined") {
		t.Fatalf("%+v", out)
	}
	_, calls := f.seen()
	if len(f.resolves()) != 0 || f.staged != nil || slices.ContainsFunc(calls, func(c computerCallSeen) bool { return c.Tool == "run_steps" }) {
		t.Fatal("a declined fill read a value or ran")
	}
}

func TestStepSecretRefs(t *testing.T) {
	refs, err := stepSecretRefs(json.RawMessage(`[{"type_text": {"secret": "op://a/b/c"}}, {"tool": "set_value", "args": {"secret": "op://a/b/d"}},
		{"type_text": {"secret": "op://a/b/c"}, "expect": {"text": "op://not/a/ref"}}, {"click": {"name": "x"}}]`))
	if err != nil || !slices.Equal(refs, []string{"op://a/b/c", "op://a/b/d"}) {
		t.Fatalf("%v %v", refs, err)
	}
	if refs, err := stepSecretRefs(json.RawMessage(`"not steps"`)); err != nil || refs != nil {
		t.Fatalf("%v %v", refs, err)
	}
}
