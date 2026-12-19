// Package integration holds the projection tests that import the assistant package. They live here, not in projection, so
// building projection's own tests does not compile the assistant package a second time: the assistant depends on projection,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
