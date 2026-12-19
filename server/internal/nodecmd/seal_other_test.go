//go:build !linux

package nodecmd

func runNodeCmdTestChild() (int, bool) { return 0, false }
