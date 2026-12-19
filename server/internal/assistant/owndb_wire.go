package assistant

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/nwverse/persona/server/internal/assistant/owndb"
	"github.com/nwverse/persona/server/internal/identity"
)

// The root's side of the built-in manager's own database (internal/assistant/owndb): what reads hub.json through
// main.go's readHubConfig, which internal/managercli calls (drop-shared-tables' and search-reindex's commands and
// BuiltinDatabaseURL), and SearchReindex, which internal/manager calls. main.go calls the package itself.

// DropSharedCommand is `personad assistant drop-shared-tables [--yes]`: once the built-in manager's data moved into its
// own database (internal/assistant/owndb), the hub's database still has the manager's tables as they were then, for a
// build from before switched back. This drops them there, only when asked: without --yes it lists what it would drop.
// Never automatic: a build from before switched back afterwards starts without the manager's data.
func DropSharedCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("assistant drop-shared-tables", flag.ContinueOnError)
	flags.SetOutput(stderr)
	yes := flags.Bool("yes", false, "drop them (without it: only list what would be dropped)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("assistant drop-shared-tables takes no arguments")
	}
	cfg, err := readHubConfig()
	if err != nil {
		return err
	}
	return owndb.DropShared(ctx, identity.HomeDir(), cfg.DatabaseURL, *yes, stdout)
}

// SearchReindexCommand is `personad assistant search-reindex` (#6340): the built-in manager's chat search index
// (internal/assistant/searchindex) emptied in the database it runs on, so that it reads its chats again from the start.
func SearchReindexCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("assistant search-reindex", flag.ContinueOnError)
	flags.SetOutput(stderr)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("assistant search-reindex takes no arguments")
	}
	url, err := BuiltinDatabaseURL()
	if err != nil {
		return err
	}
	return owndb.ResetChatSearch(ctx, url, "the built-in manager", stdout)
}

// BuiltinDatabaseURL is the database the built-in manager runs on, as hub.json and its manager.json say now.
func BuiltinDatabaseURL() (string, error) {
	cfg, err := readHubConfig()
	if err != nil {
		return "", err
	}
	return owndb.BuiltinDatabaseNow(identity.HomeDir(), cfg.DatabaseURL)
}

// SearchReindex empties the chat search index in a manager's database at url and says so on out (who names the
// manager): the work of `personad manager search-reindex` (internal/manager).
func SearchReindex(ctx context.Context, url, who string, out io.Writer) error {
	return owndb.ResetChatSearch(ctx, url, who, out)
}
