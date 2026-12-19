//go:build !linux && !darwin

package backup

func usableBackupSpace(string, int64) bool { return false }
