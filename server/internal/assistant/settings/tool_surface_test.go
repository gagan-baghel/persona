package settings

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestToolSurfacePrecedence(t *testing.T) {
	legacy, compact := assistantwire.ToolSurfaceLegacy, assistantwire.ToolSurfaceCompact
	for _, tc := range []struct {
		name        string
		saved, file assistantwire.ToolSurfaceMode
		loadAll     bool
		channelOn   bool
		want        assistantwire.ToolSurfaceStatus
	}{
		{"default", "", "", false, false, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceDefault}},
		{"saved", compact, "", false, false, assistantwire.ToolSurfaceStatus{ConfiguredMode: compact, EffectiveMode: compact, Source: assistantwire.ToolSurfaceSettings}},
		{"file enables", legacy, compact, false, false, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: compact, Source: assistantwire.ToolSurfaceFile, FileMode: compact}},
		{"file rolls back", compact, legacy, false, false, assistantwire.ToolSurfaceStatus{ConfiguredMode: compact, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceFile, FileMode: legacy}},
		{"load all pauses without unlocking file", legacy, compact, true, false, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceLoadAll, FileMode: compact}},
		// The feature channel decides only the unsaved default, under the file and load all (#35758).
		{"the channel's default", "", "", false, true, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: compact, Source: assistantwire.ToolSurfaceDefault}},
		{"a saved mode over the channel", legacy, "", false, true, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceSettings}},
		{"the file over the channel", "", legacy, false, true, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceFile, FileMode: legacy}},
		{"load all over the channel", "", "", true, true, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceLoadAll}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.IncludesDirections = true
			if got := ResolveToolSurface(tc.saved, tc.file, tc.loadAll, tc.channelOn); got != tc.want {
				t.Errorf("status = %+v, want %+v", got, tc.want)
			}
		})
	}
}
