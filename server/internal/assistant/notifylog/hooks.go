package notifylog

// The notifications log's test hooks: what only the root's integration tests take of the component, because those
// tests still run it through the whole Service (the notify_user tool, the fleet, the hub's delivery report). Each goes
// when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code keeps its unexported names; a hook production code could name by accident can
// never be deleted.

// LogSettingKey is the setting the log is kept in, which a root test's store holds its writes on.
const LogSettingKey = notificationsKey

// UnloadLocked forgets what the log read, as a restart of the manager does: the next read loads it again from the
// store. The Service's lock is held.
func (c *Component) UnloadLocked() {
	c.loaded, *c.items, c.ackedRuns, c.reopenedRuns = false, nil, nil, nil
}
