// Package integration holds the relaypriority tests that import the assistant package. They live here, not in
// relaypriority, so building relaypriority's own tests does not compile the assistant package a second time: the
// assistant depends on relaypriority, and Go recompiles everything that depends on a package whose in-package tests
// change it.
//
//persona:layer testkit
package integration
