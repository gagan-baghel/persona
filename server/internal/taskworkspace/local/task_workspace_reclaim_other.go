//go:build !linux && !darwin

package local

func workspaceFreeBytes(string) (int64, bool) { return 0, false }
