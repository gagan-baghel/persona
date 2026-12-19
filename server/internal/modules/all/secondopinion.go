//go:build !persona_without_second_opinion && !persona_core_only

package all

import (
	secondopinion "github.com/nwverse/persona/server/extensions/second-opinion"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "second-opinion", Subcommand: "second-opinion", Summary: "Run the second opinion extension",
		Manifest: secondopinion.Manifest, Locales: secondopinion.Locales, Run: secondopinion.Run, EnabledByDefault: true,
	})
}
