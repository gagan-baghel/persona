// Command proposal-brief runs the document-surface outbound reference
// extension over the Persona extension protocol.
//
//persona:layer application
package main

import (
	"github.com/nwverse/persona/sdk/go/ext"
	proposalbrief "github.com/nwverse/persona/server/extensions/proposal-brief"
)

func main() { ext.Main(proposalbrief.Program()) }
