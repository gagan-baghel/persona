// Package integration holds the autonomy tests that import the assistant package. They live here, not in autonomy, so
// building autonomy's own tests does not compile the assistant package a second time: the assistant depends on autonomy,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
