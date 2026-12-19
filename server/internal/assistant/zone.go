package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// location is the user's time zone (the phone reports it: PUT /api/v1/assistant, kept in the settings), else this
// machine's own while the user's is unknown (the hub reads times the same way: its userLocation).
func (s *Service) location(ctx context.Context) *time.Location {
	return zoneOf(s.settings(ctx).Timezone)
}

// zoneOf is the time zone named tz, else this machine's own (tz empty or not a zone this machine knows): settings.Zone,
// which the north star's command reads too.
func zoneOf(tz string) *time.Location { return settings.Zone(tz) }
