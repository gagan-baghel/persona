// Command mail runs the standard Mail connector over stdio.
//
//persona:layer application
package main

import (
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/extensions/mail/program"
)

func main() { ext.Main(program.New()) }
