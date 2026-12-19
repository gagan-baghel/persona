package artifactrules

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func TestOnline(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	future := now.Add(time.Hour)
	past := now.Add(-time.Hour)
	for _, tc := range []struct {
		name string
		art  db.PublishedArtifact
		want bool
	}{
		{"active no expiry", db.PublishedArtifact{Status: "active"}, true},
		{"active future expiry", db.PublishedArtifact{Status: "active", ExpiresAt: &future}, true},
		{"active past expiry", db.PublishedArtifact{Status: "active", ExpiresAt: &past}, false},
		{"inactive", db.PublishedArtifact{Status: "revoked"}, false},
	} {
		if got := Online(tc.art, now); got != tc.want {
			t.Errorf("Online(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
