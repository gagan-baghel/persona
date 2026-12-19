// Package integration holds the inboxcontext tests that import the assistant package. They live here, not in inboxcontext, so
// building inboxcontext's own tests does not compile the assistant package a second time: the assistant depends on inboxcontext,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
