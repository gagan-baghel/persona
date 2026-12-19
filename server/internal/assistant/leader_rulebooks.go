package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/memrecall"
)

// A leader's managed rulebooks in its context (docs/assistant/rulebooks.md) are the rulebooks component's
// (internal/assistant/rulebooks, its LeaderSection). The root keeps the names its callers have: context.go,
// leader_memory.go and memory_extension_source.go add the section with leaderRulebooksSectionWith, and
// direct_leader_test.go reads it with leaderRulebooksSection.

// leaderRulebooksSection is the snapshot section of the rulebooks leader conversation session on machine reads
// (leaderRulebooksSectionWith), outside a turn's dedup.
func (s *Service) leaderRulebooksSection(ctx context.Context, machine, session string) string {
	return s.leaderRulebooksSectionWith(ctx, machine, session, nil)
}

// leaderRulebooksSectionWith is that section, its rules added to the turn's dedup under the keys the memory sections
// check (normalizeMemoryLine, memory_entity.go); the rulebooks' personal rules are read only for the owner's own
// conversation (ownersPersonal).
func (s *Service) leaderRulebooksSectionWith(ctx context.Context, machine, session string, dedup *memrecall.TurnDedup) string {
	return s.rulebooks().LeaderSection(ctx, machine, session, dedup, s.ownersPersonal, normalizeMemoryLine)
}
