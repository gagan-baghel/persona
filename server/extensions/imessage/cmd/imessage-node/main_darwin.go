//go:build !persona_core_only && !persona_without_imessage

// Command imessage-node serves the Messages reader on the selected Mac.
//
//persona:layer application
package main

import (
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/extensions/imessage"
)

func main() { ext.Main(imessage.NodeProgram()) }
