package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// What a remembered kind of task (tasks.trust, trustKey: machine|directory|read or edit) covers (#8095): the directory
// and every directory under it, on that machine, with that access. Pure path normalization, breadth checks and tree
// matching live in internal/assistant/settings/task_trust.go.

// trustHome is a machine's home as its node names it and as its links resolve ("" when the same or not reported).
type trustHome struct{ home, real string }

func (h trustHome) asSettings() settings.TrustHome { return settings.NewTrustHome(h.home, h.real) }

// trustHomes reads the machines' homes once for one decision.
func (s *Service) trustHomes(ctx context.Context) map[string]trustHome {
	out := map[string]trustHome{}
	for _, d := range s.devices(ctx) {
		out[d.ID] = trustHome{home: d.Home, real: d.HomeReal}
	}
	return out
}

func toSettingsTrustHomes(homes map[string]trustHome) map[string]settings.TrustHome {
	if len(homes) == 0 {
		return nil
	}
	out := make(map[string]settings.TrustHome, len(homes))
	for id, h := range homes {
		out[id] = h.asSettings()
	}
	return out
}

func trustDir(dir string, h trustHome) string   { return settings.TrustDir(dir, h.asSettings()) }
func trustTreeDir(dir string, h trustHome) bool { return settings.TrustTreeDir(dir, h.asSettings()) }
func trustCovers(have map[string]bool, homes map[string]trustHome, key string) bool {
	return settings.TrustCovers(have, toSettingsTrustHomes(homes), key)
}

// trustCover is trustCovers for one decision over the kinds and homes read now: covered(key) says whether key starts
// without asking. A failed read covers nothing but the keys read (none), so a plan asks.
func (s *Service) trustCover(ctx context.Context) func(key string) bool {
	have := s.trustedKinds(ctx)
	if len(have) == 0 {
		return func(string) bool { return false }
	}
	homes := s.trustHomes(ctx)
	return func(key string) bool { return trustCovers(have, homes, key) }
}
