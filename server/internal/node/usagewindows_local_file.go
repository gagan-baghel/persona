package node

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/usagequota"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	localUsageFileMaxBytes   = 64 << 10
	localUsageFileMaxSources = 32
	localUsageFileMaxEntries = 128
	localUsageFileMaxWindows = 32
	localUsageFileMaxMinutes = 10 * 365 * 24 * 60
	localUsageFileScanBudget = 2 * time.Second
)

// localUsageSlug validates the registered file name during the POSIX directory scan; the same
// pattern is enforced on the parsed provider by usagequota.
var localUsageSlug = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (n *Node) collectLocalUsageFiles(ctx context.Context, now time.Time) map[string]proto.UsageNodeAccount {
	scan := &n.usageWin.localFileScan
	if n.dir == "" || ctx.Err() != nil || !scan.TryLock() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, localUsageFileScanBudget)
	defer cancel()
	found := make(chan map[string]proto.UsageNodeAccount, 1)
	go func() {
		samples := readLocalUsageFiles(ctx, n.dir, now)
		scan.Unlock()
		found <- samples
	}()
	select {
	case samples := <-found:
		if ctx.Err() == nil {
			return samples
		}
	case <-ctx.Done():
	}
	return nil
}

// Keep the newest registrations if files are rotated faster than old samples expire.
func boundLocalUsageFiles(accounts map[string]proto.UsageNodeAccount) {
	usagequota.BoundLocalUsageFiles(accounts)
}

func localUsageFileKey(name string) string {
	return usagequota.LocalFileKey(name)
}

// Only the usage values in this file format can reach the node account. Source identity, labels, and freshness
// metadata are owned by Persona.
func parseLocalUsageFile(data []byte, now time.Time) (proto.UsageAccount, bool) {
	return usagequota.ParseLocalUsageFile(data, now)
}

func validLocalUsageText(s string) bool {
	return usagequota.ValidLocalUsageText(s)
}
