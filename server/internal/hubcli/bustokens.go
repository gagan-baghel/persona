package hubcli

import (
	"context"
	"fmt"
	"io"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/hub"
)

func peerToken(ctx context.Context, command string, args []string, out io.Writer,
	issue func(context.Context, string, string, string, io.Writer) error) error {
	role, id, name := bus.RoleComponent, "", ""
	form := " <id> [name]"
	if command == "carrier-token" {
		role, id, form = bus.RoleManager, "carrier", " [id] [name]"
	}
	usage := "usage: " + commandName() + " " + Word + command + form
	if len(args) == 1 && (clitext.IsHelpArg(args[0]) || args[0] == "help") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) > 2 {
		return clitext.UsageError(usage)
	}
	if len(args) > 0 {
		id = args[0]
	}
	if len(args) == 2 {
		name = args[1]
	}
	if !hub.ValidPeerTokenID(id) {
		return clitext.UsageError(usage)
	}
	return issue(ctx, role, id, name, out)
}
