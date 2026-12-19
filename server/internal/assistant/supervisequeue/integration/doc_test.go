// Package integration holds the supervisequeue tests that import the assistant package. They live here, not in supervisequeue, so
// building supervisequeue's own tests does not compile the assistant package a second time: the assistant depends on supervisequeue,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
