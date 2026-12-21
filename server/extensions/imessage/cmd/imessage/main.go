// Command imessage serves the read-only Messages connector on the Manager.
//
//persona:layer application
package main

import (
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/extensions/imessage"
)

func main() { ext.Main(imessage.ManagerProgram()) }
