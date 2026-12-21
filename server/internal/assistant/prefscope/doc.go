// Package prefscope explains whether a preference follows its account or one device. It serves people who use Persona
// on more than one client: every answer names the effective value, its source and the reason, while a separate drift
// report lists differing account and device snapshots without repairing them.
//
// The package is a pure library over caller-supplied immutable snapshots. It owns no store, clock, goroutine or device
// call, and its optional HTTP route helper accepts snapshots rather than writing them. The assistant.pref_scope switch
// is false by default; disabled resolution ignores account state and preserves the existing device-first value and
// default fallback. Routes binds no endpoint while the switch is off.
//
//persona:layer library
package prefscope
