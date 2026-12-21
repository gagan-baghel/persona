package db

func CurrentCompatibility(track MigrationTrack) CompatibilityPolicy {
	window := GenerationRange{Min: 4, Max: 4}
	return CompatibilityPolicy{Track: track, Read: window, Write: window}
}
