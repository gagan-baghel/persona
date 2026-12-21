//go:build !persona_core_only && !persona_without_briefing

package briefingadapt_test

import (
	"github.com/nwverse/persona/server/extensions/briefing"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{Module: "briefing", Subcommand: "briefing", Manifest: briefing.Manifest, Locales: briefing.Locales, Run: briefing.Run, EnabledByDefault: true})
}
