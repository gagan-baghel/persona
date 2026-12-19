// Package wire holds the pure data contracts of the recording echo filter. It is
// a contract package (listed in server/internal/archguard/testdata/contracts.txt):
// exported shapes only, no logic and no non-standard-library dependency, so the
// hub module can map its own recording wire types to and from these values.
//
// The echo rule itself lives in the parent echo package, which aliases these
// types under their short names.
//
//persona:layer contract
package wire

// Span is a stretch Persona spoke in, seconds on the recording's clock, with
// what it said (the upload's spoken). Text is empty for a span saved before
// #5905: such a span keeps the old time-only rule.
type Span struct {
	Start float64
	End   float64
	Text  string
}

// Timeline is the speaking spans the phone reports on the audio socket and in an
// upload's timeline.
type Timeline struct {
	Speaking []Span
}
