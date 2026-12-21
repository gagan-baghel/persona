// Package attentiondecay records opt-in notification outcomes for the Assistant.
// It owns no delivery policy, timers or routes. A caller supplies observed outcomes
// and a store; it must report each presentation and terminal outcome at most once.
//
//persona:layer application
package attentiondecay
