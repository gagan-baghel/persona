//go:build !persona_without_health && !persona_core_only

package all

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/modules/health/intaketest"
)

func TestHealthWaterImportDatabase(t *testing.T) {
	intaketest.CheckWaterImport(t, filepath.Join("..", "health", "testdata"), func(t *testing.T, water *intaketest.Water) (http.Handler, intaketest.Store) {
		h := newHealthHost(t, healthDB(t))
		h.water = water
		return serveHealth(t, h), h.d
	})
}
