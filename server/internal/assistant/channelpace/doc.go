// Package channelpace coordinates tiered HTTP 429 pacing, shared channel/pool
// cooldowns, and half-open single-probe recovery across concurrent workers.
//
//persona:layer application
package channelpace
