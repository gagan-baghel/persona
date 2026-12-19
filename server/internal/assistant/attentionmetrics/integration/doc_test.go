// Package integration holds the attentionmetrics tests that import the assistant package. They live here, not in attentionmetrics, so
// building attentionmetrics's own tests does not compile the assistant package a second time: the assistant depends on attentionmetrics,
// and Go recompiles everything that depends on a package whose in-package tests change it.
//
//persona:layer testkit
package integration
