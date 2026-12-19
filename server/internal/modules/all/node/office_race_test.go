//go:build race

package node_test

func init() { officeBuildFlags = append(officeBuildFlags, "-race") }
