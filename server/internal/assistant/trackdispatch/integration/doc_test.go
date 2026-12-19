// Package integration holds the trackdispatch tests that import the assistant package. They live here, not in trackdispatch, so
// building trackdispatch's own tests does not compile the assistant package a second time: the assistant depends on trackdispatch,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
