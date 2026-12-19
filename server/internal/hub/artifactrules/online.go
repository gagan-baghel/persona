package artifactrules

import (
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// Online reports whether a published page is currently serving: active and not expired.
func Online(art db.PublishedArtifact, now time.Time) bool {
	return art.Status == "active" && (art.ExpiresAt == nil || art.ExpiresAt.After(now))
}
