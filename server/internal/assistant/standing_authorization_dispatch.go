package assistant

import (
	"context"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Read grants at dispatch, not while a plan waits to start, so changes made in between apply.
func (s *Service) withStandingAuthorizations(ctx context.Context, machine, cwd, text string, repositories ...string) (string, error) {
	list, err := s.standingAuthorizations(ctx)
	if err != nil {
		return "", fmt.Errorf("read standing authorizations: %w", err)
	}
	return s.withStandingAuthorizationsFromList(ctx, list, machine, cwd, text, repositories...)
}

func (s *Service) withStandingAuthorizationsFromList(ctx context.Context, list StandingAuthorizations, machine, cwd, text string, repositories ...string) (string, error) {
	seen := map[string]bool{}
	var grants []StandingAuthorization
	for _, dir := range append([]string{cwd}, repositories...) {
		scoped, err := s.standingForDirectoryFromList(ctx, list, machine, dir)
		if err != nil {
			return "", fmt.Errorf("read standing authorizations: %w", err)
		}
		for _, g := range scoped {
			if !seen[g.ID] {
				grants, seen[g.ID] = append(grants, g), true
			}
		}
	}
	if len(grants) == 0 {
		return text, nil
	}
	in := prompts.StandingAuthorizations{Text: text, Grants: make([]prompts.StandingAuthorization, 0, len(grants))}
	for _, g := range grants {
		in.Grants = append(in.Grants, prompts.StandingAuthorization{
			ID: g.ID, MachineID: g.MachineID, Directory: g.Directory, Actions: g.Actions, Conditions: g.Conditions,
			Quote: g.Quote, Source: g.Source, GrantedAt: g.GrantedAt.Format(time.RFC3339), Reversible: g.Reversible,
		})
	}
	return prompts.RenderStandingAuthorizations(in), nil
}
