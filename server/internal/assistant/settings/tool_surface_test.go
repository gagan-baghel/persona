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
		want        assistantwire.ToolSurfaceStatus
	}{
		{"default", "", "", false, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceDefault}},
		{"saved", compact, "", false, assistantwire.ToolSurfaceStatus{ConfiguredMode: compact, EffectiveMode: compact, Source: assistantwire.ToolSurfaceSettings}},
		{"file enables", legacy, compact, false, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: compact, Source: assistantwire.ToolSurfaceFile, FileMode: compact}},
		{"file rolls back", compact, legacy, false, assistantwire.ToolSurfaceStatus{ConfiguredMode: compact, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceFile, FileMode: legacy}},
		{"load all pauses without unlocking file", legacy, compact, true, assistantwire.ToolSurfaceStatus{ConfiguredMode: legacy, EffectiveMode: legacy, Source: assistantwire.ToolSurfaceLoadAll, FileMode: compact}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.IncludesDirections = true
			if got := ResolveToolSurface(tc.saved, tc.file, tc.loadAll); got != tc.want {
				t.Errorf("status = %+v, want %+v", got, tc.want)
			}
		})
	}
}
