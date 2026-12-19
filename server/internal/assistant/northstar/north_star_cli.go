package northstar

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// Command is `personad assistant north-star [--date YYYY-MM-DD] [--split RFC3339] [--tz Area/City] [--brief lang] [--weekly]`: the
// north-star readout (north_star.go) against the built-in manager's database, read-only, without a running manager and
// without migrating anything: a baseline from a build that never recorded it. Both databases are opened with read-only
// transactions. On top of what GET /api/v1/assistant/north-star reads, it counts the app messages the hub's client_ops
// kept from before recording began.
func Command(ctx context.Context, args []string, stdout, stderr io.Writer, root CommandHost) error {
	flags := flag.NewFlagSet("assistant north-star", flag.ContinueOnError)
	flags.SetOutput(stderr)
	date := flags.String("date", "", "the day, YYYY-MM-DD in the time zone (default: today, up to now)")
	split := flags.String("split", "", "an RFC 3339 time: availability before and from it (a deployment)")
	tz := flags.String("tz", "", "the time zone (default: the assistant's setting, else this machine's)")
	brief := flags.String("brief", "", "print the briefing's opening lines in this language (en, zh-Hans, ja) instead of JSON: today until now against yesterday until the same time")
	weekly := flags.Bool("weekly", false, "print four seven-calendar-day weeks ending before the reading day")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("assistant north-star takes no arguments")
	}
	hubURL, err := root.HubDatabaseURL()
	if err != nil {
		return err
	}
	if hubURL == "" {
		return errors.New("no database_url in hub.json (or PERSONA_DATABASE_URL)")
	}
	own := managerconf.ReadOwnDatabase(identity.HomeDir())
	mine := hubURL
	switch {
	case own.URL != "":
		mine = own.URL
	case own.Name != "":
		if mine, err = db.WithDatabase(hubURL, own.Name); err != nil {
			return err
		}
	}
	manager, err := db.AttachReadOnly(ctx, mine, db.ManagerSet)
	if err != nil {
		return fmt.Errorf("the manager's database: %w", err)
	}
	defer manager.Close()
	var hub *db.DB
	if mine != hubURL {
		if hub, err = db.AttachReadOnly(ctx, hubURL, db.HubSet); err != nil {
			return fmt.Errorf("the hub's database: %w", err)
		}
		defer hub.Close()
	} else {
		hub = manager // a manager that never moved keeps the hub's tables beside its own
	}
	now := time.Now()
	if *weekly {
		if *split != "" || *brief != "" {
			return errors.New("--weekly cannot be combined with --split or --brief")
		}
		out, err := root.Weekly(ctx, manager, hub, *date, *tz, now)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	ns, err := northStarCommand(ctx, manager, hub, *date, *split, *tz, now)
	if err != nil {
		return err
	}
	if *brief != "" {
		b := Brief{Today: ns, todayOK: true}
		loc, _ := time.LoadLocation(ns.TimeZone) // the readout's own zone: it loaded
		prev, prevUntil := yesterdayUntilNow(ns.Until, loc)
		if b.Yesterday, err = northStarCommand(ctx, manager, hub, prev.Format(time.DateOnly), "", ns.TimeZone, prevUntil); err == nil {
			b.YesterdayOK = true
			b.Yesterday.ProactiveSync = nil // the nested call reads as "that day"; the latest-state gauge is not a yesterday reading
		}
		for _, line := range b.Lines(i18n.Lang(*brief)) {
			fmt.Fprintln(stdout, line)
		}
		return nil
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(ns)
}

// CommandHost is what the command reads through the root package that runs it: the hub's database from
// hub.json (or PERSONA_DATABASE_URL), and the weekly readout (north_star_weekly.go), which counts the to-do, task and
// supervise records in their own types.
type CommandHost interface {
	// HubDatabaseURL is the hub's database, from hub.json.
	HubDatabaseURL() (string, error)
	// Weekly is the four weeks ending before the day date (today when "") in time zone tz (--weekly).
	Weekly(ctx context.Context, manager, hub *db.DB, date, tz string, now time.Time) (any, error)
}

func northStarCommand(ctx context.Context, manager, hub *db.DB, date, split, tz string, now time.Time) (Readout, error) {
	var stored struct {
		Timezone string `json:"timezone"`
	}
	if _, err := manager.Setting(ctx, settingsKey, &stored); err != nil {
		return Readout{}, err
	}
	loc := settings.Zone(stored.Timezone)
	if tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			return Readout{}, err
		}
		loc = l
	}
	since, until, at, err := northStarWindow(date, split, now, loc)
	if err != nil {
		return Readout{}, err
	}
	syncAt := northStarSyncAt(date, now, loc)
	return CommandWindow(ctx, manager, hub, since, until, at, loc, syncAt)
}

// northStarSyncAt returns now for a current-day read and zero for a past date, which omits the current-state
// proactive-sync gauge that cannot be reconstructed for history.
func northStarSyncAt(date string, now time.Time, loc *time.Location) time.Time {
	if date == "" || date == now.In(loc).Format(time.DateOnly) {
		return now
	}
	return time.Time{}
}

// CommandWindow is the readout from since to until, split at at, read from the manager's database and, for the app
// messages kept from before recording began, the hub's: the command's day and each day of its weekly readout.
func CommandWindow(ctx context.Context, manager, hub *db.DB, since, until, at time.Time, loc *time.Location, syncAt time.Time) (Readout, error) {
	roles, err := rolesNow(ctx, manager)
	if err != nil {
		return Readout{}, err
	}
	sent, err := hub.ClientMessages(ctx, since, until)
	if err != nil {
		return Readout{}, err
	}
	var extra []nsAttempt
	for _, m := range sent {
		role := roles.of(m.SessionID)
		if role == "" || m.State == "pending" {
			continue
		}
		a := nsAttempt{At: m.At, SessionID: m.SessionID, Role: role, Op: "resume", Origin: originAppOps, Outcome: OutcomeUnknown}
		switch m.State {
		case "done":
			a.Outcome = OutcomeOK
		case "failed":
			a.Outcome, a.Reason = OutcomeFailed, sendReason(m.Code, m.Detail)
		case "unknown":
			if m.Code != "" { // the answer was an error the phone never collected: it failed
				a.Outcome, a.Reason = OutcomeFailed, sendReason(m.Code, m.Detail)
			}
		}
		extra = append(extra, a)
	}
	return readNorthStar(ctx, manager, northStarQuery{Since: since, Until: until, Split: at, Loc: loc, Extra: extra, SyncAt: syncAt})
}
