package owndb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// BuiltinDatabaseNow is the database the built-in manager runs on, as its manager.json and hub.json (shared) say,
// making and moving nothing (BuiltinDatabase does that at its start): its own once its data moved there, else the
// hub's.
func BuiltinDatabaseNow(home, shared string) (string, error) {
	own := managerconf.ReadOwnDatabase(home)
	switch {
	case !own.Moved.IsZero() && own.URL != "": // a container's, with its own password
		return own.URL, nil
	case !own.Moved.IsZero() && own.Name == "":
		return "", errors.New("the built-in manager's manager.json says its data moved into its own database, but not where")
	case shared == "":
		return "", errors.New("no database_url in hub.json (or PERSONA_DATABASE_URL)")
	case !own.Moved.IsZero(): // a second database on the hub's Postgres server
		return db.WithDatabase(shared, own.Name)
	}
	return shared, nil // not moved (yet): its tables are in the hub's database
}

// ResetChatSearch requests an online full rebuild of the chat search index in a manager's database at url
// (db.ResetSearch), and says so on out. who names the manager. The live index keeps serving searches while a running
// manager builds a staged generation at its next sweep (searchindex's searchLoad) and swaps it in atomically once
// caught up; a manager that is stopped resumes the rebuild when it starts.
func ResetChatSearch(ctx context.Context, url, who string, out io.Writer) error {
	d, err := db.Attach(ctx, url, db.ManagerSet)
	if err != nil {
		return fmt.Errorf("%s's database %s: %w", who, db.DatabaseName(url), err)
	}
	defer d.Close()
	tables, err := d.Tables(ctx)
	if err != nil {
		return fmt.Errorf("%s's database %s: %w", who, db.DatabaseName(url), err)
	}
	if !slices.Contains(tables, "assistant_search_items") || !slices.Contains(tables, "assistant_search_cursors") {
		return fmt.Errorf("%s's database %s has no chat search index yet (it has not run a build with chat search): nothing to empty", who, db.DatabaseName(url))
	}
	if err := d.ResetSearch(ctx); err != nil {
		return fmt.Errorf("%s's database %s: %w", who, db.DatabaseName(url), err)
	}
	fmt.Fprintf(out, "Requested an online rebuild of the chat search index of %s (database %s). The current index keeps "+
		"serving searches while the manager rebuilds its chats into a staged generation and swaps it in atomically "+
		"once caught up: within about a minute when it runs, else when it starts.\n", who, db.DatabaseName(url))
	return nil
}
