package commandgate

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/proto"
)

// Features contains the opt-in settings scoped to the main conversation.
type Features struct {
	sotaToolSurface assistantwire.ToolSurfaceMode
	writeBoundary   proto.AssistantWriteBoundary
}

func (f Features) ToolSurfaceMode() assistantwire.ToolSurfaceMode { return f.sotaToolSurface }

func (f Features) ToolSurfaceOn() bool { return f.sotaToolSurface == assistantwire.ToolSurfaceCompact }

func (f Features) Boundary() proto.AssistantWriteBoundary { return f.writeBoundary }

func (f Features) Clone() Features {
	f.writeBoundary.WritableRoots = slices.Clone(f.writeBoundary.WritableRoots)
	return f
}

func (f Features) Equal(other Features) bool {
	return f.sotaToolSurface == other.sotaToolSurface && f.writeBoundary.Equal(other.writeBoundary)
}

func (f Features) Validate() error {
	if err := f.writeBoundary.Validate(); err != nil {
		return fmt.Errorf("assistant.write_boundary: %w", err)
	}
	return nil
}

func ReadFeatures(file string) (Features, error) {
	raw, err := managerconf.Sections(file, "assistant.sota_tool_surface", "assistant.write_boundary")
	if err != nil {
		return Features{}, err
	}
	return DecodeFeatures(raw)
}

func DecodeFeatures(raw []byte) (Features, error) {
	var in struct {
		Assistant struct {
			SOTAToolSurface *bool                        `json:"sota_tool_surface,omitempty"`
			WriteBoundary   proto.AssistantWriteBoundary `json:"write_boundary,omitzero"`
		} `json:"assistant"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return Features{}, err
	}
	f := Features{writeBoundary: in.Assistant.WriteBoundary}
	if on := in.Assistant.SOTAToolSurface; on != nil {
		f.sotaToolSurface = assistantwire.ToolSurfaceLegacy
		if *on {
			f.sotaToolSurface = assistantwire.ToolSurfaceCompact
		}
	}
	return f, f.Validate()
}

func (c *Component) Features() Features {
	if c == nil {
		return Features{}
	}
	current, dirty := c.features.read(c.host.ConfigFile(), false, ReadFeatures, c.host.Logf)
	if dirty {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
	return current
}
