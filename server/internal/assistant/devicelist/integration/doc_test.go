// Package integration holds the devicelist tests that import the assistant package. They live here, not in devicelist, so
// building devicelist's own tests does not compile the assistant package a second time: the assistant depends on devicelist,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
