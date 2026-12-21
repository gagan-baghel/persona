//go:build !persona_without_imessage && !persona_core_only

package all

import (
	"github.com/nwverse/persona/server/extensions/imessage"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/modapi"
)

// Keep the existing settings target and module.imessage announcement for older nodes.
type messagesMetadata struct{}

func (messagesMetadata) Info() modapi.Info {
	return modapi.Info{
		ID: imessage.ID, API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.imessage",
		Title: "Messages (iMessage)", Categories: []string{"channels"}, Tier: modapi.TierFeatured,
		HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetExtension, ID: imessage.ID},
	}
}

func (messagesMetadata) Register(modapi.Host) error { return nil }

func init() {
	modules = append(modules, messagesMetadata{})
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: imessage.ID, Subcommand: imessage.ID, Summary: "Run the read-only Messages connector",
		Manifest: imessage.Manifest, Run: imessage.Run,
	})
}
