package workouts

import "context"

// The workout uploads' test hooks (#7891): what only the root's tests take of the component, because those tests still
// run an upload through the whole Service (the schedule on the database, the Health module, the scheduler's runs).
// Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code keeps its unexported names; a
// hook production code could name by accident can never be deleted.

// AcceptForTest is an upload of v after the route's checks: the report task and its receipt, written as the route
// writes them.
func (c *Component) AcceptForTest(ctx context.Context, v WorkoutReport) error {
	return c.acceptWorkout(ctx, v)
}
