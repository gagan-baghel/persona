// Package integration holds the settings tests that import the assistant package. They live here, not in settings, so
// building settings's own tests does not compile the assistant package a second time: the assistant depends on settings,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
