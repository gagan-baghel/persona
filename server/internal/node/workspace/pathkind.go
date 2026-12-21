package workspace

import "io/fs"

// PathKindOf classifies a stat'd entry for the path links in messages. Only regular files and directories are things
// the file panel opens; a /dev/vda1 block device (or a character device, socket or FIFO) exists but must not be turned
// into a file card labelled with its basename ("vda1"). Callers that lstat a symlink first pass the resolved target's
// mode, as statDetail does.
func PathKindOf(mode fs.FileMode, isDir bool) string {
	switch {
	case isDir:
		return "dir"
	case mode.IsRegular():
		return "file"
	case mode&(fs.ModeDevice|fs.ModeCharDevice|fs.ModeSocket|fs.ModeNamedPipe) != 0:
		return "device"
	default:
		return "other"
	}
}
