// Package readonlywire defines the inspection result shared by permission and dispatch checks.
//
//persona:layer contract
package readonlywire

// Verdict contains no command arguments or paths. Code selects a localized
// explanation and Subject names the rejected tool or bare command.
type Verdict struct {
	Allowed       bool
	Code, Subject string
}
