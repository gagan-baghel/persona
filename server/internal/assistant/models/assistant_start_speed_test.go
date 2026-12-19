package models

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAssistantStartSpeedOf(t *testing.T) {
	c, _ := newRoleLaunchComponent(t, proto.Launcher{Name: "cx", Agent: "codex", Source: "zshrc"})
	for _, tc := range []struct {
		name              string
		preset            ModelTier
		tier, speed, note string
	}{
		{"codex fast", ModelTier{Launcher: "codex", Speed: "fast"}, "priority", "fast", ""},
		{"codex alias ultrafast", ModelTier{Launcher: "cx", Speed: "ultrafast"}, "ultrafast", "ultrafast", ""},
		{"codex standard", ModelTier{Launcher: "codex", Speed: "standard"}, "", "", ""},
		{"codex unset", ModelTier{Launcher: "codex"}, "", "", ""},
		{"claude fast", ModelTier{Launcher: "claude", Speed: "fast"}, "", "", "fast speed was not applied"},
		{"no launcher", ModelTier{Speed: "fast"}, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := c.AssistantStartSpeedOf(t.Context(), "box", tc.preset)
			note := got.Note(i18n.En)
			if got.ServiceTier() != tc.tier || got.Speed() != tc.speed || (tc.note == "") != (note == "") || !strings.Contains(note, tc.note) {
				t.Fatalf("got tier %q speed %q note %q", got.ServiceTier(), got.Speed(), note)
			}
		})
	}
}
