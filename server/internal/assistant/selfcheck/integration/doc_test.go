// Package integration holds the selfcheck tests that import the assistant package. They live here, not in selfcheck, so
// building selfcheck's own tests does not compile the assistant package a second time: the assistant depends on selfcheck,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
