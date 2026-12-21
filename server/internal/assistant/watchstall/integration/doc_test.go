// Package integration holds the watchstall black-box tests that import the assistant package. They
// live here, not in watchstall, so building watchstall's own tests does not compile the assistant
// package a second time: the assistant depends on watchstall, and Go recompiles everything that
// depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
