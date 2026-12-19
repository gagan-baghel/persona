package hubcli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/hub"
)

// ErrUpgradeCheck means the command printed a verdict that prevents a direct start.
var ErrUpgradeCheck = errors.New("upgrade check refused a direct start")

func Upgrade(ctx context.Context, args []string, out io.Writer) error {
	usage := clitext.Named("usage: personad upgrade check")
	if len(args) == 1 && (clitext.IsHelpArg(args[0]) || args[0] == "help") ||
		len(args) == 2 && args[0] == "check" && clitext.IsHelpArg(args[1]) {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) != 1 || args[0] != "check" {
		return clitext.UsageError(usage)
	}
	allowed, err := hub.UpgradeCheck(ctx, out)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrUpgradeCheck
	}
	return nil
}
