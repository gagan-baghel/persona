// Package setuproutes connects the optional first-run and preference helpers to the assistant's production HTTP mux.
// It owns only adapters: feature flags stay in the four feature packages, and the hub continues to relay their shared
// wire routes without importing the manager.
//
//persona:layer application
package setuproutes
