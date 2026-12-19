// Package turnresume recovers foreground owner turns interrupted by a manager
// or node restart. It owns the durable ledger scan, transcript-boundary
// qualification and the one fenced continuation dispatch; the assistant root
// reaches it through Component and it reaches the Service only through Host.
//
//persona:layer application
package turnresume
