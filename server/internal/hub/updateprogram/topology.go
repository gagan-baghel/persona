package updateprogram

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/anmitsu/go-shlex"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hubedge"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/operations/backup"
	"github.com/nwverse/persona/server/internal/procinfo"
	"github.com/nwverse/persona/server/internal/proto"
	installupgrade "github.com/nwverse/persona/server/internal/upgrade"
)

const RequiredCutoverProto = 2

// TopologyProbes are the fail-closed checks that gate a controlled cutover. Each probe is injected so the rules stay
// testable without a running Hub or service manager.
type topologyProbes struct {
	Split     func() bool
	Edge      func() bool
	Exclusive func() bool
	Dump      func() bool
	Restore   func() bool
	Space     func() bool
}

// CheckControlledTopology returns the blocking reason for a transition matching a controlled cutover, or "" when
// every probe passes. A non-matching transition is never gated.
func CheckControlledTopology(matches bool, p TopologyProbes) string {
	switch {
	case !matches:
		return ""
	case !p.Split():
		return "upgrade_split_database"
	case !p.Edge():
		return "upgrade_restart_edge"
	case !p.Exclusive():
		return "upgrade_split_node"
	case !p.Dump():
		return "upgrade_install_pg_dump"
	case !p.Restore():
		return "upgrade_restore_permission"
	case !p.Space():
		return "upgrade_backup_space"
	default:
		return ""
	}
}

// TopologyFinding maps a topology reason to the wire check shown to clients.
func TopologyFinding(reason string) proto.HubUpgradeCheck {
	code, action := proto.HubUpgradeCodeTopologyUnsupported, proto.HubUpgradeNextStepReviewConfiguration
	switch reason {
	case "upgrade_restart_edge":
		action = proto.HubUpgradeNextStepReviewUpdate
	case "upgrade_install_pg_dump", "upgrade_restore_permission", "upgrade_backup_space":
		code, action = proto.HubUpgradeCodeBackupUnavailable, proto.HubUpgradeNextStepCheckBackup
	case "upgrade_database":
		code, action = proto.HubUpgradeCodeDatabaseIncompatible, proto.HubUpgradeNextStepReviewUpdate
	case "upgrade_controlled_runner":
		code, action = proto.HubUpgradeCodeCheckRequired, proto.HubUpgradeNextStepReviewUpdate
	}
	return proto.HubUpgradeCheck{Category: proto.HubUpgradeCategoryDb, Severity: proto.HubUpgradeSeverityBlocking,
		Code: code, NextStep: action, Affected: []proto.HubUpgradeAffected{proto.HubUpgradeAffectedHubDatabase}}
}

// TopologyDeps are the Hub-bound inputs BreakingTopology reads: the edge socket status, the resolved target binary,
// the service finder, the installation root and the Hub database configuration.
type topologyDeps struct {
	EdgeStatus  func() (hubedge.Msg, error)
	Target      func() (string, error)
	Services    Finder
	InstallRoot string // the directory holding the "update" state (u.dir)
	DatabaseURL string
	ConfigDir   string
	Assistant   AssistantTopologyConfig
}

// AssistantTopologyConfig is the slice of hub Config the database-track selection reads.
type assistantTopologyConfig struct {
	External      bool
	StartsBuiltin bool
	ServiceBound  bool
}

// BreakingTopology runs the controlled-topology probes for a planned cutover and returns the blocking reason.
func BreakingTopology(ctx context.Context, plan installupgrade.CutoverPlan, split bool, d TopologyDeps) string {
	var budget int64
	return CheckControlledTopology(!plan.Empty(), TopologyProbes{
		Split: func() bool { return split },
		Edge: func() bool {
			if d.EdgeStatus == nil {
				return true
			}
			status, err := d.EdgeStatus()
			return err == nil && status.CutoverProto >= RequiredCutoverProto
		},
		Exclusive: func() bool {
			binary, err := d.Target()
			return err == nil && ExclusiveHubProgram(ctx, d.Services, binary)
		},
		Dump: func() bool {
			_, err := exec.LookPath("pg_dump")
			return err == nil
		},
		Restore: func() bool {
			if backup.CheckControlledClients() != nil {
				return false
			}
			var targets []backup.Target
			for _, part := range plan.Parts() {
				database, err := ControlledDatabaseTarget(d.DatabaseURL, d.ConfigDir, d.Assistant, part)
				if err != nil {
					return false
				}
				targets = append(targets, database)
			}
			var err error
			budget, err = backup.ControlledRestoreBudget(ctx, targets...)
			return err == nil
		},
		Space: func() bool {
			return backup.ControlledBackupSpace(InstallState(d.InstallRoot).BackupRoot(), budget)
		},
	})
}

// ControlledDatabaseTarget resolves the backup target for one cutover track ("hub" or "manager").
func ControlledDatabaseTarget(hubURL, configDir string, assistant AssistantTopologyConfig, part string) (backup.Target, error) {
	switch part {
	case "hub":
		return backup.ControlledTarget(part, hubURL)
	case "manager":
		own := managerconf.ReadOwnDatabase(configDir)
		if own.Moved.IsZero() {
			return backup.Target{}, errors.New("the built-in manager has no active database of its own")
		}
		database, err := OwnManagerDatabaseURL(hubURL, own)
		if err != nil {
			return backup.Target{}, err
		}
		return backup.ControlledTarget(part, database)
	}
	return backup.Target{}, errors.New("unknown controlled database track")
}

// OwnManagerDatabaseURL returns the URL of the manager's own database from its moved-database record.
func OwnManagerDatabaseURL(hubURL string, own managerconf.OwnDatabase) (string, error) {
	if own.Name != "" {
		return db.WithDatabase(hubURL, own.Name)
	}
	if own.URL == "" {
		return "", errors.New("the built-in manager database address is missing")
	}
	return own.URL, nil
}

// ExclusiveHubProgram reports whether target is the only program of its kind running: no service runs it alongside a
// node, and on Linux/Darwin no unassisted node process shares it.
func ExclusiveHubProgram(ctx context.Context, services Finder, target string) bool {
	target = ResolvePath(target)
	for _, scope := range services.scopes {
		for name, unit := range scope.Units() {
			for _, start := range UnitExecStarts(unit.path, unit.dropins) {
				if ResolvePath(ExecProgram(start, services.home)) != target {
					continue
				}
				args, err := shlex.Split(strings.TrimLeft(start, "-@:+!"), true)
				if (err != nil || len(args) > 1 && args[1] == "node") && services.Counts(scope.user, name) {
					return false
				}
			}
		}
	}
	for _, dir := range services.plists {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".plist" {
				continue
			}
			job, ok := ReadLaunchdJob(filepath.Join(dir, entry.Name()))
			if ok && !job.disabled && len(job.args) > 1 && job.args[1] == "node" &&
				ResolvePath(HomePath(job.args[0], services.home)) == target {
				return false
			}
		}
	}
	switch runtime.GOOS {
	case "linux":
		return NoLinuxNodeShares(target)
	case "darwin":
		out, err := exec.CommandContext(ctx, "/bin/ps", "-axwwo", "pid=,ppid=,args=").Output()
		return err == nil && NoDarwinNodeShares(target, string(out))
	default:
		return false
	}
}

// NoDarwinNodeShares parses `ps` output for node processes sharing target outside an assistant-managed stdio pair.
func NoDarwinNodeShares(target, processes string) bool {
	manager := filepath.Join(filepath.Dir(target), "persona-manager")
	node := target + " node"
	assistants := make(map[string]bool)
	var stdioParents []string
	for line := range strings.SplitSeq(processes, "\n") {
		pid, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		parent, args, _ := strings.Cut(strings.TrimSpace(rest), " ")
		args = strings.TrimSpace(args)
		switch {
		case args == target+" assistant" || args == manager+" assistant":
			assistants[pid] = true
		case args == node+" --stdio":
			stdioParents = append(stdioParents, parent)
		case args == node || strings.HasPrefix(args, node+" "):
			return false
		}
	}
	for _, parent := range stdioParents {
		if !assistants[parent] {
			return false
		}
	}
	return true
}

// NoLinuxNodeShares scans /proc for node processes sharing target outside an assistant-managed stdio pair.
func NoLinuxNodeShares(target string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		base := filepath.Join("/proc", entry.Name())
		exe, err := os.Readlink(filepath.Join(base, "exe"))
		if err != nil || strings.TrimSuffix(exe, " (deleted)") != target {
			continue
		}
		args, err := os.ReadFile(filepath.Join(base, "cmdline"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
		fields := bytes.SplitN(args, []byte{0}, 3)
		if len(fields) < 2 || string(fields[1]) != "node" {
			continue
		}
		if len(fields) != 3 || string(fields[2]) != "--stdio\x00" || !LinuxAssistantParent(pid, target) {
			return false
		}
	}
	return true
}

// LinuxAssistantParent reports whether pid's parent is the target Hub or its persona-manager running assistant.
func LinuxAssistantParent(pid int, target string) bool {
	parent, err := procinfo.Parent(pid)
	if err != nil {
		return false
	}
	base := filepath.Join("/proc", strconv.Itoa(parent))
	exe, err := os.Readlink(filepath.Join(base, "exe"))
	exe = strings.TrimSuffix(exe, " (deleted)")
	if err != nil || exe != target && exe != filepath.Join(filepath.Dir(target), "persona-manager") {
		return false
	}
	args, err := os.ReadFile(filepath.Join(base, "cmdline"))
	_, command, _ := bytes.Cut(args, []byte{0})
	return err == nil && string(command) == "assistant\x00"
}

// Exported aliases to the unexported port/probe shapes: the root and tests build these through the aliases while
// the application package introduces no exported-field record.
type (
	TopologyProbes          = topologyProbes
	TopologyDeps            = topologyDeps
	AssistantTopologyConfig = assistantTopologyConfig
)
