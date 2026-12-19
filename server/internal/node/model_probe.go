package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

var modelProbeCache = struct {
	sync.Mutex
	results map[string]modelProbeResult
}{results: map[string]modelProbeResult{}}

type modelProbeResult struct {
	at    time.Time
	agent string
	err   error
}

// launcherModelCheck verifies argument forwarding without contacting a model API.
// A fixed --model flag must not silently win over the user's purpose-specific choice.
func (n *Node) launcherModelCheck(ctx context.Context, name, model string) (string, error) {
	if err := (modelExecution{Model: model}).check(name); err != nil {
		return "", err
	}
	if proto.IsExternalLauncher(name) {
		if n.external != nil {
			if target, ok := n.external.lookup(name); ok {
				for _, candidate := range target.Models {
					if candidate.ID == model {
						return "claude", nil
					}
				}
				return "", externalRefusal(ctx, "adapter_model_not_found")
			}
		}
		return "", externalRefusal(ctx, "adapter_target_not_found")
	}
	// A runtime's launcher first: where ctx's start host is an engine that runs only its own launchers, its provider
	// of the name runs whatever else has it (#8140); elsewhere a runtime never has a managed or a shell launcher's name.
	if res, ok := n.runtimeLauncherModelsIn(ctx, name); ok {
		return res.Agent, nil
	}
	if m, managed := n.managedLauncher(name); managed {
		return m.AgentType(), nil
	}
	if _, ok := n.codexLauncher(ctx, name); ok {
		return "codex", nil
	}
	key := n.home + "\x00" + name + "\x00" + model
	modelProbeCache.Lock()
	cached, ok := modelProbeCache.results[key]
	modelProbeCache.Unlock()
	if ok && time.Since(cached.at) < 10*time.Minute {
		return cached.agent, cached.err
	}
	probe, err := n.keptProbe(ctx, name, "--model", model) // kept and renewed with the message's other probes (#9097)
	if err != nil {
		return "", fmt.Errorf("launcher %q probe did not answer; refusing to start a session: %w", name, err)
	}
	agent := probe.Agent
	err = forwardedModel(probe, model)
	modelProbeCache.Lock()
	if len(modelProbeCache.results) > 256 {
		modelProbeCache.results = map[string]modelProbeResult{}
	}
	modelProbeCache.results[key] = modelProbeResult{at: time.Now(), agent: agent, err: err}
	modelProbeCache.Unlock()
	return agent, err
}

func forwardedModel(probe Probe, model string) error {
	if probe.Agent == "codex" {
		return nil
	} // app-server's thread/turn fields override the launcher's CLI default.
	matches := 0
	for i, arg := range probe.Args {
		if arg == "--model" || arg == "-m" {
			if i+1 < len(probe.Args) && probe.Args[i+1] == model {
				matches++
			} else {
				return errors.New("启动器固定了模型参数，不能覆盖具体模型")
			}
		}
		if strings.HasPrefix(arg, "--model=") {
			if strings.TrimPrefix(arg, "--model=") == model {
				matches++
			} else {
				return errors.New("启动器固定了模型参数，不能覆盖具体模型")
			}
		}
	}
	// Every model flag names the model asked for: a wrapper that pins that model and also forwards its arguments
	// passes it twice, and claude runs it either way (#6205). None at all is a launcher that dropped it.
	if matches == 0 {
		return errors.New("启动器没有可靠转发模型参数，请在模型供应商中修正它")
	}
	return nil
}
