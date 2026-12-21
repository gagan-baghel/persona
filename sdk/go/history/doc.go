// Package history defines the records shared by archive sources, import drivers
// and the host. An import checkpoint describes progress. Only the host can
// approve a read, apply retention rules or commit messages to an archive.
//
//persona:layer contract
package history
