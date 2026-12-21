// Package integration holds the inboxreconcile tests that import the assistant package. They live here, not in
// inboxreconcile, so building inboxreconcile's own tests does not compile the assistant package a second time: the
// assistant depends on inboxreconcile, and Go rebuilds everything that depends on a package whose in-package tests
// change it.
//
//persona:layer testkit
package integration
