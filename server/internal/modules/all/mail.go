//go:build !persona_without_mail && !persona_core_only

package all

import (
	standard "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/modapi"
)

// Preserve the existing settings target, reload policy and feature announcement.
type mailMetadata struct{}

func (mailMetadata) Info() modapi.Info {
	return modapi.Info{
		ID: "mail", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.mail",
		Title: "Mail", Categories: []string{"data"}, Tier: modapi.TierFeatured, HotReload: false,
		HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetService, ID: "mail"},
	}
}

func (mailMetadata) Register(modapi.Host) error { return nil }

func init() {
	modules = append(modules, mailMetadata{})
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "mail", Subcommand: "mail", Summary: "Run the Mail connector",
		Manifest: standard.Manifest, Run: program.Run, EnabledByDefault: true,
	})
}
