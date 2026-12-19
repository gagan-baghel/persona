// Package integration holds the inboxview tests that import the assistant package. They live here, not in inboxview, so
// building inboxview's own tests does not compile the assistant package a second time: the assistant depends on
// inboxview, and Go rebuilds everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
