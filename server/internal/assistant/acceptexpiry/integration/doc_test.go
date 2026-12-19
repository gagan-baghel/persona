// Package integration holds the acceptexpiry tests that import the assistant package. They live here, not in
// acceptexpiry, so building acceptexpiry's own tests does not compile the assistant package a second time: the
// assistant depends on acceptexpiry, and Go recompiles everything that depends on a package whose in-package tests
// change it.
//
//persona:layer testkit
package integration
