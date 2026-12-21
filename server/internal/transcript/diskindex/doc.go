// Package diskindex is the node's persistent, bounded, integrity-checked store for
// transcript scan indexes, cold prefix scan projections, item locators and
// externalized oversized output blobs.
//
// Every record is written atomically (temp file, close, rename), carries a
// versioned envelope and a SHA-256 checksum over the whole envelope, and is
// rejected (and removed) when it is corrupt or fails its caller's validation.
// The store keeps its disk footprint under an LRU byte cap. Blobs are
// content-addressed by SHA-256 and a BlobRef carries the byte range to read, so
// consumers resolve them with one bounded ReadAt.
//
//persona:layer library
package diskindex
