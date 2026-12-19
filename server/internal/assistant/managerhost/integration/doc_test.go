// Package integration holds the managerhost tests that import the assistant package. They live here, not in managerhost, so
// building managerhost's own tests does not compile the assistant package a second time: the assistant depends on managerhost,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
