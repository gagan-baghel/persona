// Package history reads same-chat KB archive history with receipt identity,
// attributes Persona sends by MessageRef provenance ID, merges unarchived
// delivered Persona sends without duplication, and performs ID-first
// anti-self-pollution matching for fallback owner style extraction.
//
//persona:layer library
package history
