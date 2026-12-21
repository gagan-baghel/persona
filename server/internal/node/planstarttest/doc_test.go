// Package planstarttest holds black-box regression tests for Claude Code plan-mode
// starts: ensuring managed launcher credentials are never inlined into process argv
// or resume commands, non-plugin Claude keeps its --settings hook path, and writable
// plan-mode starts neither touch user projects nor block backend task workspace cleanup.
//
//persona:layer testkit
package planstarttest
