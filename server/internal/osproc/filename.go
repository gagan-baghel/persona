package osproc

import (
	"errors"
	"runtime"
	"syscall"
	"unicode/utf16"
)

// maxWindowsName is the longest name (one path element) NTFS takes, in UTF-16 code units.
const maxWindowsName = 255

// Windows' codes for a name it refuses (winerror.h). syscall does not name them on every platform, and off Windows the
// same numbers mean something else.
const (
	errorInvalidName        syscall.Errno = 123 // ERROR_INVALID_NAME
	errorFilenameExcedRange syscall.Errno = 206 // ERROR_FILENAME_EXCED_RANGE
)

// NameTooLong says err, from a stat or an open of a path whose last element is name, means that name is longer than
// the file system takes, so that a caller can shorten it: ENAMETOOLONG on Linux and macOS. Windows never returns that:
// NTFS refuses a name over 255 UTF-16 units with ERROR_INVALID_NAME, its code for a name with a character it does not
// allow too, and some paths report ERROR_FILENAME_EXCED_RANGE. There either counts only when name is over that length,
// so a short name refused for its characters is not taken for a long one (#33052).
func NameTooLong(err error, name string) bool {
	return nameTooLongOn(runtime.GOOS == "windows", err, name)
}

func nameTooLongOn(windows bool, err error, name string) bool {
	if errors.Is(err, syscall.ENAMETOOLONG) {
		return true
	}
	var errno syscall.Errno
	if !windows || !errors.As(err, &errno) || errno != errorInvalidName && errno != errorFilenameExcedRange {
		return false
	}
	units := 0
	for _, r := range name {
		units += utf16.RuneLen(r)
	}
	return units > maxWindowsName
}
