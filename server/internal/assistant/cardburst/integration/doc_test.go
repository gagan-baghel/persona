// Package integration holds the cardburst tests that import the assistant package. They live here, not in cardburst, so
// building cardburst's own tests does not compile the assistant package a second time: the assistant depends on cardburst,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
