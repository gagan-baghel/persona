package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
	installupgrade "github.com/nwverse/persona/server/internal/upgrade"
)

type upgradeVerdict struct{ code string }

const upgradeCheckLimit = 15 * time.Second

var (
	directStart       = upgradeVerdict{"direct_start"}
	controlledUpdate  = upgradeVerdict{"requires_controlled_update"}
	incompatibleStart = upgradeVerdict{"incompatible"}
	blockedRecovery   = upgradeVerdict{"recovery_blocked"}
	unknownStart      = upgradeVerdict{"unknown"}
)

// UpgradeCheck reports whether this executable can start against the installation's current databases.
// It reads the journal, configuration and ledgers without using any startup or installer entry point.
func UpgradeCheck(ctx context.Context, out io.Writer) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, upgradeCheckLimit)
	defer cancel()
	verdict, reason := inspectUpgrade(ctx, identity.HomeDir(), installupgrade.PublishedHubPolicy, db.CurrentCompatibility)
	line := verdict.code
	if reason != nil {
		line += ": " + i18n.Localize(reason, i18n.Terminal())
	}
	_, err := fmt.Fprintln(out, line)
	return verdict == directStart, err
}

func inspectUpgrade(ctx context.Context, home string, declaration func() (json.RawMessage, error),
	compatibility func(db.MigrationTrack) db.CompatibilityPolicy) (upgradeVerdict, error) {
	return inspectUpgradeWithContract(ctx, home, declaration, compatibility, db.CheckEmbeddedMigrations)
}

func inspectUpgradeWithContract(ctx context.Context, home string, declaration func() (json.RawMessage, error),
	compatibility func(db.MigrationTrack) db.CompatibilityPolicy,
	contractCheck func(db.Sets) ([]db.MigrationContractViolation, error)) (upgradeVerdict, error) {
	if path := unfinishedInstall(filepath.Join(home, "update")); path != "" {
		return blockedRecovery, i18n.Err("upgrade-recovery.check_journal", i18n.Args{"path": path})
	}
	if contractCheck == nil {
		contractCheck = db.CheckEmbeddedMigrations
	}
	violations, err := contractCheck(db.AllSets)
	if err != nil {
		return unknownStart, i18n.Err("upgrade-recovery.check_declaration")
	}
	if len(violations) != 0 {
		v := violations[0]
		return incompatibleStart, i18n.Err("upgrade-recovery.check_contract_ddl", i18n.Args{
			"migration": v.Part + "/" + v.Migration, "rule": v.Rule,
		})
	}
	var cfg Config
	raw, err := managerconf.ReadFile(filepath.Join(home, "hub.json"))
	if err != nil || raw != nil && json.Unmarshal(raw, &cfg) != nil {
		return unknownStart, i18n.Err("upgrade-recovery.check_config")
	}
	cfg.dir = home
	cfg.applyEnv()
	if cfg.DatabaseURL == "" {
		if cfg.Token != "" {
			return unknownStart, i18n.Err("upgrade-recovery.check_database_address")
		}
		// A first install has no database to inspect. Provisioning remains the caller's responsibility.
		return directStart, nil
	}
	rules, err := declaration()
	if err != nil {
		return unknownStart, i18n.Err("upgrade-recovery.check_declaration")
	}
	policy, err := installupgrade.ParseHubPolicy(rules)
	if err != nil {
		return unknownStart, i18n.Err("upgrade-recovery.check_declaration")
	}
	hub, err := db.Attach(ctx, cfg.DatabaseURL, db.HubSet)
	if err != nil {
		return unknownStart, i18n.Err("upgrade-recovery.check_hub_database")
	}
	defer hub.Close()
	databases, err := inspectHubDatabases(ctx, &cfg, hub, policy)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrMigrationPrerequisite):
			return incompatibleStart, i18n.Err("upgrade-recovery.check_predecessor")
		case errors.Is(err, errReadManagerDatabase):
			return unknownStart, i18n.Err("upgrade-recovery.check_manager_database")
		default:
			return unknownStart, i18n.Err("upgrade-recovery.check_hub_database")
		}
	}
	registry := hubCutoverRegistry()
	for _, active := range databases.startupTracks() {
		err := registry.CheckStartup(compatibility(active.track), policy, active.generation, active.ledger)
		switch {
		case errors.Is(err, db.ErrMigrationPrerequisite):
			return incompatibleStart, i18n.Err("upgrade-recovery.check_predecessor")
		case errors.Is(err, db.ErrUnsupportedGeneration):
			return incompatibleStart, i18n.Err("upgrade-recovery.check_write_window", i18n.Args{
				"track": active.track.String(), "generation": active.generation,
			})
		case err != nil:
			return unknownStart, i18n.Err("upgrade-recovery.check_declaration")
		}
	}
	if !databases.plan.Empty() {
		return controlledUpdate, i18n.Err("upgrade-recovery.check_controlled")
	}
	return directStart, nil
}
