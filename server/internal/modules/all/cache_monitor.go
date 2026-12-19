//go:build !persona_without_cache_monitor && !persona_core_only

package all

import (
	cachemonitor "github.com/nwverse/persona/server/extensions/cache-monitor"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "cache-monitor", Subcommand: "cache-monitor", Summary: "Run the cache monitor extension",
		Manifest: cachemonitor.Manifest, Locales: cachemonitor.Locales, Run: cachemonitor.Run,
	})
}
