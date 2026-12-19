// Package capabilitymatrix turns an existing assistant setup snapshot into a stable,
// read-only capability map for clients. It performs no probes, writes, model changes,
// restarts or channel operations; the caller owns all state collection and policy.
//
//persona:layer library
package capabilitymatrix
