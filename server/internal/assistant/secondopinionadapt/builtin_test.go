//go:build !persona_core_only && !persona_without_second_opinion

package secondopinionadapt_test

import (
	secondopinion "github.com/nwverse/persona/server/extensions/second-opinion"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{Module: reviewID, Subcommand: reviewID, Manifest: secondopinion.Manifest, Locales: secondopinion.Locales, Run: secondopinion.Run, EnabledByDefault: true})
}
