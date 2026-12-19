// Package integration holds the reconcile tests that import the assistant package. They live here, not in reconcile, so
// building reconcile's own tests does not compile the assistant package a second time: the assistant depends on reconcile,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
