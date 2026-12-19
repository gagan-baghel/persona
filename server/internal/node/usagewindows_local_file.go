package node

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/usagequota"
	"github.com/nwverse/persona/server/internal/agentexec/usagequota/orchestrator"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// Local registered-source file scanning moved to
// agentexec/usagequota/orchestrator (including the POSIX ownership/mode walk).
// These constants/seams keep the historical root names for the white-box
// tests and the collector.

const (
	localUsageFileMaxBytes   = orchestrator.LocalFileMaxBytes
	localUsageFileMaxSources = orchestrator.LocalFileMaxSources
	localUsageFileMaxEntries = orchestrator.LocalFileMaxEntries
	localUsageFileMaxWindows = orchestrator.LocalFileMaxWindows
	localUsageFileMaxMinutes = orchestrator.LocalFileMaxMinutes
	localUsageFileScanBudget = orchestrator.LocalFileScanBudget
)

// localUsageSlug validates the registered file name during the POSIX scan.
var localUsageSlug = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Keep the leaf slug wired to the same pattern source.
var _ = orchestrator.LocalSlug

func boundLocalUsageFiles(accounts map[string]proto.UsageNodeAccount) {
	orchestrator.BoundLocalUsageFiles(accounts)
}

func localUsageFileKey(name string) string { return orchestrator.LocalFileKey(name) }

// Only the usage values in this file format can reach the node account.
func parseLocalUsageFile(data []byte, now time.Time) (proto.UsageAccount, bool) {
	return orchestrator.ParseLocalUsageFile(data, now)
}

func validLocalUsageText(s string) bool { return usagequota.ValidLocalUsageText(s) }

// readLocalUsageFiles is the root white-box entry for the POSIX scan; the
// implementation lives in the orchestrator leaf (with the build-tagged files).
func readLocalUsageFiles(ctx context.Context, stateDir string, now time.Time) map[string]proto.UsageNodeAccount {
	return orchestrator.ReadLocalUsageFiles(ctx, stateDir, now)
}
