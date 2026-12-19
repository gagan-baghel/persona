package nodecua

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/node/nodekit"
	"github.com/nwverse/persona/server/internal/proto"
)

// The real Cua Driver on a Mac (PERSONA_REAL_CUA_FILL=1), against a test window of an app you start yourself with
// bundle id PERSONA_CUA_FILL_APP (default com.example.axprobe): a plain text field named Username and an empty password
// field (NSSecureTextField) named Password, nothing else of yours. Synthetic values only; the screen must be unlocked.
// A password aimed at the password field goes in and stays hidden; one aimed at the text field is never sent (the probe
// shows there and is deleted), and nothing after it runs.
func TestComputerFillWithTheRealCuaDriver(t *testing.T) {
	if os.Getenv("PERSONA_REAL_CUA_FILL") != "1" {
		t.Skip("set PERSONA_REAL_CUA_FILL=1 with the test window open (see the comment)")
	}
	app := os.Getenv("PERSONA_CUA_FILL_APP")
	if app == "" {
		app = "com.example.axprobe"
	}
	if findCua() == "" {
		t.Skip("no Cua Driver here")
	}
	mem := computerFillMemory
	computerFillMemory = nodekit.NewFillMemory()
	t.Cleanup(func() { computerFillMemory = mem })
	ctx := context.Background()
	call := func(steps string) (*proto.ComputerResult, error) {
		t.Helper()
		const ticket = "real-cua-fill-test-ticket"
		SetFillTaker(func(got string) [][]byte {
			if got != ticket {
				return nil
			}
			return [][]byte{[]byte(computerFillUser), []byte(fillTestPassword)}
		})
		sec, _ := json.Marshal(proto.ComputerSecretFill{Ticket: ticket, App: proto.AppBundleID(app), Items: []proto.BrowserSecretItem{
			{Ref: "op://Personal/Example Login/username", Kind: proto.SecretKindText},
			{Ref: "op://Personal/Example Login/password", Kind: proto.SecretKindConcealed}}})
		return computerCall(ctx, json.RawMessage(`{"session": "persona-fill-test", "tool": "run_steps", "secrets": `+string(sec)+
			`, "args": {"app": "`+app+`", "steps": `+steps+`}}`))
	}
	fields := func() []fillElement {
		t.Helper()
		res, err := computerCall(ctx, json.RawMessage(`{"session": "persona-fill-test", "tool": "run_script", "args": {"script": `+
			`"const a = await cua.getApp(\"`+app+`\"); return {pid: a.pid, window_id: a.windowId};"}}`))
		if err != nil {
			t.Fatal(err)
		}
		var w struct {
			Value struct {
				PID      int `json:"pid"`
				WindowID int `json:"window_id"`
			} `json:"value"`
		}
		_ = json.Unmarshal(res.Output, &w)
		raw, _ := json.Marshal(map[string]any{"session": "persona-fill-test", "tool": "get_window_state", "args": map[string]any{
			"pid": w.Value.PID, "window_id": w.Value.WindowID, "tree_format": "elements", "include_screenshot": false}})
		if res, err = computerCall(ctx, raw); err != nil {
			t.Fatal(err)
		}
		var r struct {
			Elements []fillElement `json:"elements"`
		}
		_ = json.Unmarshal(res.Output, &r)
		var out []fillElement
		for _, e := range r.Elements {
			if e.Role == "AXTextField" {
				out = append(out, e)
			}
		}
		t.Logf("text fields: %+v", out)
		return out
	}

	// Aimed at the text field: the probe shows there, so the password is never sent and the click never runs.
	_, err := call(`[{"set_value": {"role": "textfield", "name": "Username", "secret": "op://Personal/Example Login/password"}},
		{"press_key": {"key": "tab"}}]`)
	if err == nil || !strings.Contains(err.Error(), "not a password field") {
		t.Fatalf("want the stop at the probe: %v", err)
	}
	if strings.Contains(err.Error(), fillTestPassword) {
		t.Fatalf("the error shows the password: %v", err)
	}
	for _, e := range fields() {
		if strings.Contains(e.Value, fillTestPassword) || strings.Contains(e.Value, fillProbe) {
			t.Fatalf("a field holds the password or the probe: %+v", e)
		}
	}

	// Aimed at the password field: it goes in and stays hidden.
	res, err := call(`[{"set_value": {"role": "textfield", "name": "Password", "secret": "op://Personal/Example Login/password"}}]`)
	if err != nil {
		t.Fatalf("the password field: %v", err)
	}
	if strings.Contains(string(res.Output)+res.Text, fillTestPassword) {
		t.Fatalf("the answer shows the password: %s", res.Output)
	}
	secure := false
	for _, e := range fields() {
		if strings.Contains(e.Value, fillTestPassword) {
			t.Fatalf("a field shows the password: %+v", e)
		}
		secure = secure || strings.Contains(e.Description, "secure")
	}
	if !secure {
		t.Fatal("no field holds secure text after the fill")
	}

	// Typed (type_text) into the password field, found by its place now that its placeholder is gone.
	if res, err = call(`[{"type_text": {"role": "textfield", "nth": 1, "secret": "op://Personal/Example Login/password"}}]`); err != nil {
		t.Fatalf("typed into the password field: %v", err)
	}
	if strings.Contains(string(res.Output)+res.Text, fillTestPassword) {
		t.Fatalf("the answer shows the password: %s", res.Output)
	}
	for _, e := range fields() {
		if strings.Contains(e.Value, fillTestPassword) {
			t.Fatalf("a field shows the password: %+v", e)
		}
	}
}
