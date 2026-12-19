// Package integration holds the admissionline tests that import the assistant package. They live here, not in admissionline, so
// building admissionline's own tests does not compile the assistant package a second time: the assistant depends on admissionline,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
