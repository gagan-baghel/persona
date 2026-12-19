// Package convwork counts the child work a conversation owns, whatever runtime started it: managed todos, native
// subagents, workflows and child sessions. The adapter decides which wire and todo facts belong to each bucket; this
// package only keeps the totals and their closed set.
//
//persona:layer core
package convwork
