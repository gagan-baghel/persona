// Package launchhook implements the optional, product-neutral external
// launch-exec hook (PERSONA_LAUNCH_EXEC_HOOK) invoked by `personad launch` and
// `personad codex-start` immediately before exec, and the book of where the login
// shell found each agent CLI to launch (agent_executable.go).
//
//persona:layer application
package launchhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	// EnvVar configures the absolute path to an external launch-exec hook executable.
	// Unset, empty, or "off"/"0"/"false"/"no" disables the hook with zero side effects.
	EnvVar = "PERSONA_LAUNCH_EXEC_HOOK"
	// TimeoutEnvVar optionally overrides the hook execution timeout (positive Go duration up to 60s).
	TimeoutEnvVar = "PERSONA_LAUNCH_EXEC_HOOK_TIMEOUT"

	defaultTimeout = 10 * time.Second
	maxTimeout     = 60 * time.Second
	maxStdoutBytes = 1 << 20 // 1 MiB
	maxStderrBytes = 4 << 10 // 4 KiB
)

var (
	hookGOOS = runtime.GOOS
	envKeyRe = lazyre.New(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type hookRequest struct {
	Version  int               `json:"version"`
	Where    string            `json:"where"`
	Agent    string            `json:"agent"`
	Launcher string            `json:"launcher,omitempty"`
	Exe      string            `json:"exe"`
	Argv     []string          `json:"argv"`
	Cwd      string            `json:"cwd"`
	Home     string            `json:"home"`
	DataDir  string            `json:"data_dir"`
	OS       string            `json:"os"`
	Env      map[string]string `json:"env"`
}

type hookResponse struct {
	Action   string            `json:"action"`
	Exe      string            `json:"exe,omitempty"`
	Argv     []string          `json:"argv,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	EnvSet   map[string]string `json:"env_set,omitempty"`
	EnvUnset []string          `json:"env_unset,omitempty"`
	Reason   string            `json:"reason,omitempty"`
}

func lookupEnv(env []string, key string) (string, bool) {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v, true
		}
	}
	return os.LookupEnv(key)
}

// Path returns the configured launch-exec hook path, or "" when disabled.
func Path(env []string) string {
	v, ok := lookupEnv(env, EnvVar)
	if !ok {
		return ""
	}
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "", "0", "off", "false", "no":
		return ""
	}
	return v
}

// Configured reports whether PERSONA_LAUNCH_EXEC_HOOK is active in env (falling back to the process environment).
func Configured(env []string) bool {
	return Path(env) != ""
}

// CommandPrefix propagates PERSONA_LAUNCH_EXEC_HOOK (and its optional timeout) from the node process into shell
// commands typed into agent panes and herdr resume_argv. Empty when disabled.
func CommandPrefix(q func(string) string) string {
	path := Path(nil)
	if path == "" {
		return ""
	}
	prefix := EnvVar + "=" + q(path) + " "
	if raw, ok := os.LookupEnv(TimeoutEnvVar); ok && strings.TrimSpace(raw) != "" {
		prefix += TimeoutEnvVar + "=" + q(strings.TrimSpace(raw)) + " "
	}
	return prefix
}

// RefuseBareResumeArgv is a short, apostrophe-free resume command reported to herdr when PERSONA_LAUNCH_EXEC_HOOK is
// active and a hooked resume command cannot be constructed, preventing bare `claude --resume` on restore.
func RefuseBareResumeArgv() []string {
	return []string{"eval", `printf "%s\n" "persona: refusing bare agent resume while ` + EnvVar + ` is active" >&2; false`}
}

func hookTimeout(env []string) (time.Duration, error) {
	v, ok := lookupEnv(env, TimeoutEnvVar)
	if !ok || strings.TrimSpace(v) == "" {
		return defaultTimeout, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil || d <= 0 || d > maxTimeout {
		return 0, fmt.Errorf("%s must be a positive duration up to %s, got %q", TimeoutEnvVar, maxTimeout, v)
	}
	return d, nil
}

func envSliceToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			if _, exists := m[k]; !exists {
				m[k] = v
			}
		}
	}
	return m
}

func withoutKeys(env, drop []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && slices.Contains(drop, k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func validateExecutable(path string) error {
	if path == "" || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
		return fmt.Errorf("launch exec hook path must be an absolute path: %q", path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("launch exec hook unavailable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("launch exec hook must be a regular executable file (not a symlink or directory): %s", path)
	}
	perm := info.Mode().Perm()
	if perm&0o111 == 0 {
		return fmt.Errorf("launch exec hook is not executable: %s", path)
	}
	if perm&0o022 != 0 {
		return fmt.Errorf("launch exec hook must not be group- or world-writable: %s", path)
	}
	if !trustedOwner(info) {
		return fmt.Errorf("launch exec hook must be owned by root or the current user: %s", path)
	}
	parent := filepath.Dir(path)
	if err := checkAncestors(parent, false); err != nil {
		return err
	}
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("launch exec hook parent directory cannot be resolved: %w", err)
	}
	return checkAncestors(realParent, true)
}

func checkAncestors(dir string, strict bool) error {
	for cur, direct := filepath.Clean(dir), true; ; cur, direct = filepath.Dir(cur), false {
		info, err := os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("launch exec hook ancestor unavailable: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if strict {
				return fmt.Errorf("launch exec hook resolved ancestor is a symlink: %s", cur)
			}
			next := filepath.Dir(cur)
			if next == cur {
				return nil
			}
			continue
		}
		if !info.IsDir() {
			return fmt.Errorf("launch exec hook ancestor is not a directory: %s", cur)
		}
		if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("launch exec hook ancestor is writable by other users: %s", cur)
		}
		if strict && direct && !trustedOwner(info) {
			return fmt.Errorf("launch exec hook parent directory must be owned by root or the current user: %s", cur)
		}
		next := filepath.Dir(cur)
		if next == cur {
			return nil
		}
	}
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.buf.Len() < b.limit {
		rem := b.limit - b.buf.Len()
		if len(p) > rem {
			b.buf.Write(p[:rem])
			b.overflow = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.overflow = true
	}
	return n, nil
}

func runHookProcess(ctx context.Context, hookPath string, input []byte, timeout time.Duration) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command(hookPath)
	setSysProcAttr(cmd)
	cmd.Stdin = bytes.NewReader(input)
	stdout := &limitedBuffer{limit: maxStdoutBytes}
	stderr := &limitedBuffer{limit: maxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("launch exec hook start failed: %w", err)
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-hctx.Done():
		if cmd.Process != nil {
			killProcessGroup(cmd.Process.Pid)
		}
		<-done
		if errors.Is(hctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("launch exec hook timed out after %s", timeout)
		}
		return nil, fmt.Errorf("launch exec hook canceled: %w", hctx.Err())
	}
	if waitErr != nil {
		msg := firstLine(stderr.buf.String())
		if msg != "" {
			return nil, fmt.Errorf("launch exec hook failed (%v): %s", waitErr, msg)
		}
		return nil, fmt.Errorf("launch exec hook failed: %w", waitErr)
	}
	if stdout.overflow {
		return nil, fmt.Errorf("launch exec hook stdout exceeded %d bytes", maxStdoutBytes)
	}
	return stdout.buf.Bytes(), nil
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			if len(t) > 240 {
				return t[:240]
			}
			return t
		}
	}
	return ""
}

func decodeResponse(raw []byte) (hookResponse, error) {
	var resp hookResponse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&resp); err != nil {
		return hookResponse{}, fmt.Errorf("launch exec hook returned invalid JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return hookResponse{}, errors.New("launch exec hook returned trailing data after JSON response")
	}
	return resp, nil
}

func validateEnvKey(k string) error {
	if !envKeyRe.MatchString(k) {
		return fmt.Errorf("launch exec hook returned invalid environment key %q", k)
	}
	return nil
}

func validateEnvValue(k, v string) error {
	if strings.ContainsRune(v, 0) {
		return fmt.Errorf("launch exec hook returned NUL byte in environment key %q", k)
	}
	return nil
}

// Apply runs the configured external launch-exec hook, if any.
// When unconfigured (default), it returns (exe, argv, env, false, nil) with no side effects on any platform.
// When configured, any error (non-Linux OS, untrusted executable, timeout, non-zero exit, invalid JSON, deny)
// fails closed and returns a non-nil error.
func Apply(ctx context.Context, where, agent, launcher, exe string, argv, env []string, cwd, home, dataDir string) (outExe string, outArgv, outEnv []string, wrapped bool, err error) {
	hookPath := Path(env)
	if hookPath == "" {
		return exe, argv, env, false, nil
	}
	if hookGOOS != "linux" {
		return "", nil, nil, false, fmt.Errorf("launch exec hook requires linux (current os: %s); unset %s to run without it", hookGOOS, EnvVar)
	}
	timeout, err := hookTimeout(env)
	if err != nil {
		return "", nil, nil, false, err
	}
	if err := validateExecutable(hookPath); err != nil {
		return "", nil, nil, false, err
	}
	req := hookRequest{
		Version:  1,
		Where:    where,
		Agent:    agent,
		Launcher: launcher,
		Exe:      exe,
		Argv:     argv,
		Cwd:      cwd,
		Home:     home,
		DataDir:  dataDir,
		OS:       hookGOOS,
		Env:      envSliceToMap(env),
	}
	input, err := json.Marshal(req)
	if err != nil {
		return "", nil, nil, false, fmt.Errorf("launch exec hook marshal request: %w", err)
	}
	stdout, err := runHookProcess(ctx, hookPath, input, timeout)
	if err != nil {
		return "", nil, nil, false, err
	}
	resp, err := decodeResponse(stdout)
	if err != nil {
		return "", nil, nil, false, err
	}
	switch resp.Action {
	case "passthrough":
		if resp.Exe != "" || len(resp.Argv) > 0 || resp.Env != nil || len(resp.EnvSet) > 0 || len(resp.EnvUnset) > 0 {
			return "", nil, nil, false, errors.New("launch exec hook passthrough response must not set exe, argv, or env fields")
		}
		return exe, argv, env, false, nil
	case "deny":
		reason := firstLine(resp.Reason)
		if reason == "" {
			reason = "denied by launch exec hook"
		}
		return "", nil, nil, false, fmt.Errorf("launch exec hook denied launch: %s", reason)
	case "wrap":
		if resp.Exe == "" || !filepath.IsAbs(resp.Exe) || strings.ContainsRune(resp.Exe, 0) {
			return "", nil, nil, false, fmt.Errorf("launch exec hook wrap response requires an absolute exe path, got %q", resp.Exe)
		}
		if len(resp.Argv) == 0 {
			return "", nil, nil, false, errors.New("launch exec hook wrap response requires non-empty argv")
		}
		for _, a := range resp.Argv {
			if strings.ContainsRune(a, 0) {
				return "", nil, nil, false, errors.New("launch exec hook wrap response argv contains NUL byte")
			}
		}
		if resp.Env != nil && (len(resp.EnvSet) > 0 || len(resp.EnvUnset) > 0) {
			return "", nil, nil, false, errors.New("launch exec hook wrap response cannot combine env with env_set/env_unset")
		}
		if resp.Env != nil {
			keys := make([]string, 0, len(resp.Env))
			for k, v := range resp.Env {
				if err := validateEnvKey(k); err != nil {
					return "", nil, nil, false, err
				}
				if err := validateEnvValue(k, v); err != nil {
					return "", nil, nil, false, err
				}
				keys = append(keys, k)
			}
			sort.Strings(keys)
			outEnv = make([]string, 0, len(keys))
			for _, k := range keys {
				if k == EnvVar || k == TimeoutEnvVar {
					continue
				}
				outEnv = append(outEnv, k+"="+resp.Env[k])
			}
		} else {
			drop := make([]string, 0, len(resp.EnvUnset)+len(resp.EnvSet)+2)
			for _, k := range resp.EnvUnset {
				if err := validateEnvKey(k); err != nil {
					return "", nil, nil, false, err
				}
				drop = append(drop, k)
			}
			setKeys := make([]string, 0, len(resp.EnvSet))
			for k, v := range resp.EnvSet {
				if err := validateEnvKey(k); err != nil {
					return "", nil, nil, false, err
				}
				if err := validateEnvValue(k, v); err != nil {
					return "", nil, nil, false, err
				}
				drop = append(drop, k)
				setKeys = append(setKeys, k)
			}
			drop = append(drop, EnvVar, TimeoutEnvVar)
			outEnv = withoutKeys(env, drop)
			sort.Strings(setKeys)
			for _, k := range setKeys {
				if k == EnvVar || k == TimeoutEnvVar {
					continue
				}
				outEnv = append(outEnv, k+"="+resp.EnvSet[k])
			}
		}
		return resp.Exe, slices.Clone(resp.Argv), outEnv, true, nil
	default:
		return "", nil, nil, false, fmt.Errorf("launch exec hook returned unsupported action %q", resp.Action)
	}
}
