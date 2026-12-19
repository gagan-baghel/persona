// Package integration holds the modruntime tests that import the assistant package. They live here, not in modruntime, so
// building modruntime's own tests does not compile the assistant package a second time: the assistant depends on modruntime,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
