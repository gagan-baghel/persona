//go:build !assistant_shard || assistant_models

package assistant

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLogicalSegmentWithoutExplicitModelInheritsConfiguredModel(t *testing.T) {
	t.Run("same launcher inherits shared and main-override models consistently across send and relay", func(t *testing.T) {
		s, f, _ := newMemLogicalFixture(t, reloadSegment("two", 2, "target-agy", "agy|runtime:runtime-agy", "agy", "active"))
		f.mu.Lock()
		f.launcherList = append(f.launcherList, proto.Launcher{Name: "agy", Source: "runtime-agy", Agent: "agy", Assistant: true})
		f.mu.Unlock()
		f.setSessions("server", proto.Session{
			SessionID: "main", Assistant: true, Agent: "agy", Launcher: "agy",
			SourceKind: proto.SourceRuntime, SourceInstanceID: "runtime-agy",
		})

		setModel(t, s, "assistant", ModelBinding{Provider: "launcher.agy", Model: "gemini-4-neon-xhigh", Effort: "xhigh"})
		userParams := map[string]any{}
		if err := s.sendModel(t.Context(), "server", "main", userParams, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if userParams["launcher"] != "agy" || userParams["model"] != "gemini-4-neon-xhigh" || userParams["effort"] != "xhigh" {
			t.Fatalf("user sendModel dropped configured model on unpinned segment: %v", userParams)
		}

		// A main-specific override on the same launcher applies equally to user sends and relayed messages.
		setModel(t, s, models.PurposeMain, ModelBinding{Provider: "launcher.agy", Model: "gemini-4-neon-main", Effort: "high"})
		userParams = map[string]any{}
		if err := s.sendModel(t.Context(), "server", "main", userParams, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if userParams["launcher"] != "agy" || userParams["model"] != "gemini-4-neon-main" || userParams["effort"] != "high" {
			t.Fatalf("user sendModel ignored purposeMain override on unpinned segment: %v", userParams)
		}
		f.sends = nil
		if err := s.deliverRelay(t.Context(), "server", "main", relayMsg{From: "other", Text: "status update", Tool: "conversation_send"}); err != nil {
			t.Fatal(err)
		}
		relayParams := f.lastSend(t)
		if relayParams["launcher"] != "agy" || relayParams["model"] != "gemini-4-neon-main" || relayParams["effort"] != "high" {
			t.Fatalf("relay send diverged from user sendModel: %v", relayParams)
		}
	})

	t.Run("segment explicit effort selects variant while inheriting global model", func(t *testing.T) {
		seg := reloadSegment("two", 2, "target-agy", "agy|runtime:runtime-agy", "agy", "active")
		seg.Effort = "low"
		s, f, _ := newMemLogicalFixture(t, seg)
		f.mu.Lock()
		f.launcherList = append(f.launcherList, proto.Launcher{Name: "agy", Source: "runtime-agy", Agent: "agy", Assistant: true})
		f.mu.Unlock()
		setModel(t, s, "assistant", ModelBinding{Provider: "launcher.agy", Model: "gemini-4-neon-xhigh", Effort: "xhigh"})
		p := map[string]any{}
		if err := s.sendModel(t.Context(), "server", "main", p, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if _, hasEffort := p["effort"]; p["launcher"] != "agy" || p["model"] != "gemini-4-neon-low" || hasEffort {
			t.Fatalf("explicit segment effort not folded into inherited model: %v", p)
		}
	})

	t.Run("segment explicit model stays pinned over global model", func(t *testing.T) {
		seg := reloadSegment("two", 2, "target-agy", "agy|runtime:runtime-agy", "agy", "active")
		seg.Model, seg.Effort = "gemini-4-neon-pinned", "medium"
		s, _, _ := newMemLogicalFixture(t, seg)
		setModel(t, s, "assistant", ModelBinding{Provider: "launcher.agy", Model: "gemini-4-neon-xhigh", Effort: "xhigh"})
		p := map[string]any{}
		if err := s.sendModel(t.Context(), "server", "main", p, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if p["launcher"] != "agy" || p["model"] != "gemini-4-neon-pinned" || p["effort"] != "medium" {
			t.Fatalf("global model overwrote explicit segment model: %v", p)
		}
	})

	t.Run("different configured launcher never rebinds or injects foreign model into active segment", func(t *testing.T) {
		s, _, _ := newMemLogicalFixture(t, reloadSegment("two", 2, "target-codex", "codex", "codex", "active"))
		setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "claude-opus", Effort: "high"})
		p := map[string]any{}
		if err := s.sendModel(t.Context(), "server", "main", p, s.lang(t.Context())); err != nil {
			t.Fatal(err)
		}
		if p["launcher"] != "codex" {
			t.Fatalf("rebound active segment to global launcher: %v", p)
		}
		if m, _ := p["model"].(string); m != "" {
			t.Fatalf("injected foreign launcher model into active segment: %v", p)
		}
		if e, _ := p["effort"].(string); e != "" {
			t.Fatalf("injected foreign launcher effort into active segment: %v", p)
		}
	})
}

func TestRuntimeMainInheritsSameLauncherAssistantModelWithoutCrossingLaunchers(t *testing.T) {
	s, f := pickFixture(t)
	f.mu.Lock()
	f.launcherList = append(f.launcherList, proto.Launcher{Name: "agy", Source: "runtime-agy", Agent: "agy", Assistant: true})
	f.known["main"] = true
	f.mu.Unlock()
	f.setSessions("server", proto.Session{
		SessionID: "main", Assistant: true, Agent: "agy", Launcher: "agy",
		SourceKind: proto.SourceRuntime, SourceInstanceID: "runtime-agy",
	})
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.agy", Model: "gemini-4-neon-xhigh", Effort: "xhigh"})

	userParams := map[string]any{}
	if err := s.sendModel(t.Context(), "server", "main", userParams, s.lang(t.Context())); err != nil {
		t.Fatal(err)
	}
	if userParams["launcher"] != "agy" || userParams["model"] != "gemini-4-neon-xhigh" || userParams["effort"] != "xhigh" {
		t.Fatalf("unsegmented runtime main dropped inherited same-launcher model: %v", userParams)
	}

	f.sends = nil
	if err := s.deliverRelay(t.Context(), "server", "main", relayMsg{From: "other", Text: "wake main", Tool: "conversation_send"}); err != nil {
		t.Fatal(err)
	}
	relayParams := f.lastSend(t)
	if relayParams["launcher"] != "agy" || relayParams["model"] != "gemini-4-neon-xhigh" || relayParams["effort"] != "xhigh" {
		t.Fatalf("relay to unsegmented runtime main dropped inherited same-launcher model: %v", relayParams)
	}

	// Switching global assistant to a different launcher must still keep the runtime main off that foreign launcher.
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.gw", Model: "other-model", Effort: "low"})
	userParams = map[string]any{}
	if err := s.sendModel(t.Context(), "server", "main", userParams, s.lang(t.Context())); err != nil {
		t.Fatal(err)
	}
	if userParams["launcher"] != nil || userParams["model"] != nil || userParams["effort"] != nil {
		t.Fatalf("foreign global assistant setting crossed into runtime main: %v", userParams)
	}
	f.sends = nil
	if err := s.deliverRelay(t.Context(), "server", "main", relayMsg{From: "other", Text: "wake main foreign", Tool: "conversation_send"}); err != nil {
		t.Fatal(err)
	}
	relayParams = f.lastSend(t)
	if relayParams["launcher"] != nil || relayParams["model"] != nil || relayParams["effort"] != nil {
		t.Fatalf("foreign global assistant setting crossed into runtime main relay: %v", relayParams)
	}
}
