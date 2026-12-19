// Command github runs the standard GitHub connector over stdio.
//
//persona:layer application
package main

import (
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/extensions/github/program"
)

func main() { ext.Main(program.New()) }
