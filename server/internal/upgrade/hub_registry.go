package upgrade

import "github.com/nwverse/persona/server/internal/db"

// HubMigrationRegistry registers the release catalog. Only hub-preflight.json
// can select a transition for an existing installation.
func HubMigrationRegistry() Registry { return registryFromCatalog(db.MigrationSteps) }
