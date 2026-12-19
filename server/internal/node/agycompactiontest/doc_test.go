// Package agycompactiontest holds black-box integration tests verifying that
// Antigravity compaction turns persist .persona-turn-completion and start fresh
// continuation turns instead of deadlocking subsequent user messages in
// .persona-steered-inputs.
//
//persona:layer testkit
package agycompactiontest
