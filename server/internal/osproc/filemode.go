package osproc

import "runtime"

// PosixFileMode says whether a file's FileInfo here carries its owner and its real permission bits, so that a check
// that a file is the user's alone (mode 0600, nothing for group or others, OwnedByMe) means something. It is false on
// Windows: Go makes the bits up from the read-only attribute (0666 or 0444 for a file, 0777 for a folder) and the
// FileInfo has no owner, so such a check refuses every file there (#32500). Who may open a file on Windows is the
// access list it inherits: the user's profile and %LOCALAPPDATA%, where Persona keeps its files and its temporary
// folders, admit only this user, SYSTEM and the Administrators, as a 0700 home does on Unix. Checks skip the bits and
// the owner when this is false; the files Persona makes still ask for 0600.
const PosixFileMode = runtime.GOOS != "windows"
