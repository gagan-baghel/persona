package assistant

import (
	"context"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistant/convattention"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// The conversation attention's side of the root package (#7891, internal/assistant/convattention): the component on
// first use, the Host it reaches the rest of the assistant through, and the scan's page bound under the name
// supervise_owner_result.go, which #19908's lane owns, reads it by.

// convAttentionComponentRef is the Service's convAttention field: the main conversation's silent-round unread cache,
// made at its first use.
type convAttentionComponentRef = atomic.Pointer[convattention.Component]

// conversationAttentionScan is how many pages of the main conversation's tail the scan reads at most
// (convattention.ScanPages); the owner result's history reads its tail as far (supervise_owner_result.go).
const conversationAttentionScan = convattention.ScanPages

// conversationAttention is the Service's conversation attention (internal/assistant/convattention). A Service gets it
// at its first use, a Service a test builds as a literal too, with the empty cache the Service's own field had before
// the move.
func (s *Service) conversationAttention() *convattention.Component {
	if c := s.convAttention.Load(); c != nil {
		return c
	}
	s.convAttention.CompareAndSwap(nil, convattention.New(convattentionHost{s, s, s}))
	return s.convAttention.Load()
}

// convattentionHost is the conversation attention's Host: the Service it forwards to, held in a field (platform_host.go
// says why).
type convattentionHost struct {
	platform.Base
	platform.SessionLookup
	s *Service
}

var _ convattention.Host = convattentionHost{}

func (h convattentionHost) NodeLayer() bool { return h.s.nodeLayer() }

func (h convattentionHost) PublishSessions(machine string) { h.s.publishSessions(machine) }

func (h convattentionHost) SettingsMainRoute(ctx context.Context) (session, machine string) {
	cfg := h.s.settings(ctx)
	return cfg.Main, cfg.mainRouteMachine()
}
