//go:build !windows

package claudeplugin

import "os"

// Elsewhere rename(2) replaces a file under its readers, who keep the one they opened (replace_windows.go does the
// same on Windows): plain calls do, and a file is never busy.

func readShared(path string) ([]byte, error) { return os.ReadFile(path) }

func replaceFile(from, to string) error { return os.Rename(from, to) }

func busy(error) bool { return false }
