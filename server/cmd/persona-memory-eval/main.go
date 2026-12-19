// Command persona-memory-eval reads a local memory replay bundle from standard
// input and writes a deterministic quality report. Both memorylab gates are off
// by default; a disabled run prints "disabled" without reading standard input.
//
//persona:layer application
package main

import (
	"os"

	"github.com/nwverse/persona/server/internal/assistant/memorylab"
)

func main() {
	os.Exit(memorylab.RunEval(os.Stdin, os.Stdout, os.Stderr, os.Getenv))
}
