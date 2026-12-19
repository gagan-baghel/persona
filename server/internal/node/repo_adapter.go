package node

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

const (
	repoAdapterConfigEnv   = "PERSONA_REPO_ADAPTER_CONFIG"
	repoAdapterConfigFile  = "repo-adapters.json"
	repoAdapterStdoutLimit = 512 << 10
	repoAdapterTimeout     = 10
	repoAdapterMaxTimeout  = 15
)

type repoAdapterConfig struct {
	Version  int                `json:"version"`
	Adapters []repoAdapterEntry `json:"adapters"`
}

type repoAdapterEntry struct {
	ID             repositorywire.AdapterID           `json:"id"`
	Name           string                             `json:"name"`
	Hosts          []string                           `json:"hosts"`
	Command        []string                           `json:"command"`
	TimeoutSeconds int                                `json:"timeout_seconds"`
	Capabilities   []repositorywire.AdapterCapability `json:"capabilities"`
	LinkKinds      []repositorywire.LinkLabel         `json:"link_kinds"`
}

type repoAdapter struct {
	info    repositorywire.AdapterInfo
	command []string
	timeout time.Duration
}

// A registry is immutable after startup. Commands and fixed arguments are local to the registry.
type repoAdapterRegistry struct {
	dir  string
	byID map[repositorywire.AdapterID]repoAdapter
}

func loadRepoAdapterRegistry(personaHome string) (*repoAdapterRegistry, error) {
	path := os.Getenv(repoAdapterConfigEnv)
	if path == "" {
		path = filepath.Join(personaHome, repoAdapterConfigFile)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		} else if err != nil {
			return nil, errors.New("the default configuration file could not be accessed")
		}
	}
	if !externalAdapterPlatformSupported() {
		return nil, errors.New("trusted local adapter configuration is unavailable on this platform")
	}
	data, canonical, err := readExternalAdapterConfig(path)
	if err != nil {
		return nil, errors.New("the configuration file must be a trusted regular file of at most 64 KiB")
	}
	var config repoAdapterConfig
	if err := externalAdapterDecode(data, &config); err != nil {
		return nil, errors.New("invalid configuration JSON")
	}
	if config.Version != repositorywire.AdapterProtocolVersion {
		return nil, errors.New("configuration version must be 1")
	}
	if len(config.Adapters) == 0 {
		return nil, nil
	}
	reg := &repoAdapterRegistry{dir: filepath.Dir(canonical), byID: make(map[repositorywire.AdapterID]repoAdapter, len(config.Adapters))}
	hosts := make(map[string]bool)
	for i, entry := range config.Adapters {
		if _, exists := reg.byID[entry.ID]; exists || !repositorywire.IsNodeAdapterProvider(repositorywire.NodeAdapterProvider(string(entry.ID))) {
			return nil, fmt.Errorf("entry %d has an invalid or duplicate id", i+1)
		}
		adapter, err := entry.register(hosts)
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", i+1, err)
		}
		reg.byID[entry.ID] = adapter
	}
	return reg, nil
}

func (e repoAdapterEntry) register(hosts map[string]bool) (repoAdapter, error) {
	if !validRepoAdapterLabel(e.Name, 80) {
		return repoAdapter{}, errors.New("name must be a single line of 1 to 80 characters")
	}
	if len(e.Hosts) < 1 || len(e.Hosts) > 16 {
		return repoAdapter{}, errors.New("hosts must contain 1 to 16 hostnames")
	}
	for _, host := range e.Hosts {
		if hosts[host] || !repositorywire.ValidAdapterHost(host) {
			return repoAdapter{}, errors.New("hosts contains an invalid, reserved, or duplicate hostname")
		}
		hosts[host] = true
	}
	if len(e.Command) < 1 || len(e.Command) > 32 {
		return repoAdapter{}, errors.New("command must contain 1 to 32 arguments")
	}
	program, err := repoAdapterProgram(e.Command[0])
	if err != nil {
		return repoAdapter{}, errors.New("command must start with a trusted absolute executable path")
	}
	if e.TimeoutSeconds == 0 {
		e.TimeoutSeconds = repoAdapterTimeout
	}
	if e.TimeoutSeconds < 1 || e.TimeoutSeconds > repoAdapterMaxTimeout {
		return repoAdapter{}, errors.New("timeout_seconds must be between 1 and 15")
	}
	for i, capability := range e.Capabilities {
		if !capability.Valid() || slices.Contains(e.Capabilities[:i], capability) {
			return repoAdapter{}, errors.New("capabilities contains an unknown or duplicate capability")
		}
	}
	kinds := make(map[string]bool)
	for _, link := range e.LinkKinds {
		if kinds[link.Kind] || (link.Kind != "issue" && link.Kind != "pull_request") || !validRepoAdapterLabel(link.Label, 24) {
			return repoAdapter{}, errors.New("link_kinds contains an invalid or duplicate kind or label")
		}
		kinds[link.Kind] = true
	}
	return repoAdapter{
		info: repositorywire.AdapterInfo{
			ID: e.ID, Name: e.Name, Hosts: e.Hosts, State: repositorywire.AdapterAvailable,
			Capabilities: append([]repositorywire.AdapterCapability{}, e.Capabilities...),
			LinkKinds:    append([]repositorywire.LinkLabel{}, e.LinkKinds...),
		},
		command: append([]string{program}, e.Command[1:]...),
		timeout: time.Duration(e.TimeoutSeconds) * time.Second,
	}, nil
}

func validRepoAdapterLabel(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= limit && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

func repoAdapterProgram(path string) (string, error) {
	program, err := externalAdapterTrustedPath(path, true, true)
	if err != nil {
		return "", err
	}
	// A sticky temporary directory can be an ancestor of a trusted installation.
	parent, err := os.Stat(filepath.Dir(program))
	if err != nil || parent.Mode().Perm()&0o002 != 0 {
		return "", errors.New("the executable directory is untrusted")
	}
	return program, nil
}

func (r *repoAdapterRegistry) Available() bool { return r != nil && len(r.byID) > 0 }

func init() {
	nodeRPC(repositorywire.MethodRepoAdapterInventory, (*Node).repoAdapterInventory)
	nodeRPC(repositorywire.MethodRepoAdapterCall, (*Node).repoAdapterCall)
}

func (n *Node) repoAdapterInventory(context.Context, struct{}) (repositorywire.AdapterInventoryResponse, error) {
	result := repositorywire.AdapterInventoryResponse{Adapters: []repositorywire.AdapterInfo{}}
	if n.repoAdapters.Available() {
		for _, entry := range n.repoAdapters.byID {
			result.Adapters = append(result.Adapters, entry.info)
		}
		slices.SortFunc(result.Adapters, func(a, b repositorywire.AdapterInfo) int { return cmp.Compare(a.ID, b.ID) })
	}
	return result, nil
}

func (n *Node) repoAdapterCall(ctx context.Context, req repositorywire.AdapterCallRequest) (repositorywire.AdapterCallResponse, error) {
	return n.repoAdapters.call(ctx, req), nil
}

func (r *repoAdapterRegistry) call(ctx context.Context, req repositorywire.AdapterCallRequest) repositorywire.AdapterCallResponse {
	if r == nil {
		return repoAdapterError(repositorywire.AdapterErrorNotFound, "Repository adapter is not registered.")
	}
	entry, found := r.byID[req.AdapterID]
	if !found {
		return repoAdapterError(repositorywire.AdapterErrorNotFound, "Repository adapter is not registered.")
	}
	if !entry.info.Allows(req.Op) {
		return repoAdapterError(repositorywire.AdapterErrorUnsupported, "The repository adapter does not support this operation.")
	}
	if !repositorywire.AdapterObject(req.Params) {
		return repoAdapterError(repositorywire.AdapterErrorInvalidParams, "Repository adapter params must be a JSON object.")
	}
	input, err := json.Marshal(repositorywire.AdapterCommandRequest{
		Version: repositorywire.AdapterProtocolVersion, Op: req.Op, Params: req.Params,
	})
	if err != nil {
		return repoAdapterError(repositorywire.AdapterErrorInvalidParams, "Invalid repository adapter params.")
	}
	return entry.run(ctx, r.dir, req, input)
}

func (a repoAdapter) run(parent context.Context, dir string, req repositorywire.AdapterCallRequest, input []byte) repositorywire.AdapterCallResponse {
	failed := func(message string) repositorywire.AdapterCallResponse {
		return repoAdapterError(repositorywire.AdapterErrorFailed, message)
	}
	program := a.command[0]
	if current, err := repoAdapterProgram(program); err != nil || current != program {
		return failed("Repository adapter executable is unavailable.")
	}
	ctx, cancel := context.WithTimeout(parent, a.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, a.command[1:]...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(append(input, '\n'))
	cmd.SysProcAttr = osproc.GroupAttr()
	cmd.Cancel = func() error { return osproc.StopGroup(cmd.Process.Pid, true) }
	cmd.WaitDelay = externalAdapterPipeGrace
	stdout := &externalAdapterBuffer{limit: repoAdapterStdoutLimit, cancel: cancel}
	stderr := &externalAdapterBuffer{limit: externalAdapterStderrLimit}
	defer func() { clear(stderr.data) }()
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return failed("Repository adapter could not start.")
	}
	err := cmd.Wait()
	swept := osproc.SweepGroup(cmd.Process.Pid, externalAdapterGroupSweep)
	switch {
	case stdout.overflow:
		return failed("Repository adapter exceeded its output limit.")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return failed("Repository adapter timed out.")
	case ctx.Err() != nil:
		return failed("Repository adapter call was canceled.")
	case err != nil || !swept:
		return failed("Repository adapter process failed.")
	}

	var envelope struct {
		OK    *bool                         `json:"ok"`
		Data  repositorywire.AdapterPayload `json:"data"`
		Error *repositorywire.AdapterError  `json:"error"`
	}
	if externalAdapterDecode(stdout.data, &envelope) != nil || envelope.OK == nil {
		return failed("Repository adapter returned an invalid response.")
	}
	if !*envelope.OK {
		if len(envelope.Data) != 0 || envelope.Error == nil || !envelope.Error.Code.Valid() {
			return failed("Repository adapter returned an invalid error.")
		}
		message := envelope.Error.Message
		for _, arg := range a.command {
			if filepath.IsAbs(arg) {
				message = strings.ReplaceAll(message, arg, "<adapter>")
			}
		}
		return repoAdapterError(envelope.Error.Code, repositorywire.OneLine(message, 256))
	}
	if envelope.Error != nil {
		return failed("Repository adapter returned an invalid response.")
	}
	data, err := repositorywire.CheckAdapterData(a.info, req, envelope.Data)
	if err != nil {
		return failed("Repository adapter returned invalid operation data.")
	}
	return repositorywire.AdapterCallResponse{OK: true, Data: data}
}

func repoAdapterError(code repositorywire.AdapterErrorCode, message string) repositorywire.AdapterCallResponse {
	return repositorywire.AdapterCallResponse{Error: &repositorywire.AdapterError{Code: code, Message: message}}
}
