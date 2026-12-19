package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/clientapps"
	"github.com/nwverse/persona/server/internal/prompts"
)

func snapshotApps(apps []ClientApp) []prompts.SnapshotApp { return clientapps.SnapshotApps(apps) }
