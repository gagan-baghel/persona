package hub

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

var errReadManagerDatabase = errors.New("read active built-in Manager database")

type hubUpgradeDatabases struct {
	plan          installupgrade.CutoverPlan
	hub, manager  db.MigrationLedger
	managerActive bool
	split         bool
}

// inspectHubDatabases selects the cutover and captures the live generations from the same ledger reads.
func inspectHubDatabases(ctx context.Context, cfg *Config, hub *db.DB, policy installupgrade.HubPolicy) (hubUpgradeDatabases, error) {
	var state hubUpgradeDatabases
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
	manager, err := attachActiveManager(ctx, cfg, hub)
	if err != nil {
		return state, fmt.Errorf("%w: %w", errReadManagerDatabase, err)
	}
	if manager == hub && !state.hub.Tracks(managerTrack) {
		// Startup provisions a new Manager database when the Hub has no shared Manager data.
		hasData, err := hub.HasManagerData(ctx)
		if err != nil {
			return state, fmt.Errorf("%w: %w", errReadManagerDatabase, err)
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
			return state, fmt.Errorf("%w: %w", errReadManagerDatabase, err)
		}
	}
	// A plan for a shared database is refused by topology admission before it can run.
	if state.managerActive && (!shared || state.plan.Empty()) {
		if err := state.plan.Select(ctx, manager, state.manager, managerTrack, managerFrom); err != nil {
			return state, fmt.Errorf("%w: %w", errReadManagerDatabase, err)
		}
	}
	if !state.plan.Empty() {
		switch {
		case state.managerActive && !shared:
			state.split = installupgrade.VerifySplitManager(ctx, hub, manager) == nil
		case cfg.Assistant.External:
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

type hubStartupTrack struct {
	track      db.MigrationTrack
	ledger     db.MigrationLedger
	generation int64
}

func (s hubUpgradeDatabases) startupTracks() []hubStartupTrack {
	hubTrack, managerTrack := db.HubMigrationTrack(), db.ManagerMigrationTrack()
	tracks := []hubStartupTrack{{hubTrack, s.hub, s.plan.StartupGeneration(hubTrack, s.hub.Generation(hubTrack))}}
	if s.managerActive {
		tracks = append(tracks, hubStartupTrack{managerTrack, s.manager, s.plan.StartupGeneration(managerTrack, s.manager.Generation(managerTrack))})
	}
	return tracks
}

func attachActiveManager(ctx context.Context, cfg *Config, hub *db.DB) (*db.DB, error) {
	if !cfg.Assistant.StartsBuiltin() && !cfg.Assistant.ServiceBound() {
		return nil, nil
	}
	raw, err := managerconf.ReadFile(managerconf.DefaultFile(cfg.dir))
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
	url, err := ownManagerDatabaseURL(cfg.DatabaseURL, own.OwnDatabase)
	if err != nil {
		return nil, err
	}
	return db.Attach(ctx, url, db.ManagerSet)
}
