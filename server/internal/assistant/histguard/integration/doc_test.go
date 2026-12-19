// Package integration holds the histguard tests that import the assistant package. They live here, not in histguard, so
// building histguard's own tests does not compile the assistant package a second time: the assistant depends on histguard,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
