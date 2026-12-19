package weeklyreview

import "golang.org/x/sys/windows"

// Compile-time check that wsaeaddrinuse matches Winsock's WSAEADDRINUSE.
const (
	_ uint = uint(windows.WSAEADDRINUSE - wsaeaddrinuse)
	_ uint = uint(wsaeaddrinuse - windows.WSAEADDRINUSE)
)
