#!/usr/bin/env python3
"""Permission bits in tests, as this system keeps them (#32939).

A test that checks a mode (0600 for a secret, 0700 for a private folder, the umask a command inherits) compares with
what this module says the system reports, not with the POSIX value written out. On macOS and Linux that is the mode
itself, so the check is exactly what it was. Windows keeps one bit of it: Python there turns the owner-write bit
(0o200) into the read-only attribute and drops the rest, for os.chmod and os.open's mode alike, and os.stat reports
0o666 or 0o444 for a file, with 0o111 added for a folder or a file Windows runs (.exe, .bat, .cmd, .com). os.umask keeps
the owner's read and write bits (0o600) and drops the others. So on Windows a check still tells a read-only file from a
writable one, which is all a mode decides there; who may open the file is its access list.

POSIX_FILE_MODE is the rule of Go's osproc.PosixFileMode (#32500): whether a file here carries real permission bits. A
check that has no Windows meaning at all (no group or other write) runs only where it holds.

    import file_modes
    file_modes.assert_mode(self, path, 0o600)                     # a file or folder made 0600, as os.stat reports it
    self.assertEqual(fstat_modes, [file_modes.reported(0o600)])   # bits read from an open file
    self.assertEqual(inherited, file_modes.umask(0o022))          # a umask set, then read back
"""
import os
from pathlib import Path
import stat

POSIX_FILE_MODE = os.name != "nt"
# The extensions Windows runs: Python's os.stat adds the execute bits for them, as it does for every folder.
WINDOWS_PROGRAMS = (".exe", ".bat", ".cmd", ".com")


def reported(mode, directory=False, program=False):
    """The permission bits os.stat reports here for a file made or chmodded with `mode` (a folder if `directory`, a
    file named like a Windows program if `program`)."""
    if POSIX_FILE_MODE:
        return mode
    bits = 0o666 if mode & stat.S_IWUSR else 0o444
    return bits | 0o111 if directory or program else bits


def umask(mask):
    """What os.umask reads back here after os.umask(`mask`)."""
    return mask if POSIX_FILE_MODE else mask & 0o600


def assert_mode(test, path, mode, msg=None):
    """Check that `path` (followed if it is a symlink) has permission bits `mode`, as this system reports them."""
    info = os.stat(path)
    actual = stat.S_IMODE(info.st_mode)
    want = reported(mode, stat.S_ISDIR(info.st_mode), Path(path).suffix.lower() in WINDOWS_PROGRAMS)
    test.assertEqual(actual, want, msg or "%s: mode %04o, want %04o (%04o as this system reports it)"
                     % (path, actual, mode, want))
