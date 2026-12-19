// Package platform is the toy's base.
package platform

// Base is what every component gets.
type Base interface {
	Lang() string
	Logf(format string, args ...any)
}
