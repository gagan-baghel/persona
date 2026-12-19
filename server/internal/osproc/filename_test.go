package osproc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Each OS's "too long": ENAMETOOLONG anywhere; on Windows its name errors only for a name over 255 UTF-16 units.
func TestNameTooLongOn(t *testing.T) {
	long := strings.Repeat("长", 252) + ".pdf" // 256 UTF-16 units
	fits := strings.Repeat("长", 251) + ".pdf" // 255
	emoji := strings.Repeat("😀", 128)         // 128 characters, 256 units
	wrap := func(err error) error { return &fs.PathError{Op: "lstat", Path: `C:\x\` + long, Err: err} }
	for _, c := range []struct {
		name    string
		windows bool
		err     error
		file    string
		want    bool
	}{
		{"ENAMETOOLONG", false, wrap(syscall.ENAMETOOLONG), "x", true},
		{"ENAMETOOLONG on Windows", true, syscall.ENAMETOOLONG, "x", true},
		{"invalid name, long", true, wrap(errorInvalidName), long, true},
		{"name out of range, long", true, wrap(errorFilenameExcedRange), long, true},
		{"surrogate pairs count twice", true, wrap(errorInvalidName), emoji, true},
		{"at the limit", true, wrap(errorInvalidName), fits, false},
		{"a refused character", true, wrap(errorInvalidName), "a*b.txt", false},
		{"a long name refused for something else", true, wrap(syscall.Errno(5)), long, false},
		{"Windows' number off Windows", false, wrap(errorInvalidName), long, false},
		{"not found", true, wrap(fs.ErrNotExist), long, false},
		{"no error", true, nil, long, false},
		{"another error", true, errors.New("disk full"), long, false},
	} {
		if got := nameTooLongOn(c.windows, c.err, c.file); got != c.want {
			t.Errorf("%s: nameTooLongOn(%v, %v, %d bytes) = %v, want %v", c.name, c.windows, c.err, len(c.file), got, c.want)
		}
	}
}

// What this file system answers: a 300-character name is too long everywhere, a short one with a character Windows
// refuses (or that is only missing elsewhere) is not.
func TestNameTooLongHere(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("长", 300) + ".pdf"
	if _, err := os.Lstat(filepath.Join(dir, long)); !NameTooLong(err, long) {
		t.Errorf("a %d-byte name: %v is not too long", len(long), err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "a*b.txt")); NameTooLong(err, "a*b.txt") {
		t.Errorf("a short name: %v is too long", err)
	}
}
