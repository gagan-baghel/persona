//go:build !persona_without_health && !persona_core_only

package all

import (
	"github.com/nwverse/persona/server/internal/healthhost"
	"github.com/nwverse/persona/server/internal/modules/health"
	"github.com/nwverse/persona/server/internal/sysmon"
)

// The Health module: its layer, which the assistant reaches through internal/healthhost, reading the machine's free
// space for its offline exercise library.
func init() {
	modules = append(modules, health.Module{})
	healthhost.Provide(health.Module{}.Info().ID, func(h healthhost.Host) healthhost.Layer { return health.New(h, sysmon.AvailableBytes) })
}
