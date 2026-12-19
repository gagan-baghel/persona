package settings

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestDomainRules(t *testing.T) { domainrules.Check(t) }

type aliasProjection struct {
	ModuleAliases
	err error
}

func (projection aliasProjection) ProjectModuleAliases(_ context.Context, view *assistantwire.ModuleSwitchView) error {
	view.Enabled = []string{"cache-monitor"}
	view.Loaded = []string{"weekly-review"}
	return projection.err
}

func TestModuleFeaturesOnlyAdvertiseCompleteLoadedAliases(t *testing.T) {
	changes := NewModuleChanges(nil)
	changes.BindAliases(aliasProjection{})
	if got := changes.Features(t.Context(), []string{"modules"}); !slices.Equal(got, []string{"modules", "module.weekly-review"}) {
		t.Fatalf("enabled but unloaded installation advertised: %v", got)
	}
	changes.BindAliases(aliasProjection{err: errors.New("installation unavailable")})
	if got := changes.Features(t.Context(), []string{"modules"}); !slices.Equal(got, []string{"modules"}) {
		t.Fatalf("partial alias projection advertised: %v", got)
	}
}
