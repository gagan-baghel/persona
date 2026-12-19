//go:build !persona_without_knowledge_history && !persona_without_knowledge_ui && !persona_core_only

package all

import (
	"github.com/nwverse/persona/server/extensions/knowledge-history"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
	"github.com/nwverse/persona/server/internal/knowledgeuihost/historyadapt"
)

func init() {
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "knowledge-history", Subcommand: "knowledge-history", Summary: "Run the chat history importer",
		Manifest: kbhistory.Manifest, Locales: kbhistory.Locales, Run: kbhistory.Run, EnabledByDefault: true,
	})
	knowledgeuihost.Provide(knowledgeuihost.ModuleID, historyadapt.New, kbhistory.Tools()...)
}
