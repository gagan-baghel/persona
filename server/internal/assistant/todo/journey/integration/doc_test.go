// Package integration holds the journey tests that import the assistant package. They live here, not in journey, so
// building journey's own tests does not compile the assistant package a second time: the assistant depends on journey,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
