// Package integration holds the placement tests that import the assistant package. They live here, not in placement, so
// building placement's own tests does not compile the assistant package a second time: the assistant depends on placement,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
