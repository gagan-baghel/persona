//go:build !linux

package node

var procOpenFiles func(pid int) []string

func procHasOpenFile(int, string) bool { return false }
