//go:build !persona_without_volc && !persona_core_only

package all

import (
	"github.com/nwverse/persona/server/extensions/volc"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/modapi"
)

type volcMetadata struct{}

func (volcMetadata) Info() modapi.Info {
	return modapi.Info{
		ID: volc.ExtensionID, API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.volc",
		Title: "Volcengine speech", Categories: []string{"voice_media"}, Tier: modapi.TierAdvanced,
		HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetExtension, ID: volc.ExtensionID},
	}
}

func (volcMetadata) Register(modapi.Host) error { return nil }

func init() {
	modules = append(modules, volcMetadata{})
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: volc.ExtensionID, Subcommand: volc.ExtensionID, Summary: "Run the Volcengine speech extension",
		Manifest: volc.Manifest, Locales: volc.Locales, Run: volc.Run,
	})
}
