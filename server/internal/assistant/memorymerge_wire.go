package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/memorymerge"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// The memory merge report's side of the root package (#7891, internal/assistant/memorymerge): the Host it reaches the
// rest of the assistant through, the push with its card source, and the root's name for the loop service_run.go runs.

// memoryMergeLoop tells the memory merges until ctx ends (service_run.go). The component holds no state, so the loop
// runs on one made here, a Service a test builds as a literal too.
func (s *Service) memoryMergeLoop(ctx context.Context) {
	memorymerge.New(memoryMergeHost{s, s}).Loop(ctx)
}

// memoryMergeHost is the memory merge report's Host: the Service it forwards to, held in a field (platform_host.go
// says why).
type memoryMergeHost struct {
	platform.Base
	s *Service
}

var _ memorymerge.Host = memoryMergeHost{}

// MachineAndMain reads the settings once for both.
func (h memoryMergeHost) MachineAndMain(ctx context.Context) (machine, main string) {
	cfg := h.s.settings(ctx)
	return cfg.MachineID, cfg.Main
}

func (h memoryMergeHost) SpaceCwd(ctx context.Context, d Device, space string) string {
	return h.s.spaceCwd(ctx, d, space)
}

// TellMerged's push tags its card source here, where TestAllAssistantPushesTagCardSource reads it.
func (h memoryMergeHost) TellMerged(ctx context.Context, n Notification) {
	s := h.s
	s.push(withCard(ctx, cardMemoryMerge), n)
}
