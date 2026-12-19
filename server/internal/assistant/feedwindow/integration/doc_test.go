// Package integration holds the feedwindow tests that import the assistant package. They live here, not in feedwindow, so
// building feedwindow's own tests does not compile the assistant package a second time: the assistant depends on feedwindow,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
