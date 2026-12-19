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

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The fake provider's items for browser fills (secret_providers_test.go serves them): exv://Example/<item>/<field>.
var (
	fillTestKinds  = map[string]wire.SecretFieldKind{"username": "text", "password": "concealed", "one-time password": "otp"}
	fillTestValues = map[string]string{"username": "synthetic-user@example.com", "password": secretValueForTest,
		"one-time password": "otpauth://totp/x?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}
)

func fillTestItem(ref string) (string, []string, bool) {
	parts := strings.Split(strings.TrimPrefix(ref, "exv://"), "/")
	if len(parts) != 3 {
		return "", nil, false
	}
	switch parts[1] {
	case "Site Login":
		return parts[1], []string{"https://login.example.com/signin", "android://com.example.app"}, true
	case "Wide Login":
		return parts[1], []string{"example.com"}, true
	case "No Site":
		return parts[1], nil, true
	case "Other Login":
		return parts[1], []string{"https://example.org"}, true
	}
	return "", nil, false
}

func TestFillReferenceParts(t *testing.T) {
	for ref, want := range map[string][2]string{
		"op://Personal/Example Login/password":                        {"op://Personal/Example Login", "password"},
		"op://Personal/Example Login/Sign-in/one-time password":       {"op://Personal/Example Login", "one-time password"},
		"op://Personal/Example Login/one-time password?attribute=otp": {"op://Personal/Example Login", "one-time password"},
	} {
		if item, field := fillItem(ref), fillField(ref); item != want[0] || field != want[1] {
			t.Errorf("%s: item %q field %q", ref, item, field)
		}
	}
}

// fillHarness is a manager with the fake provider installed, ego on for a Mac that stages and fills as a node does,
// and the assistant's side faked: it records what each part was asked.
type fillHarness struct {
	t         *testing.T
	h         *Manager
	mu        sync.Mutex
	probe     string // the page the browser shows
	ready     error
	approve   func(card proto.SecretHandoffInput) (string, string)
	cards     []proto.SecretHandoffInput
	cardSites []string
	cardItems [][]string
	staged    [][]byte
	calls     []map[string]any
	logs      []string
	providers string // the fake provider's record of its calls
}

func newFillHarness(t *testing.T) *fillHarness {
	h, _ := extensionTestHub(t)
	f := &fillHarness{t: t, h: h, probe: "https://login.example.com/signin?next=%2F",
		approve: func(proto.SecretHandoffInput) (string, string) { return "device:phone-1", "" }}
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
	if err := h.extensions.reg.SetEnabled(ctx, egoExtensionID, true, "test"); err != nil {
		t.Fatal(err)
	}
	var priv *ecdh.PrivateKey
	egoMacWithCalls(t, h, "mac", func(method string, raw json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case method == "browser.call" && p["probe"] == true:
			out, _ := json.Marshal(map[string]any{"url": f.probe, "title": "Sign in"})
			return proto.ComputerResult{Output: out}, nil
		case method == "browser.call":
			f.calls = append(f.calls, p)
			return proto.ComputerResult{Output: json.RawMessage(`{"value":"signed in","secret_fills":2,"secret_fields_cleared":2}`)}, nil
		case method == proto.MethodSecretStage:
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
			f.staged = values
			return proto.SecretStageResult{Ticket: "ticket-1", ExpiresAt: time.Now().Add(time.Minute)}, nil
		}
		return nil, nil
	})
	if err := h.setExtensionMachine(ctx, egoExtensionID, "mac", true); err != nil {
		t.Fatal(err)
	}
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

func (f *fillHarness) run(script string) proto.ToolResult {
	args, _ := json.Marshal(map[string]any{"machine": "mac", "script": script})
	return f.h.callBrowserTool(context.Background(), "", "conv-0001-abcdef", "browser_run", args)
}

// resolves are the fake provider's resolutions so far.
func (f *fillHarness) resolves() []map[string]any {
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

// noFillValues fails when what holds a value the fake provider gives.
func (f *fillHarness) noFillValues(what, text string) {
	f.t.Helper()
	for _, v := range fillTestValues {
		if strings.Contains(text, v) {
			f.t.Fatalf("%s holds a value:\n%s", what, text)
		}
	}
}

const fillTestScript = `await page.fill("@3", {secret: "exv://Example/Site Login/username"});
await page.fill("@4", {secret: 'exv://Example/Site Login/password'});
await page.click("@5");`

func TestBrowserRunFillsAfterTheCard(t *testing.T) {
	f := newFillHarness(t)
	out := f.run(fillTestScript)
	if out.IsError {
		t.Fatalf("fill: %+v", out)
	}
	if len(f.cards) != 1 || f.cardSites[0] != "https://login.example.com" || !slices.Equal(f.cardItems[0], []string{"exv://Example/Site Login"}) {
		t.Fatalf("card %+v on %v for %v", f.cards, f.cardSites, f.cardItems)
	}
	card, _ := json.Marshal(f.cards[0])
	if strings.Contains(string(card), "exv://") || len(f.cards[0].Variables) != 2 || f.cards[0].Variables[1].Name != "password" ||
		f.cards[0].Cwd != "https://login.example.com" || f.cards[0].Site != "login.example.com" || f.cards[0].MachineName != "mac" || !strings.Contains(f.cards[0].Variables[0].Title, "Site Login") {
		t.Fatalf("the card names references or misses what it fills: %s", card)
	}
	f.noFillValues("the card", string(card))
	resolves := f.resolves()
	if len(resolves) != 2 {
		t.Fatalf("resolved %d times", len(resolves))
	}
	for _, r := range resolves {
		if p, _ := r["purpose"].(map[string]any); p["kind"] != "fill" || p["id"] != "login.example.com" || p["machine"] != "mac" || len(p) != 3 {
			t.Fatalf("purpose %v", r["purpose"])
		}
	}
	if len(f.staged) != 2 || string(f.staged[0]) != fillTestValues["username"] || string(f.staged[1]) != fillTestValues["password"] {
		t.Fatalf("the node was given %d values", len(f.staged))
	}
	if len(f.calls) != 1 {
		t.Fatalf("browser calls: %d", len(f.calls))
	}
	params, _ := json.Marshal(f.calls[0])
	f.noFillValues("the browser call", string(params))
	var sec proto.BrowserSecretFill
	raw, _ := json.Marshal(f.calls[0]["secrets"])
	_ = json.Unmarshal(raw, &sec)
	want := proto.BrowserSecretFill{Ticket: "ticket-1", Site: "https://login.example.com", Items: []proto.BrowserSecretItem{
		{Ref: "exv://Example/Site Login/username", Kind: "text"}, {Ref: "exv://Example/Site Login/password", Kind: "concealed"}}}
	if sec.Ticket != want.Ticket || sec.Site != want.Site || !slices.Equal(sec.Items, want.Items) {
		t.Fatalf("secrets sent: %s", params)
	}
	// A frame of another origin may take a value only on the item's own websites, one list per reference, as the
	// provider described them (the lists the page was matched against): never more.
	_, websites, _ := fillTestItem("exv://Example/Site Login/password")
	if len(sec.FrameWebsites) != 2 || !slices.Equal(sec.FrameWebsites[0], websites) || !slices.Equal(sec.FrameWebsites[1], websites) {
		t.Fatalf("frame websites sent: %s", params)
	}
	result, _ := json.Marshal(out)
	f.noFillValues("the tool's answer", string(result))
	f.noFillValues("the log", strings.Join(f.logs, "\n"))
	var audit strings.Builder
	for _, a := range f.h.store.(*extensionStore).audits() {
		if a.plugin == "example-vault" {
			fmt.Fprintf(&audit, "%s %s %s\n", a.action, a.actor, a.detail)
		}
	}
	f.noFillValues("the provider's audit", audit.String())
	if strings.Count(audit.String(), "secret_resolved device:phone-1") != 2 || !strings.Contains(audit.String(), `"reference":"exv://Example/Site Login/password"`) {
		t.Fatalf("audit:\n%s", audit.String())
	}
}

func TestBrowserRunRefusesAFillBeforeTheCard(t *testing.T) {
	for _, c := range []struct {
		name, probe, script, want string
		ready                     error
	}{
		{"another site", "https://login.example.net/", fillTestScript, "not one of the websites", nil},
		{"a look-alike host", "https://login.example.com.example.net/", fillTestScript, "not one of the websites", nil},
		{"http", "http://login.example.com/", fillTestScript, "not one of the websites", nil},
		{"no page", "about:blank", fillTestScript, "open the sign-in page", nil},
		{"an item without websites", "https://login.example.com/", `await page.fill("@1", {secret: "exv://Example/No Site/password"});`, "has no website", nil},
		{"one item off the site", "https://login.example.com/", fillTestScript + `await page.fill("@6", {secret: "exv://Example/Other Login/password"});`, "Other Login", nil},
		{"a computer that cannot", "https://login.example.com/", fillTestScript, "update", fmt.Errorf("mac cannot fill secrets now: update")},
		{"too many", "https://login.example.com/", strings.Repeat(`await page.fill("@1", {secret: "exv://Example/Site Login/username"}); `, 1) +
			func() string {
				var b strings.Builder
				for i := range 9 {
					fmt.Fprintf(&b, "await page.fill(\"@1\", {secret: \"exv://Example/Wide Login/f%d\"});\n", i)
				}
				return b.String()
			}(), "at most 8", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFillHarness(t)
			f.probe, f.ready = c.probe, c.ready
			out := f.run(c.script)
			if !out.IsError || !strings.Contains(out.Content[0].Text, c.want) || !strings.Contains(out.Content[0].Text, "Nothing was filled") {
				t.Fatalf("answer %+v; want %q", out, c.want)
			}
			if len(f.cards) != 0 || len(f.resolves()) != 0 || f.staged != nil || len(f.calls) != 0 {
				t.Fatalf("asked anyway: %d cards, %d resolves, staged %v, %d calls", len(f.cards), len(f.resolves()), f.staged != nil, len(f.calls))
			}
		})
	}
}

func TestBrowserRunFillDeclinedReadsNothing(t *testing.T) {
	f := newFillHarness(t)
	f.approve = func(proto.SecretHandoffInput) (string, string) { return "", "The user declined filling these secrets." }
	out := f.run(fillTestScript)
	if !out.IsError || !strings.Contains(out.Content[0].Text, "declined") {
		t.Fatalf("%+v", out)
	}
	if len(f.resolves()) != 0 || f.staged != nil || len(f.calls) != 0 {
		t.Fatal("read or filled after a no")
	}
}

func TestBrowserRunWithoutReferencesIsUnchanged(t *testing.T) {
	f := newFillHarness(t)
	out := f.run(`await page.fill("@3", "plain text"); await page.goto("https://example.com/"); return 1;`)
	if out.IsError || len(f.cards) != 0 || len(f.calls) != 1 || f.calls[0]["secrets"] != nil || f.staged != nil {
		t.Fatalf("a plain call went the secret way: %+v %v", out, f.calls)
	}
	if refs := f.h.scriptSecretRefs("const a = \"exv://Example/Site Login/username\", b = `exv://x/${y}/z`, c = \"https://example.com\", d = \"op://none/x/y\", e = \"exv://Example/Site Login/username\";"); !slices.Equal(refs, []string{"exv://Example/Site Login/username"}) {
		t.Fatalf("refs = %q", refs)
	}
}

func TestFillRulesStayApartFromAgentRules(t *testing.T) {
	f := newFillHarness(t)
	ctx := context.Background()
	h := f.h
	item := "exv://Example/Site Login"
	if err := h.AddHandoffRules(ctx, FillRules([]string{item}, "https://login.example.com", "mac", "example-vault", "device:phone-1", time.Now())); err != nil {
		t.Fatal(err)
	}
	if !h.FillRuleCovers(ctx, item, "https://login.example.com", "mac") {
		t.Fatal("the rule does not cover its item, site and computer")
	}
	for _, c := range [][3]string{{item, "https://login.example.com", "other"}, {item, "https://example.com", "mac"}, {"exv://Example/Other Login", "https://login.example.com", "mac"}} {
		if h.FillRuleCovers(ctx, c[0], c[1], c[2]) {
			t.Fatalf("covers %v", c)
		}
	}
	if h.HandoffRuleCovers(ctx, item, "https://login.example.com", "mac") {
		t.Fatal("a fill rule spares an Agent's hand-off card")
	}
	views := h.handoffRulesOf(ctx, "example-vault")
	if len(views) != 1 || views[0].Kind != "fill" || views[0].Launcher != "https://login.example.com" {
		t.Fatalf("views %+v", views)
	}
}
