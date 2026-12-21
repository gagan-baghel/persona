// Package onboarding keeps an owner's resumable first-run progress and its idempotent receipts.
// It is off unless assistant.onboarding_state is explicitly true. While off, every operation is a
// no-write answer with the feature marked disabled. While on, the package records only the four
// main-conversation setup steps and their receipts; it never changes readiness, hub setup, or a user preference.
//
//persona:layer application
package onboarding
