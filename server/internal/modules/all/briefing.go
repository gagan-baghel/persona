//go:build !persona_without_briefing && !persona_core_only

package all

import (
	"github.com/nwverse/persona/server/extensions/briefing"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "briefing", Subcommand: "briefing", Summary: "Run the daily briefing extension",
		Manifest: briefing.Manifest, Locales: briefing.Locales, Run: briefing.Run, EnabledByDefault: true,
	})
}
