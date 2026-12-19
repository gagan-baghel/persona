// Package integration holds the visual tests that import the assistant package. They live here, not in visual, so
// building visual's own tests does not compile the assistant package a second time: the assistant depends on visual,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
