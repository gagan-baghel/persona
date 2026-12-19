// Package integration holds the inboxautoagent tests that import the assistant package. They live here, not in inboxautoagent, so
// building inboxautoagent's own tests does not compile the assistant package a second time: the assistant depends on inboxautoagent,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
