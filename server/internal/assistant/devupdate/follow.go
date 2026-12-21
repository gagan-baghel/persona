// Package devupdate is how a manager that runs on its own follows the build its node received, a development or a
// published one: it waits until the manager may stop and stages that build's manager program, which the assistant's
// run then cuts over to.
//
//persona:layer application
package devupdate

import (
	"context"
	"debug/buildinfo"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/idleness"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/managerupdate"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/update"
)

const managerPackagePoll = 10 * time.Second

// Follow marks the running build ready when it is the manager's development target, and otherwise stages the target's
// manager program once the manager may stop and returns the staged image; nil when ctx ends, at once where this
// platform or channel does not update this way. Only the independent assistant uses this loop. The Hub restarts its
// own child.
func Follow(ctx context.Context, dir, hostDataDir string, build update.Build, d *devices.Devices,
	idle func(context.Context) idleness.Report, logf func(string, ...any), active *db.DB) *managerupdate.DevelopmentImage {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" || build.Channel == update.Docker {
		return nil
	}
	tick := time.NewTicker(managerPackagePoll)
	defer tick.Stop()
	var lastError string
	var lastHeld string
	var ready bool
	// Report readiness immediately. Give a restarted worker one interval before it checks packages.
	for checkPackages := false; ; checkPackages = true {
		t, _ := d.ManagerBuild()
		if t != nil && t.Version == build.Version && t.Commit == build.Commit && t.Build == build.Number {
			if !ready && d.CheckDevelopmentTarget(ctx, t) == nil {
				if err := managerupdate.DevelopmentReady(dir, build, *t); err != nil {
					logf("development manager readiness: %v", err)
				} else {
					ready = true
				}
			}
		} else if t != nil && checkPackages {
			// The service's own watcher handles an installed replacement. A
			// manager with its own executable can also follow a co-located
			// node that just received this exact build on Redeploy.
			exe, _ := os.Executable()
			exe = strings.TrimSuffix(exe, " (deleted)")
			eligible := func(automatic bool) bool {
				if managerProgramAt(ctx, exe, *t, build.Edition, "personad", "persona-manager") {
					return active != nil && d.ManagerPackagePreferred(build.Version)
				}
				return automatic || nodeInstalledAt(ctx, hostDataDir, *t, build.Edition)
			}
			held := func(r idleness.Report) {
				// Log the reason once per change, not on every poll.
				if reason := r.Reason(); reason != lastHeld {
					lastHeld = reason
					logf("development manager update waits: %s", reason)
				}
			}
			image, err := prepareDevelopmentManager(ctx, dir, *t, d, idle, eligible, active, held)
			if err != nil && err.Error() != lastError {
				lastError = err.Error()
				logf("development manager update: %v", err)
			}
			if image != nil && err == nil {
				return image
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// prepareDevelopmentManager stages the development build for t when the manager may stop. Each time the idle check
// refuses, held gets the full report (nil: nobody listens), so the reason is kept and can be reported.
func prepareDevelopmentManager(ctx context.Context, dir string, t devicewire.DevelopmentTarget, d *devices.Devices,
	idle func(context.Context) idleness.Report, local func(bool) bool,
	active *db.DB, held func(idleness.Report),
) (*managerupdate.DevelopmentImage, error) {
	tried, err := managerupdate.DevelopmentTried(dir, t)
	if err != nil || tried {
		return nil, err
	}
	allowed := func() bool {
		current, automatic := d.ManagerBuild()
		if current == nil || *current != t || !d.DevelopmentIdle() {
			return false
		}
		if local != nil {
			return local(automatic)
		}
		return automatic
	}
	canStop := func() bool {
		if !allowed() {
			return false
		}
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		report := idle(check)
		if !report.Idle() && held != nil {
			held(report)
		}
		return report.Idle() && allowed()
	}
	if !canStop() {
		return nil, nil
	}
	program, declaration, err := d.ManagerDevelopmentPackage(ctx, t)
	if err != nil {
		return nil, err
	}
	image, err := managerupdate.StageDevelopment(dir, program, t)
	if err != nil {
		return nil, err
	}
	image.FromGeneration, err = managerupdate.ManagerCutoverGeneration(declaration)
	if err != nil {
		return nil, err
	}
	// The Hub owns the built-in Manager's database. Independent workers
	// must finish standalone preflight before the final idle and target checks.
	if active != nil && image.FromGeneration != 0 {
		if ok, err := image.PreflightStandalone(ctx, dir, active); !ok || err != nil {
			return nil, err
		}
	}
	if !canStop() {
		return nil, nil
	}
	if err := d.CheckDevelopmentTarget(ctx, &t); err != nil {
		return nil, err
	}
	return image, nil
}

func nodeInstalledAt(ctx context.Context, root string, t devicewire.DevelopmentTarget, edition nodeproto.Edition) bool {
	if root == "" {
		return false
	}
	for _, name := range []string{"persona-node", "personad"} {
		if managerProgramAt(ctx, filepath.Join(root, "bin", name), t, edition, name) {
			return true
		}
	}
	return false
}

func managerProgramAt(ctx context.Context, path string, t devicewire.DevelopmentTarget, edition nodeproto.Edition, programs ...string) bool {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return false
	}
	for _, program := range programs {
		if info.Path == "github.com/nwverse/persona/server/cmd/"+program {
			return update.CheckBinary(ctx, path, &update.Manifest{Version: t.Version, Build: t.Build, Edition: edition.Marker()}) == nil
		}
	}
	return false
}
