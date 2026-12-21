package updateprogram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/managerconf"
	installupgrade "github.com/nwverse/persona/server/internal/upgrade"
)

// ErrReadManagerDatabase marks a failure reading the active built-in Manager database.
var ErrReadManagerDatabase = errors.New("read active built-in Manager database")

// HubUpgradeDatabases is the selected cutover plan and the live migration ledgers of the Hub and its Manager.
type HubUpgradeDatabases struct {
	plan          installupgrade.CutoverPlan
	hub, manager  db.MigrationLedger
	managerActive bool
	split         bool
}

// Plan returns the selected cutover plan.
func (d HubUpgradeDatabases) Plan() installupgrade.CutoverPlan { return d.plan }

// Split reports whether the Manager database is split from the Hub's.
func (d HubUpgradeDatabases) Split() bool { return d.split }

// HubLedger returns the Hub migration ledger.
func (d HubUpgradeDatabases) HubLedger() db.MigrationLedger { return d.hub }

// ManagerLedger returns the Manager migration ledger.
func (d HubUpgradeDatabases) ManagerLedger() db.MigrationLedger { return d.manager }

// ManagerActive reports whether an active Manager database was read.
func (d HubUpgradeDatabases) ManagerActive() bool { return d.managerActive }

// StartupTrack is one database track's startup generation and ledger.
type StartupTrack struct {
	track      db.MigrationTrack
	ledger     db.MigrationLedger
	generation int64
}

// Track returns the migration track.
func (t StartupTrack) Track() db.MigrationTrack { return t.track }

// Ledger returns the migration ledger.
func (t StartupTrack) Ledger() db.MigrationLedger { return t.ledger }

// Generation returns the selected startup generation.
func (t StartupTrack) Generation() int64 { return t.generation }

// InspectHubDatabases selects the cutover and captures the live generations from the same ledger reads.
func InspectHubDatabases(ctx context.Context, cfg *DatabaseConfig, hub *db.DB, policy installupgrade.HubPolicy) (HubUpgradeDatabases, error) {
	var state HubUpgradeDatabases
	hubTrack, managerTrack := db.HubMigrationTrack(), db.ManagerMigrationTrack()
	hubFrom, managerFrom := policy.MigrationGenerations()
	var err error
	state.hub, err = db.ReadMigrationLedger(ctx, hub)
	if err != nil {
		return state, err
	}
	if err := state.plan.Select(ctx, hub, state.hub, hubTrack, hubFrom); err != nil {
		return state, err
	}
	manager, err := AttachActiveManager(ctx, cfg, hub)
	if err != nil {
		return state, fmt.Errorf("%w: %w", ErrReadManagerDatabase, err)
	}
	if manager == hub && !state.hub.Tracks(managerTrack) {
		// Startup provisions a new Manager database when the Hub has no shared Manager data.
		hasData, err := hub.HasManagerData(ctx)
		if err != nil {
			return state, fmt.Errorf("%w: %w", ErrReadManagerDatabase, err)
		}
		if !hasData {
			manager = nil
		}
	}
	state.managerActive = manager != nil
	shared := manager == hub
	switch {
	case shared:
		state.manager = state.hub
	case state.managerActive:
		defer manager.Close()
		state.manager, err = db.ReadMigrationLedger(ctx, manager)
		if err != nil {
			return state, fmt.Errorf("%w: %w", ErrReadManagerDatabase, err)
		}
	}
	// A plan for a shared database is refused by topology admission before it can run.
	if state.managerActive && (!shared || state.plan.Empty()) {
		if err := state.plan.Select(ctx, manager, state.manager, managerTrack, managerFrom); err != nil {
			return state, fmt.Errorf("%w: %w", ErrReadManagerDatabase, err)
		}
	}
	if !state.plan.Empty() {
		switch {
		case state.managerActive && !shared:
			state.split = installupgrade.VerifySplitManager(ctx, hub, manager) == nil
		case cfg.AssistantExternal:
			// An externally managed Hub can retain obsolete tables from a completed move.
			hasData, err := hub.HasManagerData(ctx)
			if err != nil {
				return state, err
			}
			_, out, err := hub.ManagerMovePeers(ctx)
			state.split = err == nil && (!hasData || out != "")
		}
	}
	return state, nil
}

// DatabaseConfig is the subset of hub Config the database inspection reads.
type databaseConfig struct {
	Dir                    string
	DatabaseURL            string
	AssistantExternal      bool
	AssistantStartsBuiltin bool
	AssistantServiceBound  bool
}

// StartupTracks returns the tracks the startup compatibility check must evaluate.
func (s HubUpgradeDatabases) StartupTracks() []StartupTrack {
	hubTrack, managerTrack := db.HubMigrationTrack(), db.ManagerMigrationTrack()
	tracks := []StartupTrack{{hubTrack, s.hub, s.plan.StartupGeneration(hubTrack, s.hub.Generation(hubTrack))}}
	if s.managerActive {
		tracks = append(tracks, StartupTrack{managerTrack, s.manager, s.plan.StartupGeneration(managerTrack, s.manager.Generation(managerTrack))})
	}
	return tracks
}

// AttachActiveManager opens the built-in Manager database when the Hub runs or binds it and it has moved to its own
// database; otherwise it returns the Hub pool.
func AttachActiveManager(ctx context.Context, cfg *DatabaseConfig, hub *db.DB) (*db.DB, error) {
	if !cfg.AssistantStartsBuiltin && !cfg.AssistantServiceBound {
		return nil, nil
	}
	raw, err := managerconf.ReadFile(managerconf.DefaultFile(cfg.Dir))
	if err != nil {
		return nil, err
	}
	var own struct {
		managerconf.OwnDatabase
		Move struct {
			At time.Time `json:"at"`
		} `json:"moved_to_own_database"`
	}
	if raw != nil {
		if err := json.Unmarshal(raw, &own); err != nil {
			return nil, err
		}
	}
	if own.Move.At.IsZero() {
		return hub, nil
	}
	url, err := OwnManagerDatabaseURL(cfg.DatabaseURL, own.OwnDatabase)
	if err != nil {
		return nil, err
	}
	return db.Attach(ctx, url, db.ManagerSet)
}

// DatabaseConfig is the root Config projection the database inspection reads. It is an alias to the unexported
// shape so the application package adds no exported-field record.
type DatabaseConfig = databaseConfig
