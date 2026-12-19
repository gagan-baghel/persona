package db

// MigrationSteps returns fresh definitions in generation order. Adding a step here
// does not activate it or change the release's supported generation range.
func MigrationSteps(track MigrationTrack) []ControlledMigration {
	switch track {
	case HubMigrationTrack():
		return []ControlledMigration{
			RetireWebBundleReviews(),
		}
	default:
		return nil
	}
}
