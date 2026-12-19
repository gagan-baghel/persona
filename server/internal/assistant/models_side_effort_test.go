//go:build !assistant_shard || assistant_models

package assistant

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSideConversationSendModelPreservesEffort(t *testing.T) {
	setup := func(t *testing.T, session proto.Session) *Service {
		t.Helper()
		s, f, _ := modelService(t)
		f.mu.Lock()
		f.zshrc = map[string][]proto.Launcher{
			"server": {
				{
					Name:      "claude-custom",
					Agent:     "claude",
					Source:    "zshrc",
					Assistant: true,
					Model:     "claude-opus-5-5",
				},
			},
		}
		f.mu.Unlock()
		setModel(t, s, "assistant", ModelBinding{
			Provider: "launcher.claude-custom",
			Model:    "claude-opus-5-5",
			Effort:   "xhigh",
		})
		f.setSessions("server", session)
		return s
	}

	t.Run("follow-up carries over active session effort when message omits effort", func(t *testing.T) {
		reqModel := "claude-opus-5-5"
		s := setup(t, proto.Session{
			SessionID:      "side-1",
			Assistant:      true,
			Agent:          "claude",
			Launcher:       "claude-custom",
			Model:          "claude-opus-5-5",
			RequestedModel: &reqModel,
			Effort:         "xhigh",
		})
		p := map[string]any{}
		if err := s.sendModel(t.Context(), "server", "side-1", p, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if p["launcher"] != "claude-custom" || p["model"] != "claude-opus-5-5" || p["effort"] != "xhigh" {
			t.Fatalf("follow-up dropped side conversation effort: %v", p)
		}
	})

	t.Run("explicit effort on follow-up overrides session effort", func(t *testing.T) {
		reqModel := "claude-opus-5-5"
		s := setup(t, proto.Session{
			SessionID:      "side-2",
			Assistant:      true,
			Agent:          "claude",
			Launcher:       "claude-custom",
			Model:          "claude-opus-5-5",
			RequestedModel: &reqModel,
			Effort:         "xhigh",
		})
		p := map[string]any{"effort": "low"}
		if err := s.sendModel(t.Context(), "server", "side-2", p, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if p["launcher"] != "claude-custom" || p["effort"] != "low" {
			t.Fatalf("explicit follow-up effort did not win: %v", p)
		}
	})

	t.Run("empty session effort stays unset on follow-up", func(t *testing.T) {
		reqModel := "claude-opus-5-5"
		s := setup(t, proto.Session{
			SessionID:      "side-3",
			Assistant:      true,
			Agent:          "claude",
			Launcher:       "claude-custom",
			Model:          "claude-opus-5-5",
			RequestedModel: &reqModel,
			Effort:         "",
		})
		p := map[string]any{}
		if err := s.sendModel(t.Context(), "server", "side-3", p, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if e, _ := p["effort"].(string); e != "" {
			t.Fatalf("unexpected effort injected for empty session effort: %q (%v)", e, p)
		}
	})
}
