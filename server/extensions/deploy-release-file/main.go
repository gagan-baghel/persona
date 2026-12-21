// Package deployreleasefile is a reference deployment_verifiers extension that verifies live
// deployments by reading a local JSON release ledger file.
//
//persona:layer application
package deployreleasefile

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

const (
	extensionID      = "deploy-release-file"
	extensionVersion = "0.1.0"
	contributionID   = "release-file"
)

// Manifest is the embedded extension manifest.
//
//go:embed manifest.json
var Manifest []byte

type config struct {
	LedgerPath string `json:"ledger_path"`
}

type releaseEntry struct {
	Environment     string   `json:"environment"`
	Repository      string   `json:"repository"`
	RunningCommit   string   `json:"running_commit"`
	RunningVersion  string   `json:"running_version,omitempty"`
	IncludedCommits []string `json:"included_commits,omitempty"`
	TargetURL       string   `json:"target_url,omitempty"`
}

type ledgerDoc struct {
	Releases []releaseEntry `json:"releases"`
}

// Verifier reads a release ledger file on each deploy.check request.
type Verifier struct {
	mu         sync.RWMutex
	ledgerPath string
	now        func() time.Time
}

// NewVerifier creates a Verifier reading from ledgerPath.
func NewVerifier(ledgerPath string) *Verifier {
	return &Verifier{ledgerPath: ledgerPath, now: time.Now}
}

// Check answers deploy.check from the configured JSON release ledger.
func (v *Verifier) Check(_ context.Context, p wire.DeployCheckParams) (wire.DeployCheckResult, error) {
	v.mu.RLock()
	path := strings.TrimSpace(v.ledgerPath)
	v.mu.RUnlock()
	if path == "" {
		return wire.DeployCheckResult{
			State:     wire.DeployStateUnknown,
			CheckedAt: v.now().UTC(),
			Detail:    "release ledger path is not configured",
		}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return wire.DeployCheckResult{}, &ext.Error{Code: wire.DeployErrorCodeNotFound, Message: "release ledger not found"}
		}
		return wire.DeployCheckResult{}, &ext.Error{Code: wire.DeployErrorCodeFailed, Message: "cannot read release ledger"}
	}
	var ledger ledgerDoc
	if err := json.Unmarshal(raw, &ledger); err != nil {
		return wire.DeployCheckResult{}, &ext.Error{Code: wire.DeployErrorCodeFailed, Message: "invalid release ledger json"}
	}
	for _, entry := range ledger.Releases {
		if entry.Environment != p.Environment || entry.Repository != p.Repository {
			continue
		}
		runningCommit := strings.ToLower(strings.TrimSpace(entry.RunningCommit))
		runningVersion := strings.TrimSpace(entry.RunningVersion)
		if runningCommit == "" && runningVersion == "" {
			return wire.DeployCheckResult{
				State:     wire.DeployStateUnknown,
				CheckedAt: v.now().UTC(),
				Detail:    "release entry missing running commit and version",
				TargetURL: entry.TargetURL,
			}, nil
		}
		targetCommit := strings.ToLower(p.Commit)
		included := runningCommit == targetCommit || slices.Contains(entry.IncludedCommits, targetCommit)
		if included {
			return wire.DeployCheckResult{
				State:          wire.DeployStateIn,
				RunningCommit:  runningCommit,
				RunningVersion: runningVersion,
				CheckedAt:      v.now().UTC(),
				Detail:         "commit recorded in release ledger",
				TargetURL:      entry.TargetURL,
			}, nil
		}
		return wire.DeployCheckResult{
			State:          wire.DeployStateOut,
			RunningCommit:  runningCommit,
			RunningVersion: runningVersion,
			CheckedAt:      v.now().UTC(),
			Detail:         "commit not yet in release ledger",
			TargetURL:      entry.TargetURL,
		}, nil
	}
	return wire.DeployCheckResult{
		State:     wire.DeployStateUnverified,
		CheckedAt: v.now().UTC(),
		Detail:    "repository not tracked in release ledger",
	}, nil
}

// Program wires the deploy.check handler under ext.DeployNamespace.
func Program(v *Verifier) ext.Program {
	if v == nil {
		v = NewVerifier("")
	}
	return ext.Program{
		ID:       extensionID,
		Version:  extensionVersion,
		Manifest: Manifest,
		Init: func(_ context.Context, init *ext.Init, _ *ext.Hub) (map[string]any, error) {
			if init != nil {
				var cfg config
				if err := init.Config(&cfg); err == nil && cfg.LedgerPath != "" {
					v.mu.Lock()
					v.ledgerPath = cfg.LedgerPath
					v.mu.Unlock()
				}
			}
			return nil, nil
		},
		Namespaces: map[string]ext.Handler{
			ext.DeployNamespace: ext.Methods{
				"check": ext.Method(v.Check),
			}.For(contributionID),
		},
	}
}

// Serve runs the stdio extension loop until EOF.
func Serve(ctx context.Context, in io.Reader, out io.Writer, v *Verifier) error {
	if err := ext.Serve(ctx, in, out, Program(v)); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
