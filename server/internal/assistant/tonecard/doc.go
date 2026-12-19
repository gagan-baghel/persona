// Package tonecard resolves which tone card speaks at a place: the bindings that put cards at surfaces, audiences,
// channels, settings, conversations and contacts, the conflicts among them, and the social setting of an outward
// message, derived without a model.
//
// The setting's thresholds: a group of at most 10 members (the owner included) can be familiar; a chat known to stay
// inside the owner's organisation is familiar when the owner wrote in it on at least 3 of the last 30 days. Dropping or
// not knowing any one signal never makes the setting more casual than any known value of it would (DeriveSetting): an
// unknown reach is as formal as an external one.
//
//persona:layer core
package tonecard
