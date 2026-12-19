//go:build !persona_without_weekly_review && !persona_core_only

package all

import (
	weeklyreview "github.com/nwverse/persona/server/extensions/weekly-review"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "weekly-review", Subcommand: "weekly-review", Summary: "Run the weekly review extension",
		Manifest: weeklyreview.Manifest, Locales: weeklyreview.Locales, Run: weeklyreview.Run,
	})
}
