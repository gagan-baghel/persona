package models

import "time"

// The models component's test hooks (#23574): what only the root's integration tests take of its state, which they
// seed and read through the Service. Each goes when the last test that uses it moves into the component.

// ModelsConfigState is the model configuration's state (models.go).
func (c *Component) ModelsConfigState() *modelsState { return &c.models }

// HealthState is the launchers' health (launcher_health.go).
func (c *Component) HealthState() *healthBook { return &c.health }

// PurposeHealthState is the API purposes' circuit breaker (purpose_circuit.go).
func (c *Component) PurposeHealthState() *PurposeHealthBook { return &c.purposeHealth }

// ModelPickState is the conversations' model picks (model_pick.go).
func (c *Component) ModelPickState() *ModelPickBook { return &c.modelPicks }

// ExecChannelState is the execution channels' catalog (execution_channels.go).
func (c *Component) ExecChannelState() *execChannelBook { return &c.execChannels }

// AllowAllDiscovered lets a fake hub's synthetic launchers start everywhere (execution_discovered.go).
func (c *Component) AllowAllDiscovered(on bool) { c.discoveredAllowAll = on }

// DiscoveredAllowsAll says whether allowAllDiscovered is on.
func (c *Component) DiscoveredAllowsAll() bool { return c.discoveredAllowAll }

// LauncherRecoveryWaits are a missing launcher's rediscovery waits (launcher_mainchat.go): the poll and the second,
// which the root's TestMain shortens and its productionWait gives back.
func LauncherRecoveryWaits() (poll, second *time.Duration) {
	return &launcherRecoveryPoll, &launcherRecoverySecond
}
