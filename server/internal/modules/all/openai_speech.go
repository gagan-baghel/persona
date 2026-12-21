//go:build !persona_without_openai_speech && !persona_core_only

package all

import (
	openaispeech "github.com/nwverse/persona/server/extensions/openai-speech"
	"github.com/nwverse/persona/server/internal/builtinext"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: openaispeech.ExtensionID, Subcommand: openaispeech.ExtensionID, Summary: "Run the OpenAI-compatible speech extension",
		Manifest: openaispeech.Manifest, Locales: openaispeech.Locales, Run: openaispeech.Run,
	})
}
