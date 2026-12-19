// Package integration holds the integrationcatalog tests that import the assistant package. They live here, not in integrationcatalog, so
// building integrationcatalog's own tests does not compile the assistant package a second time: the assistant depends on integrationcatalog,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
