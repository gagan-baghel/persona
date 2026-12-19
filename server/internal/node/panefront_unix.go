//go:build !windows

package node

// windowsHerdrFront is false off Windows: herdr names the pane's foreground process group there, and Run Agent Here
// reads that with the shared shellProgram, as before. A var for tests, which set it to put Windows' reading in place.
var windowsHerdrFront = false
