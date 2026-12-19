// Package memrecall holds pure helper logic for assistant memory-extension recall:
// per-turn cross-channel deduplication and Tier 1 byte stop-loss (TurnRecallLedger
// and TurnDedup), unified project-scope matching and leader fallback
// (EntryProjectMatch and ResolveProject), tiered SNR recall scoring and dual-layer
// quotas (ScoreEntry, SelectRecall), and stale-while-revalidate cache backoff policy.
//
//persona:layer library
package memrecall
