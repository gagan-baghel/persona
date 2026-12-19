//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestNewConversationProfileEffortIgnoresBareStartEffort(t *testing.T) {
	setup := func(t *testing.T, binding ModelBinding) (*Service, *fakeHub) {
		t.Helper()
		s, f := pickFixture(t)
		putLaunchers(t, s,
			models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
				Name:    "gw",
				BaseURL: "https://gw.example",
				Model:   "claude-opus-5-5[1m]",
				Effort:  "high",
			}},
		)
		setModel(t, s, "assistant", binding)
		return s, f
	}

	t.Run("bare effort on side conversation keeps profile xhigh", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "xhigh"})
		code, sess := startConv(t, s, `{"prompt":"hello","effort":"high"}`)
		p := f.lastSend(t)
		if code != http.StatusOK || p["launcher"] != "gw" || p["model"] != "claude-opus-5-5[1m]" || p["effort"] != "xhigh" || sess.Effort != "xhigh" {
			t.Fatalf("bare start effort overrode profile: code=%d sess.Effort=%q send=%v", code, sess.Effort, p)
		}
		if sess.ModelPick != nil {
			t.Fatalf("bare start effort must keep no model_pick: %+v", sess.ModelPick)
		}
	})

	t.Run("bare effort on main conversation keeps profile xhigh", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "xhigh"})
		code, sess := startConv(t, s, `{"prompt":"hello","main":true,"effort":"high"}`)
		p := f.lastSend(t)
		if code != http.StatusOK || p["launcher"] != "gw" || p["model"] != "claude-opus-5-5[1m]" || p["effort"] != "xhigh" || sess.Effort != "xhigh" {
			t.Fatalf("bare start effort overrode main profile: code=%d sess.Effort=%q send=%v", code, sess.Effort, p)
		}
	})

	t.Run("bare effort on space conversation keeps profile xhigh", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "xhigh"})
		code, sess := startConv(t, s, `{"prompt":"hello","space":"health","effort":"high"}`)
		p := f.lastSend(t)
		if code != http.StatusOK || p["launcher"] != "gw" || p["model"] != "claude-opus-5-5[1m]" || p["effort"] != "xhigh" || sess.Effort != "xhigh" {
			t.Fatalf("bare start effort overrode space profile: code=%d sess.Effort=%q send=%v", code, sess.Effort, p)
		}
	})

	t.Run("bare effort does not force effort when profile leaves effort empty", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]"})
		code, sess := startConv(t, s, `{"prompt":"hello","effort":"high"}`)
		p := f.lastSend(t)
		if code != http.StatusOK || p["launcher"] != "gw" || p["model"] != "claude-opus-5-5[1m]" {
			t.Fatalf("unexpected start: code=%d send=%v", code, p)
		}
		if e, _ := p["effort"].(string); e != "" || sess.Effort != "" {
			t.Fatalf("bare start effort leaked into empty-effort profile: sess.Effort=%q send=%v", sess.Effort, p)
		}
	})

	t.Run("default start omitting effort uses profile xhigh", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "xhigh"})
		code, sess := startConv(t, s, `{"prompt":"hello"}`)
		p := f.lastSend(t)
		if code != http.StatusOK || p["launcher"] != "gw" || p["model"] != "claude-opus-5-5[1m]" || p["effort"] != "xhigh" || sess.Effort != "xhigh" {
			t.Fatalf("default start missed profile effort: code=%d sess.Effort=%q send=%v", code, sess.Effort, p)
		}
	})

	t.Run("explicit launcher with effort still overrides profile effort", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "xhigh"})
		for _, body := range []string{
			`{"prompt":"hello","launcher":"gw","model":"claude-opus-5-5[1m]","effort":"low"}`,
			`{"prompt":"hello","launcher":"gw","effort":"low"}`,
			`{"prompt":"hello","model":"claude-opus-5-5[1m]","effort":"low"}`,
		} {
			code, sess := startConv(t, s, body)
			p := f.lastSend(t)
			if code != http.StatusOK || p["launcher"] != "gw" || p["effort"] != "low" || sess.Effort != "low" {
				t.Fatalf("%s: explicit pick effort lost: code=%d sess.Effort=%q send=%v", body, code, sess.Effort, p)
			}
		}
	})

	t.Run("applied model profile xhigh wins over bare start effort and survives follow-up", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "high"})
		if r := request(s, http.MethodPut, "/api/v1/model-profiles/perf",
			`{"revision":0,"name":"Performance","purposes":{"assistant":{"provider":"launcher.gw","model":"claude-opus-5-5[1m]","effort":"xhigh"}}}`); r.Code != http.StatusOK {
			t.Fatalf("save profile: %d %s", r.Code, r.Body.String())
		}
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/perf/apply", ""); r.Code != http.StatusOK {
			t.Fatalf("apply profile: %d %s", r.Code, r.Body.String())
		}
		code, sess := startConv(t, s, `{"prompt":"hello","effort":"high"}`)
		p := f.lastSend(t)
		if code != http.StatusOK || p["launcher"] != "gw" || p["model"] != "claude-opus-5-5[1m]" || p["effort"] != "xhigh" || sess.Effort != "xhigh" {
			t.Fatalf("bare start effort overrode applied profile: code=%d sess.Effort=%q send=%v", code, sess.Effort, p)
		}
		reqModel := "claude-opus-5-5[1m]"
		f.setSessions("server", proto.Session{
			SessionID:      sess.SessionID,
			Assistant:      true,
			Launcher:       "gw",
			Model:          reqModel,
			RequestedModel: &reqModel,
			Effort:         sess.Effort,
		})
		if follow, err := send(t, s, sess.SessionID, map[string]any{}); err != nil || follow["effort"] != "xhigh" {
			t.Fatalf("follow-up lost profile effort: %v %v", follow, err)
		}
	})

	t.Run("explicit runtime and channel with effort still overrides profile effort", func(t *testing.T) {
		s, f := conversationSpecFixture(t)
		setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "previous-model", Effort: "xhigh"})
		code, sess := startConv(t, s, `{"prompt":"hello","runtime":"codex","channel":"fresh-route","effort":"low"}`)
		p := f.lastSend(t)
		if code != http.StatusOK || p["effort"] != "low" || sess.Effort != "low" {
			t.Fatalf("explicit route effort lost: code=%d sess.Effort=%q send=%v", code, sess.Effort, p)
		}
	})

	t.Run("explicit per-conversation effort pick and follow-up override are preserved", func(t *testing.T) {
		s, f := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "xhigh"})
		reqModel := "claude-opus-5-5[1m]"
		f.setSessions("server",
			proto.Session{SessionID: "main", Assistant: true, Launcher: "gw", Model: reqModel, RequestedModel: &reqModel, Effort: "xhigh"},
			proto.Session{SessionID: "side-explicit", Assistant: true, Launcher: "gw", Model: reqModel, RequestedModel: &reqModel, Effort: "low"},
		)
		if r := putPick(t, s, "main", `{"launcher":"gw","model":"claude-opus-5-5[1m]","effort":"low"}`); r.Code != http.StatusOK {
			t.Fatalf("putPick: %d %s", r.Code, r.Body.String())
		}
		if p, err := send(t, s, "main", map[string]any{}); err != nil || p["effort"] != "low" {
			t.Fatalf("conversation model_pick effort lost: %v %v", p, err)
		}
		if p, err := send(t, s, "side-explicit", map[string]any{}); err != nil || p["effort"] != "low" {
			t.Fatalf("side conversation explicit effort lost: %v %v", p, err)
		}
		if p, err := send(t, s, "side-explicit", map[string]any{"effort": "medium"}); err != nil || p["effort"] != "medium" {
			t.Fatalf("explicit follow-up effort lost: %v %v", p, err)
		}
	})

	t.Run("sub-agent start effort is unaffected", func(t *testing.T) {
		s, _ := setup(t, ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "xhigh"})
		setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.gw", Model: "claude-opus-5-5[1m]", Effort: "medium"})
		p, err := s.AgentStartParams(t.Context(), AgentStartParams{
			MachineID: "server",
			Params:    map[string]any{"cwd": "/home/me/code"},
		})
		if err != nil || p["effort"] != "medium" {
			t.Fatalf("agent.new default effort changed: %v %v", p, err)
		}
		p, err = s.AgentStartParams(t.Context(), AgentStartParams{
			MachineID: "server",
			Params:    map[string]any{"cwd": "/home/me/code", "effort": "low"},
		})
		if err != nil || p["effort"] != "low" {
			t.Fatalf("agent.new explicit effort changed: %v %v", p, err)
		}
	})
}
