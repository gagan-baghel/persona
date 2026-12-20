//go:build !linux

package workspace

func FileReadIsSysfs(FileReadHandle) (bool, error) { return false, nil }
