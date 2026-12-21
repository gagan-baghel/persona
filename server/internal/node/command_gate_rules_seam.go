package node

import (
	"github.com/nwverse/persona/server/internal/node/secgate/cmdrules"
	"github.com/nwverse/persona/server/internal/proto"
)

// This file is the node-root seam for the command-gate rule engine. The engine itself lives
// in secgate/cmdrules; the large white-box rule suite stays in package node (its hand-written
// POSIX fixture count is pinned by the node fake-tools ratchet, which this refactor does not
// edit), so these two unexported shapes and matchCommandGateRules preserve its exact call
// surface and delegate every decision to the extracted engine.

type commandGateRuleRequest struct {
	rawCommand      string
	analysisCommand string
	cwd             string
	home            string
	pathEnv         string
	permissionMode  string
	// allowEligible reports whether the surrounding gate permits any custom allow rule to apply.
	allowEligible bool
	// secretCheck optionally flags sensitive/credential paths.
	secretCheck func(rawPath, cwd string) bool
}

type customRuleVerdict struct {
	rule         proto.CommandGateRule
	action       proto.CommandGateAction
	conservative bool
}

func matchCommandGateRules(rules []proto.CommandGateRule, req commandGateRuleRequest) (customRuleVerdict, bool) {
	v, ok := cmdrules.Match(rules, cmdrules.NewRequest(
		req.rawCommand,
		req.analysisCommand,
		req.cwd,
		req.home,
		req.pathEnv,
		req.permissionMode,
		req.allowEligible,
		req.secretCheck,
	))
	return customRuleVerdict{
		rule:         v.Rule(),
		action:       v.Action(),
		conservative: v.Conservative(),
	}, ok
}
