// Package mcpcatalog holds pure runtime-discovery and startup-catalog decisions
// for the node: Claude Code config-directory and session indexes, startup tool
// list diffs, and the bounded recovery state for a zero-Persona-MCP start.
//
// The Claude discovery helpers formerly lived in the sibling claudediscovery
// package. They are consolidated here so recreating this package for the MCP
// fallback does not increase the node's direct-child package count.
//
//persona:layer library
package mcpcatalog
