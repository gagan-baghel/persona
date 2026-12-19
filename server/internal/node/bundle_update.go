package node

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/nodeupdate"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	defaultBundleHandoffGrace = 15 * time.Second
	defaultBundleParkTTL      = 20 * time.Second
	maxBundleParkTTL          = 60 * time.Second
)

var (
	markRestartHook      = MarkRestart
	bundleUpdateLauncher = func(ctx context.Context, bundlePath, channel string) error {
		targetURL := "persona://check-updates"
		if channel != "" {
			targetURL += "?channel=" + channel
		}
		out, err := exec.CommandContext(ctx, "/usr/bin/open", "-g", "-a", bundlePath, targetURL).CombinedOutput()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg != "" {
				return fmt.Errorf("launch bundle updater: %w: %s", err, msg)
			}
			return fmt.Errorf("launch bundle updater: %w", err)
		}
		return nil
	}
)

type bundleUpdatePrepareInput struct {
	HandoffGraceSeconds int `json:"handoff_grace_seconds,omitempty"`
	ParkTTLSeconds      int `json:"park_ttl_seconds,omitempty"`
}

type bundleUpdateTokenInput struct {
	Token string `json:"token,omitempty"`
}

func randomBundleParkToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// SetBundleExit registers the shutdown callback used by bundle_update.commit_exit to exit cleanly so launchd respawns
// the newly swapped bundle executable without waiting for a timeout or SIGKILL.
func (r *ResidentReload) SetBundleExit(fn func()) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.bundleExit = fn
	r.mu.Unlock()
}

// BundleParked reports whether the resident node is currently parked for an external .app bundle swap.
func (r *ResidentReload) BundleParked() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bundleParked
}

// PrepareBundleUpdate drains idle headless work, writes node-restarting, announces node.restarting to connected
// managers, and parks admission until commit_exit arrives, cancel is called, or parkTTL expires.
func (r *ResidentReload) PrepareBundleUpdate(ctx context.Context, grace, parkTTL time.Duration) (string, error) {
	if r == nil {
		return "", errors.New("resident reload unavailable")
	}
	if grace < 0 {
		return "", fmt.Errorf("handoff_grace_seconds must be non-negative")
	}
	if parkTTL < 0 {
		return "", fmt.Errorf("park_ttl_seconds must be non-negative")
	}
	if grace == 0 {
		grace = defaultBundleHandoffGrace
	}
	if maxGrace := time.Duration(proto.MaxNodeUpdateHandoffGraceSeconds) * time.Second; grace > maxGrace {
		grace = maxGrace
	}
	if parkTTL == 0 {
		parkTTL = defaultBundleParkTTL
	}
	if parkTTL > maxBundleParkTTL {
		parkTTL = maxBundleParkTTL
	}

	r.bundleMu.Lock()
	defer r.bundleMu.Unlock()

	r.mu.Lock()
	if r.bundleParked {
		token := r.bundleParkToken
		if r.bundleParkTimer != nil {
			r.bundleParkTimer.Stop()
		}
		r.bundleParkGen++
		gen := r.bundleParkGen
		r.bundleParkTimer = time.AfterFunc(parkTTL, func() { r.expireBundlePark(token, gen) })
		r.mu.Unlock()
		return token, nil
	}
	if r.preparing {
		r.mu.Unlock()
		return "", errors.New("resident reload is already preparing")
	}
	r.mu.Unlock()

	r.SetGrace(grace)
	if err := r.Prepare(ctx); err != nil {
		return "", err
	}
	_ = markRestartHook()

	annCtx, cancelAnn := context.WithTimeout(ctx, 2*time.Second)
	annErr := r.Announce(annCtx)
	cancelAnn()
	if annErr != nil {
		r.CancelAnnouncement()
		r.Resume()
		return "", annErr
	}

	token, err := randomBundleParkToken()
	if err != nil {
		r.CancelAnnouncement()
		r.Resume()
		return "", err
	}

	r.mu.Lock()
	r.bundleParked = true
	r.bundleParkToken = token
	r.bundleParkGen++
	gen := r.bundleParkGen
	r.bundleParkTimer = time.AfterFunc(parkTTL, func() { r.expireBundlePark(token, gen) })
	r.mu.Unlock()
	return token, nil
}

func (r *ResidentReload) expireBundlePark(token string, gen uint64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if !r.bundleParked || r.bundleParkToken != token || r.bundleParkGen != gen {
		r.mu.Unlock()
		return
	}
	r.bundleParked = false
	r.bundleParkToken = ""
	r.bundleParkGen++
	r.bundleParkTimer = nil
	r.paused = false
	r.prepareHeadlessPaused = false
	r.mu.Unlock()

	r.CancelAnnouncement()
}

// CancelBundlePark aborts an active bundle-update park, clears restart barriers, and resumes admission.
func (r *ResidentReload) CancelBundlePark(token string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	if !r.bundleParked || (token != "" && token != r.bundleParkToken) {
		r.mu.Unlock()
		return false
	}
	r.bundleParked = false
	r.bundleParkToken = ""
	r.bundleParkGen++
	if r.bundleParkTimer != nil {
		r.bundleParkTimer.Stop()
		r.bundleParkTimer = nil
	}
	r.paused = false
	r.prepareHeadlessPaused = false
	r.mu.Unlock()

	r.CancelAnnouncement()
	return true
}

// CommitBundleExit validates park/idle state, refreshes node-restarting, and returns the graceful shutdown callback to
// invoke after the caller writes its socket acknowledgement.
func (r *ResidentReload) CommitBundleExit(token string) (func(), error) {
	if r == nil {
		return nil, errors.New("resident reload unavailable")
	}
	r.mu.Lock()
	if r.bundleParked {
		if token != "" && token != r.bundleParkToken {
			r.mu.Unlock()
			return nil, errors.New("bundle update park token mismatch")
		}
		r.bundleParked = false
		r.bundleParkToken = ""
		r.bundleParkGen++
		if r.bundleParkTimer != nil {
			r.bundleParkTimer.Stop()
			r.bundleParkTimer = nil
		}
	} else if r.preparing || r.active > 0 || len(busyAssistants()) > 0 {
		r.mu.Unlock()
		return nil, errors.New("node is busy; call bundle_update.prepare first")
	}
	r.paused = true
	r.prepareHeadlessPaused = true
	exitFn := r.bundleExit
	r.mu.Unlock()

	_ = markRestartHook()
	return exitFn, nil
}

func handleBundleSockRequest(ctx context.Context, reload *ResidentReload, req sockRequest) (resp any, postWrite func(), handled bool) {
	switch req.Kind {
	case "bundle_update.prepare":
		if reload == nil {
			return map[string]any{"ok": false, "error": "resident reload unavailable"}, nil, true
		}
		var in bundleUpdatePrepareInput
		if len(req.Input) > 0 {
			if err := json.Unmarshal(req.Input, &in); err != nil {
				return map[string]any{"ok": false, "error": "invalid bundle_update.prepare input"}, nil, true
			}
		}
		if in.HandoffGraceSeconds < 0 || in.HandoffGraceSeconds > proto.MaxNodeUpdateHandoffGraceSeconds {
			return map[string]any{"ok": false, "error": "handoff_grace_seconds out of range"}, nil, true
		}
		if in.ParkTTLSeconds < 0 || in.ParkTTLSeconds > int(maxBundleParkTTL/time.Second) {
			return map[string]any{"ok": false, "error": "park_ttl_seconds out of range"}, nil, true
		}
		token, err := reload.PrepareBundleUpdate(
			ctx,
			time.Duration(in.HandoffGraceSeconds)*time.Second,
			time.Duration(in.ParkTTLSeconds)*time.Second,
		)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil, true
		}
		return map[string]any{"ok": true, "parked": true, "token": token}, nil, true
	case "bundle_update.cancel":
		if reload == nil {
			return map[string]any{"ok": false, "error": "resident reload unavailable"}, nil, true
		}
		var in bundleUpdateTokenInput
		if len(req.Input) > 0 {
			if err := json.Unmarshal(req.Input, &in); err != nil {
				return map[string]any{"ok": false, "error": "invalid bundle_update.cancel input"}, nil, true
			}
		}
		canceled := reload.CancelBundlePark(in.Token)
		return map[string]any{"ok": true, "canceled": canceled}, nil, true
	case "bundle_update.commit_exit":
		if reload == nil {
			return map[string]any{"ok": false, "error": "resident reload unavailable"}, nil, true
		}
		var in bundleUpdateTokenInput
		if len(req.Input) > 0 {
			if err := json.Unmarshal(req.Input, &in); err != nil {
				return map[string]any{"ok": false, "error": "invalid bundle_update.commit_exit input"}, nil, true
			}
		}
		exitFn, err := reload.CommitBundleExit(in.Token)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil, true
		}
		return map[string]any{"ok": true, "exiting": true}, exitFn, true
	default:
		return nil, nil, false
	}
}

func appBundleRootForOS(goos, exe string) (string, bool) {
	if goos != "darwin" || exe == "" {
		return "", false
	}
	if !nodeupdate.InAppBundle(exe) {
		return "", false
	}
	for dir := filepath.Dir(filepath.Clean(exe)); ; {
		base := filepath.Base(dir)
		if len(base) > len(".app") && strings.HasSuffix(strings.ToLower(base), ".app") {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func (n *Node) executablePathForBundle() string {
	return cmp.Or(n.exe, n.bin)
}

func (n *Node) bundleOSName() string {
	return cmp.Or(n.bundleOS, runtime.GOOS)
}

func (n *Node) updateManagedBy() proto.UpdateManagedBy {
	if _, ok := appBundleRootForOS(n.bundleOSName(), n.executablePathForBundle()); ok {
		return proto.UpdateManagedByPersonaLinkApp
	}
	return ""
}

func (n *Node) handleTriggerBundleUpdate(ctx context.Context, params json.RawMessage) (proto.NodeUpdateTriggerBundleResult, error) {
	var p proto.NodeUpdateTriggerBundleParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return proto.NodeUpdateTriggerBundleResult{}, err
		}
	}
	channel := strings.TrimSpace(p.Channel)
	switch channel {
	case "", "stable", "beta":
	default:
		return proto.NodeUpdateTriggerBundleResult{}, fmt.Errorf("invalid bundle update channel %q", channel)
	}
	bundlePath, ok := appBundleRootForOS(n.bundleOSName(), n.executablePathForBundle())
	if !ok {
		return proto.NodeUpdateTriggerBundleResult{}, errors.New("resident node is not running inside a macOS .app bundle")
	}
	launch := n.launchBundleUpdate
	if launch == nil {
		launch = bundleUpdateLauncher
	}
	if err := launch(ctx, bundlePath, channel); err != nil {
		return proto.NodeUpdateTriggerBundleResult{}, err
	}
	return proto.NodeUpdateTriggerBundleResult{Triggered: true}, nil
}

func pidPayload() int {
	return os.Getpid()
}
