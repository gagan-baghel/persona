// Package integration holds the inboxread tests that import the assistant package. They live here, not in inboxread, so
// building inboxread's own tests does not compile the assistant package a second time: the assistant depends on
// inboxread, and Go rebuilds everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
