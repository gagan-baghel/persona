// Command outbound-style runs the message-surface outbound reference
// extension over the Persona extension protocol.
//
//persona:layer application
package main

import (
	"github.com/nwverse/persona/sdk/go/ext"
	outboundstyle "github.com/nwverse/persona/server/extensions/outbound-style"
)

func main() { ext.Main(outboundstyle.Program()) }
