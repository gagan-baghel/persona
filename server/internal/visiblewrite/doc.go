// Package visiblewrite defines Persona's unified human-visible write boundary: closed tool audience and
// content-format classifications, built-in and connector/extension policy resolution, nested JSON field
// extraction, incremental HTML/XML visible-text extraction, and fail-open Layer 1 observation checks.
//
// Core rules stay 100% vendor-neutral and contain no hardcoded IM-vendor handle prefixes; connectors
// supply their own handle prefixes and platform autolinks via manifest metadata.
//
//persona:layer library
package visiblewrite
