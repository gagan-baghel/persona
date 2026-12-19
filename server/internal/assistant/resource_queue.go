package assistant

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/sharedresources"
	"github.com/nwverse/persona/server/internal/proto"
	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

// sharedResources creates a stateless adapter for the runner queue and session
// lanes. The manager store owns leases, definitions and notifications.
func (s *Service) sharedResources() *sharedresources.Component {
	return sharedresources.New(sharedresourcesHost{s, s, s})
}

type verifiedLaneCallerKey struct{}

func (s *Service) laneAgent(ctx context.Context, machine, session string) bool {
	row, listed := s.nodeSession(machine, session)
	return session != "" && !s.isMainOn(ctx, machine, session) && (!listed || !s.isAssistantRow(row))
}

// resourceToolNames are the runner tools. Lane tools require a verified caller.
var resourceToolNames = sharedresources.ToolNames()

// resourceDefinitions and resourceMirror are what the scheduled work queue reads (orchestration_policy.go).
func (s *Service) resourceDefinitions(ctx context.Context) ([]rq.Definition, error) {
	return s.sharedResources().Definitions(ctx)
}
func (s *Service) resourceMirror(ctx context.Context, id string) rq.Snapshot {
	return s.sharedResources().Mirror(ctx, id)
}

// resourceRoutes serves the shared resources' routes (service.go).
func (s *Service) resourceRoutes() { s.sharedResources().Routes() }

// resourceTool runs one of the resource_* tools for session on machine (tools.go, fleet_tools.go).
func (s *Service) resourceTool(ctx context.Context, machine, session, name string, args json.RawMessage) proto.ToolResult {
	return s.sharedResources().Tool(ctx, s.canonical(machine), session, name, args)
}

// resourceLoop refreshes the shared resources until ctx ends (service_run.go).
func (s *Service) resourceLoop(ctx context.Context) { s.sharedResources().Loop(ctx) }

// sharedresourcesHost is the shared resources' Host: the Service it forwards to, held in a field (platform_host.go
// says why).
type sharedresourcesHost struct {
	platform.Base
	platform.Routes
	s *Service
}

var _ sharedresources.Host = sharedresourcesHost{}

// LaneSession distinguishes a confirmed exit from a stale or missing device snapshot.
// A manager notice may only reach a session within the owner's A2A scope.
func (h sharedresourcesHost) LaneSession(ctx context.Context, machine, session string) (proto.Session, bool) {
	row, presence, err := h.s.sessionState(ctx, machine, session)
	if err != nil || !presence.listed {
		return proto.Session{}, err == nil && presence.absent
	}
	if row.Archived || row.IsDeleted() {
		return proto.Session{}, true
	}
	if !h.s.a2aEndpointAllowed(ctx, h.s.a2aConfig(ctx), a2aRef{machine, session}, true) {
		return proto.Session{}, false
	}
	return h.s.a2aDecorated(row), false
}

// Nodes is the Service's devices, read at each call as the queue read s.devs before it moved: nil when the Service has
// none (a nil Devices converts to a nil Nodes).
func (h sharedresourcesHost) Nodes() sharedresources.Nodes { return h.s.devs }
