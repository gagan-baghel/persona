//go:build !persona_without_github && !persona_core_only

package all

import (
	gh "github.com/nwverse/persona/server/extensions/github"
	"github.com/nwverse/persona/server/extensions/github/program"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/modapi"
)

// Preserve the existing settings target, live switch and feature announcement.
type githubMetadata struct{}

func (githubMetadata) Info() modapi.Info {
	return modapi.Info{
		ID: "github", API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module.github",
		Title: "GitHub", Categories: []string{"data"}, Tier: modapi.TierFeatured, HotReload: true,
		HostTarget: &modapi.HostTarget{Kind: modapi.HostTargetConnector, ID: "github"},
	}
}

func (githubMetadata) Register(modapi.Host) error { return nil }

func init() {
	modules = append(modules, githubMetadata{})
	builtinext.RegisterStandard(builtinext.StandardExtension{
		Module: "github", Subcommand: "github", Summary: "Run the GitHub connector",
		Manifest: gh.Manifest, Run: program.Run, EnabledByDefault: true,
	})
}
