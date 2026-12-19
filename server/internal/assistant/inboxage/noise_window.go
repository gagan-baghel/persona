package inboxage

import "time"

// NoiseReviewWindow is how long a newly triaged folded-noise item stays open
// for the owner to spot-check the Folded tab and rescue false positives before
// the periodic sweep files it automatically (#25965).
const NoiseReviewWindow = 24 * time.Hour

// NoiseCutoff is the activity cutoff for the 24-hour noise review window.
func NoiseCutoff(now time.Time) time.Time { return now.Add(-NoiseReviewWindow) }
