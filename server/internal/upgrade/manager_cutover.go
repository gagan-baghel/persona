package upgrade

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/update"
)

// ManagerPredecessor accepts an absent legacy manifest entry. An unreadable
// declaration must stop the handoff before it can select an ordinary update.
func ManagerPredecessor(declaration json.RawMessage, err error) (int64, error) {
	if err != nil || len(declaration) == 0 {
		return 0, err
	}
	if len(bytes.TrimSpace(declaration)) == 0 {
		return 0, fmt.Errorf("empty Manager preflight declaration")
	}
	policy, err := ParseHubPolicy(declaration)
	if err != nil {
		return 0, err
	}
	return policy.rules.ManagerFrom, nil
}

type managerProgram struct {
	Path           string `json:"path"`
	SHA256         string `json:"sha256"`
	Commit         string `json:"commit"`
	FromVersion    string `json:"from_version"`
	ToVersion      string `json:"to_version"`
	PreviousTarget string `json:"previous_target,omitempty"`
}

func (m managerProgram) valid() bool {
	digest, err := hex.DecodeString(m.SHA256)
	return filepath.IsAbs(m.Path) && err == nil && len(digest) == 32 && m.FromVersion != "" && m.ToVersion != "" && m.Commit != "" &&
		(m.PreviousTarget == "" || filepath.IsAbs(m.PreviousTarget))
}

// WithStandaloneManager binds the verified Manager executable and the versions needed by its backup manifest.
func (i SwitchIntent) WithStandaloneManager(fromVersion string, build update.Build, path, sha, previousTarget string) SwitchIntent {
	i.material.Manager = &managerProgram{path, sha, build.Commit, fromVersion, build.Version, previousTarget}
	return i
}

// ManagerPreviousTarget is where the previous program belongs when restoring a standalone snapshot.
func (i SwitchIntent) ManagerPreviousTarget() string {
	return i.material.Manager.PreviousTarget
}

func (i SwitchIntent) ManagerProgramPath() string {
	if i.material.Manager == nil {
		return ""
	}
	return i.material.Manager.Path
}

func (i SwitchIntent) MatchesManagerProgram(build update.Build, path, sha string) bool {
	m := i.material.Manager
	return m != nil && m.Path == path && m.Commit == build.Commit && m.ToVersion == build.Version &&
		i.IsCutoverBuild(build.Number) && m.SHA256 == sha
}

func (i SwitchIntent) ManagerVersions() (from, to string) {
	return i.material.Manager.FromVersion, i.material.Manager.ToVersion
}

// ManagerChain reports whether the selected Manager transition needs a range-aware writer.
func (p CutoverPlan) ManagerChain() bool {
	c := p.changeFor(db.ManagerMigrationTrack().String())
	return c.To > c.From+1
}

// CheckManagerHandoff compares the stopped writer's record with the candidate's
// declaration. A legacy record without a destination can cover just one step.
func (p CutoverPlan) CheckManagerHandoff(from int64) error {
	c := p.changeFor(db.ManagerMigrationTrack().String())
	if err := validatePredecessor(db.ManagerMigrationTrack(), from); err != nil {
		return err
	}
	if c.From < db.BaselineGeneration || c.From > from || c.Identity == "" || c.target() != from+1 {
		return fmt.Errorf("%w: Manager journal selects %d to %d, expected target %d", ErrInstallTransition, c.From, c.To, from+1)
	}
	return nil
}

// BindManagerTarget carries the admitted identity into each advisory-locked
// transaction without changing the candidate's shared registry.
func (p CutoverPlan) BindManagerTarget(registry Registry) Registry {
	identity := p.changeFor(db.ManagerMigrationTrack().String()).Identity
	registry.units = slices.Clone(registry.units)
	for i := range registry.units {
		m := &registry.units[i].migration
		if m.Track == db.ManagerMigrationTrack() {
			*m = m.ForStandaloneManager(identity)
		}
	}
	return registry
}
