package agentprefs

// The Agents display settings' test hooks (#7891): what the root's tests take of the component, because those tests
// still run the settings through the whole Service (its routes, its store, the fleet rig's pushes and lists) and seed
// the store under the settings' keys. Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code and tests keep the unexported
// names; a hook production code could name by accident can never be deleted.

// The settings keys the root's tests seed or read in a store.
const (
	AgentsShowBotmuxKeyForTest      = agentsShowBotmuxKey
	AgentsUseHerdrTabNameKeyForTest = agentsUseHerdrTabNameKey
	AgentsSortByActivityKeyForTest  = agentsSortByActivityKey
	AgentsGroupingKeyForTest        = agentsGroupingKey
	AgentsSortKeyForTest            = agentsSortKey
	AgentsRowStyleKeyForTest        = agentsRowStyleKey
)

// HideAgentIntroStateForTest is the state of the quiet mode's cache: 0 before anything set or read it, 1 off, 2 on.
func (c *Component) HideAgentIntroStateForTest() uint64 { return c.hideAgentIntro.Load() & 3 }

// SetHideAgentIntroForTest sets the quiet mode's cache to on, as a read or a change of the setting does.
func (c *Component) SetHideAgentIntroForTest(on bool) { c.setHideAgentIntroducedUnreadCached(on) }
