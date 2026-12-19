// Package nodesign reports the running node program's Mac code-signing state (Probe). The signer it reads the setting
// for is update.MacSigner (#26841).
package nodesign

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/update"
)

// Probe reports the Mac code-signing state of the running node program for node.info (#21415). A self-built hub
// that redeploys a Linux-built darwin node ships the Go linker's ad-hoc signature (identifier a.out, cdhash
// requirement), so every update resets the TCC privacy grants the owner gave; node-signing.json plus a keychain
// certificate makes every build meet one stable designated requirement.
//
// It returns nil off macOS (node.info omits the signing field then). The returned DTO is the wire contract shape in
// proto; the parsing helpers below stay package-private so this library has no exported-field record (the domain
// ratchet counts them per package; the setting's record is update.MacSignConfig).
func Probe(ctx context.Context, executable string) *proto.NodeSigning {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return probe(ctx, probeOptions{Executable: executable})
}

// ProbeRunner runs one signing-related command with a bounded timeout; command is the absolute tool path. Tests
// inject a scripted runner through probeOptions.
type ProbeRunner func(ctx context.Context, timeout time.Duration, command string, args ...string) ([]byte, error)

// probeOptions tunes the detector for tests and for callers that know the running program path.
type probeOptions struct {
	// Executable is the running node program file (Node.Executable). Empty skips the signature inspection.
	Executable string
	// ConfigPath is the node-signing.json path; empty uses update.MacSignPath() (~/.persona/node-signing.json).
	ConfigPath string
	// Runner runs the security/codesign commands. Nil uses the real /usr/bin tools with bounded timeouts.
	Runner ProbeRunner
}

const (
	identityProbeTimeout  = 10 * time.Second
	signatureProbeTimeout = 15 * time.Second
)

var (
	// securityIdentityLine matches `  1) <40 hex> "Apple Development: ... (TEAMID)"`.
	securityIdentityLine = lazyre.New(`^\s*\d+\)\s+([0-9A-Fa-f]{40})\s+"([^"]+)"`)
	// codesignIdentifier matches `Identifier=a.out` (codesign -dv prints key=value; the fixed identifier is
	// com.nwverse.* for a configured signer).
	codesignIdentifier = lazyre.New(`(?m)^Identifier[=:]\s*(.+?)\s*$`)
	// codesignSignature matches `Signature=adhoc` for a linker/ad-hoc signature.
	codesignSignature = lazyre.New(`(?m)^Signature[=:]\s*(.+?)\s*$`)
	// codesignFlags carries the CodeDirectory flags line, e.g. `flags=0x20002(adhoc,linker-signed)`.
	codesignFlags = lazyre.New(`flags=0x[0-9a-fA-F]+\(([^)]*)\)`)
)

// probe is the platform-independent core so the parsing and decision logic is testable on every host.
func probe(ctx context.Context, opts probeOptions) *proto.NodeSigning {
	st := &proto.NodeSigning{Available: true}
	runner := opts.Runner
	if runner == nil {
		runner = runProbeCommand
	}
	configPath := opts.ConfigPath
	if configPath == "" {
		configPath = update.MacSignPath()
	}
	cfg, err := update.LoadMacSign(configPath)
	switch {
	case err == nil && cfg.Identity != "":
		st.Configured = true
	case err != nil:
		st.Reason = joinReason(st.Reason, fmt.Sprintf("node signing setting unreadable: %v", err))
	}

	ids, idErr := findIdentities(ctx, runner)
	if idErr != nil {
		st.Reason = joinReason(st.Reason, idErr.Error())
	} else {
		st.Identities = ids
	}

	if opts.Executable != "" {
		info, sigErr := inspectSignature(ctx, runner, opts.Executable)
		switch {
		case sigErr != nil:
			st.Reason = joinReason(st.Reason, sigErr.Error())
		default:
			st.AdHoc = info.AdHoc
		}
	}

	st.Suggest = !st.Configured && st.AdHoc && len(st.Identities) > 0
	return st
}

// findIdentities parses `security find-identity -v -p codesigning` into the usable signing identities.
func findIdentities(ctx context.Context, runner ProbeRunner) ([]proto.NodeSigningIdentity, error) {
	out, err := runner(ctx, identityProbeTimeout, "/usr/bin/security", "find-identity", "-v", "-p", "codesigning")
	if err != nil {
		// security exits non-zero when the keychain query fails (missing tool, timeout, locked keychain); a healthy
		// machine with no identity prints "0 valid identities found" and exits 0.
		if ctx.Err() != nil {
			return nil, fmt.Errorf("list codesigning identities: %w", ctx.Err())
		}
		return nil, fmt.Errorf("list codesigning identities: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return parseIdentities(string(out)), nil
}

// parseIdentities extracts identity fingerprints and names from find-identity output.
func parseIdentities(text string) []proto.NodeSigningIdentity {
	var ids []proto.NodeSigningIdentity
	for _, line := range strings.Split(text, "\n") {
		m := securityIdentityLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ids = append(ids, proto.NodeSigningIdentity{SHA1: strings.ToUpper(m[1]), Name: m[2]})
	}
	return ids
}

// signatureInfo is the subset of `codesign -dv` output the suggestion decision needs.
type signatureInfo struct {
	Identifier string
	AdHoc      bool
}

// inspectSignature reads the designated signature of path and reports whether it is ad-hoc/linker-signed.
func inspectSignature(ctx context.Context, runner ProbeRunner, path string) (signatureInfo, error) {
	out, err := runner(ctx, signatureProbeTimeout, "/usr/bin/codesign", "-dv", path)
	if err != nil {
		if ctx.Err() != nil {
			return signatureInfo{}, fmt.Errorf("inspect signature of %s: %w", path, ctx.Err())
		}
		return signatureInfo{}, fmt.Errorf("inspect signature of %s: %s: %w", path, strings.TrimSpace(string(out)), err)
	}
	return parseSignature(string(out)), nil
}

// parseSignature classifies codesign -dv output. A Go linker build prints Identifier=a.out and
// flags=...(adhoc,linker-signed) with Signature=adhoc; a certificate-signed node carries its com.nwverse.*
// identifier and an Authority/TeamIdentifier instead.
func parseSignature(text string) signatureInfo {
	info := signatureInfo{}
	if m := codesignIdentifier.FindStringSubmatch(text); m != nil {
		info.Identifier = strings.TrimSpace(m[1])
	}
	if m := codesignSignature.FindStringSubmatch(text); m != nil && strings.EqualFold(strings.TrimSpace(m[1]), "adhoc") {
		info.AdHoc = true
	}
	if m := codesignFlags.FindStringSubmatch(text); m != nil {
		flags := strings.ToLower(m[1])
		if strings.Contains(flags, "adhoc") || strings.Contains(flags, "linker-signed") {
			info.AdHoc = true
		}
	}
	// The linker-signed ad-hoc build names the generic a.out identifier even before the flags line.
	if info.Identifier == "a.out" {
		info.AdHoc = true
	}
	return info
}

func runProbeCommand(ctx context.Context, timeout time.Duration, command string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("did not finish in %s: %w", timeout, context.DeadlineExceeded)
	}
	return out, err
}

func joinReason(a, b string) string {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "; " + b
	}
}
