//go:build !persona_without_web_publishing && !persona_core_only

package all

import (
	webpublishing "github.com/nwverse/persona/server/extensions/web-publishing"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "web-publishing", Subcommand: "web-publishing", Summary: "Run the web publishing extension",
		Manifest: webpublishing.Manifest, Locales: webpublishing.Locales, Run: webpublishing.Run, EnabledByDefault: true,
	})
}
