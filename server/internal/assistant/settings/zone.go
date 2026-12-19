package settings

import "time"

// Zone is the time zone the assistant's settings name (their timezone, which the phone reports: PUT
// /api/v1/assistant), else this machine's own while the user's is unknown (tz empty or not a zone this machine knows),
// as the hub reads times (its userLocation). The root package's zoneOf forwards to it, and the north star's command
// reads the setting through it without a Service.
func Zone(tz string) *time.Location {
	if tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.Local
}
