// Package scheduledrun owns the scheduled turn watch loop and the pure retry, transcript and durable-CAS decisions
// around it. The assistant root supplies node and schedule effects through small interfaces; this package keeps those
// decisions and their regression tests out of the root package.
//
//persona:layer library
package scheduledrun
