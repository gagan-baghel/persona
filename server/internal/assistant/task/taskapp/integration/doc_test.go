// Package integration holds the taskapp tests that import the assistant package. They live here, not in taskapp, so
// building taskapp's own tests does not compile the assistant package a second time: the assistant depends on taskapp,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
