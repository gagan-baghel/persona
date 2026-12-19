//go:build !persona_without_engines_extra && !persona_core_only

package node

import (
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/modules/engines-extra/botmuxhost"
	"github.com/nwverse/persona/server/internal/modules/engines-extra/rexhost"
	"github.com/nwverse/persona/server/internal/modules/engines-extra/ternhost"
	"github.com/nwverse/persona/server/internal/node/engineport"
	"github.com/nwverse/persona/server/internal/proto"
)

// The extra terminal engines module (Tern, Rex, Feishu BotMux) on the node.
func init() {
	engineport.Provide("engines-extra",
		engineport.NewDriver(host.Tern, ternhost.Open, ternhost.Probe),
		engineport.NewDriver(host.Rex, rexhost.Open, rexhost.Probe),
	)
	// Go has no covariant return types, so the concrete *botmuxhost.Host is adapted to the strong
	// engineport.BotmuxHost interface at the composition edge.
	engineport.ProvideBotmux("engines-extra", botmuxService{})
}

// botmuxService adapts the moved botmuxhost package to engineport.Botmux. It is the only composition-edge type the
// node core sees for the optional cluster.
type botmuxService struct{}

func (botmuxService) OpenHost(bin string, logf func(string, ...any)) engineport.BotmuxHost {
	return botmuxhost.Open(bin, logf)
}

func (botmuxService) FindBin() string { return botmuxhost.FindBin() }

func (botmuxService) OwnerCandidates() proto.BotmuxOwnerCandidates {
	return botmuxhost.OwnerCandidates()
}

func (botmuxService) OwnerRefusalKind(err error) (string, bool) {
	return botmuxhost.OwnerRefusalKind(err)
}

func (botmuxService) DaemonDown(err error) (string, string, bool) {
	return botmuxhost.DaemonDown(err)
}
