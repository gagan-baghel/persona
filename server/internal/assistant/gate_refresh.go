package assistant

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/commandgate"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/proto"
)

func (s *Service) invalidateAssistantLark(ctx context.Context) (buswire.None, error) {
	if s.devs == nil {
		return buswire.None{}, nil
	}
	return buswire.None{}, commandgate.InvalidateNodes(ctx, s.devs.ConnectedNodeIDs(), func(ctx context.Context, id string) error {
		return s.nodeCall(ctx, id, assistantwire.MethodAssistantLarkInvalidate, struct{}{}, nil)
	})
}

// commandGateHost is the command gate component's Host (assistant/commandgate): the policy lives in manager.json
// (readCommandGatePolicy, managerjson_wire.go), and a change reaches the nodes as invalidateAssistantLark above.
type commandGateHost struct{ s *Service }

var _ commandgate.Host = commandGateHost{}

func (s *Service) sotaToolSurfaceOn(ctx context.Context) bool {
	return s.ToolSurfaceStatus(ctx).EffectiveMode == assistantwire.ToolSurfaceCompact
}

func (s *Service) ToolSurfaceStatus(ctx context.Context) assistantwire.ToolSurfaceStatus {
	v := s.settings(ctx)
	return settings.ResolveToolSurface(v.ToolSurface, s.commandGate.Features().ToolSurfaceMode(), settings.BoolOn(v.LoadAllTools), settings.ToolSurfaceChannelOn(v.UILabs, v.Record))
}

func (s *Service) UpdateToolSurface(ctx context.Context, update assistantwire.ToolSurfaceUpdate) (assistantwire.ToolSurfaceStatus, error) {
	if s.store() == nil {
		return assistantwire.ToolSurfaceStatus{}, errors.New("no database on this hub")
	}
	_, err := s.updateSettings(ctx, func(v *Settings) error {
		if err := settings.CheckToolSurfaceUpdate(v.ToolSurface, s.commandGate.Features().ToolSurfaceMode(), update); err != nil {
			return err
		}
		v.ToolSurface = update.Mode
		return nil
	})
	if err == nil && update.Mode != update.ExpectedMode {
		s.mcpChanges.Notify()
		s.broadcastEvent(context.WithoutCancel(ctx), assistantwire.SettingsChangedEvent{Type: assistantwire.SettingsChangedEventType, Manager: assistantwire.ManagerID(s.id)})
	}
	return s.ToolSurfaceStatus(ctx), err
}

func (h commandGateHost) ConfigFile() string { return h.s.repositoryConfig }
func (h commandGateHost) ReadPolicy(file string) (proto.CommandGatePolicy, error) {
	return readCommandGatePolicy(file)
}
func (h commandGateHost) InvalidateLark(ctx context.Context) error {
	_, err := h.s.invalidateAssistantLark(ctx)
	return err
}
func (h commandGateHost) Logf(format string, args ...any) { h.s.logf(format, args...) }
