// Package prfacts holds pure pull-request observation helpers for internal/assistant:
// dating a merge against prior saved facts, checking the post-close final-look window,
// counting unique merged PRs in a time window, and reading GitHub PR review and check facts
// through a caller-supplied JSON getter.
//
//persona:layer library
package prfacts
