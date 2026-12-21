package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/db"
)

// Only stopped upgrades go through the registry. Fresh databases run the
// same SQL from the catalog without a switch journal.
func HubMigrationRegistry() Registry {
	registry := registryFromCatalog(db.MigrationSteps)
	for i := range registry.units {
		unit := &registry.units[i].migration
		transform := unit.Transform
		unit.Transform = func(ctx context.Context, sql db.MigrationSQL) error {
			if err := drillFence(ctx, sql); err != nil {
				return err
			}
			return transform(ctx, sql)
		}
	}
	return registry
}

func drillFence(ctx context.Context, sql db.MigrationSQL) error {
	var database string
	if err := sql.QueryRow(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		return err
	}
	state := filepath.Join(os.Getenv("PERSONA_HOME"), "controlled-upgrade")
	raw, err := os.ReadFile(filepath.Join(state, "attempt.json"))
	if err != nil {
		return err
	}
	var attempt struct {
		Phase  string `json:"phase"`
		Backup string `json:"backup"`
	}
	if err := json.Unmarshal(raw, &attempt); err != nil {
		return err
	}
	if attempt.Phase != "may_commit" || attempt.Backup == "" {
		return errors.New("drill SQL ran before may_commit")
	}
	if _, err := os.Stat(filepath.Join(attempt.Backup, "manifest.json")); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "drill observed may_commit for %s\n", database)
	return nil
}
