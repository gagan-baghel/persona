// Package transcriptindex persists Antigravity incremental transcript
// checkpoints under the node's user-private transcript-index cache folder. It
// wraps the shared diskindex envelope, checksum, atomic-write and LRU store and
// validates checkpoints against the source file's inode, size, time metadata
// and sampled anchor bytes.
//
//persona:layer library
package transcriptindex
