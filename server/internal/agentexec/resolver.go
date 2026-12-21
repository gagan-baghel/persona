package agentexec

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// LaunchPurpose selects a route independently for each use of a launcher.
type LaunchPurpose uint8

const (
	InteractiveSession LaunchPurpose = iota + 1
	HostedAssistant
	ModelInvocation
	ModelDiscovery
	HealthProbe
	ResumeSession
)

type LaunchRequest struct {
	Purpose  LaunchPurpose
	Launcher proto.Launcher
	Previous Binding // required only for ResumeSession
}

// LaunchPlan selects the adapter. The adapter still owns command construction.
type LaunchPlan struct {
	LaunchRequest
	Adapter AdapterKey
}

type Resolver interface {
	Resolve(context.Context, LaunchRequest) (LaunchPlan, error)
}

var ErrUnknownLauncher = errors.New("agentexec: unknown launcher")

// Rules leaves machine-specific discovery to the caller. Lookup matches a
// known launcher for this purpose. Only a miss may invoke the optional Probe.
// Neither the name nor an empty Launcher.Agent implies a default family.
type Rules struct {
	Lookup func(LaunchPurpose, proto.Launcher) (AdapterKey, bool)
	Probe  func(context.Context, LaunchPurpose, proto.Launcher) (AdapterKey, error)
}

func (r Rules) Resolve(ctx context.Context, req LaunchRequest) (LaunchPlan, error) {
	if strings.TrimSpace(req.Launcher.Name) == "" {
		return LaunchPlan{}, ErrUnknownLauncher
	}
	key, err := r.selectAdapter(ctx, req)
	if err != nil {
		return LaunchPlan{}, err
	}
	if !key.valid() {
		return LaunchPlan{}, errors.New("agentexec: incomplete adapter key")
	}
	return LaunchPlan{LaunchRequest: req, Adapter: key}, nil
}

func (r Rules) selectAdapter(ctx context.Context, req LaunchRequest) (AdapterKey, error) {
	switch req.Purpose {
	case ResumeSession:
		// Never reroute an existing session through a newly discovered alias.
		old := req.Previous
		if old.SessionID == "" || old.Launcher != req.Launcher.Name {
			return AdapterKey{}, errors.New("agentexec: resume requires a matching session binding")
		}
		return old.Adapter, nil
	case InteractiveSession, HostedAssistant, ModelInvocation, ModelDiscovery, HealthProbe:
	default:
		return AdapterKey{}, fmt.Errorf("agentexec: invalid launch purpose %d", req.Purpose)
	}
	if req.Previous != (Binding{}) {
		return AdapterKey{}, errors.New("agentexec: only resume accepts a previous binding")
	}
	if req.Launcher.RemoteAgent && (req.Purpose == HostedAssistant || req.Purpose == ModelInvocation) {
		return AdapterKey{}, errors.New("agentexec: a remote agent launcher requires a terminal session")
	}
	if r.Lookup != nil {
		if key, found := r.Lookup(req.Purpose, req.Launcher); found {
			return key, nil
		}
	}
	if r.Probe == nil {
		return AdapterKey{}, ErrUnknownLauncher
	}
	return r.Probe(ctx, req.Purpose, req.Launcher)
}
