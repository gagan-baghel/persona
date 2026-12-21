package db

// CurrentCompatibility declares the generations supported by this build, independently of its upgrade registry.
func CurrentCompatibility(track MigrationTrack) CompatibilityPolicy {
	baseline := GenerationRange{BaselineGeneration, BaselineGeneration}
	if track == HubMigrationTrack() {
		baseline.Max = 2
	}
	return CompatibilityPolicy{Track: track, Read: baseline, Write: baseline}
}
