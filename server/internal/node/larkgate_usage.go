package node

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/node/larkgateport"
	"github.com/nwverse/persona/server/internal/proto"
	"mvdan.cc/sh/v3/syntax"
)

var gateUsageArgs = []string{"--help", "-h", "help", "--version"}

func gateUsageRequested(args []string) bool {
	return len(args) == 1 && slices.Contains(gateUsageArgs, args[0])
}

func gateUsage(command string) string {
	return "usage: " + command + " METHOD PATH [BODY]"
}

func gateCommandWrapper(g proto.CommandGate, script string) string {
	return larkgateport.CommandWrapper(gateWrapperMark, strings.Join(gateUsageArgs, "|"), shellQuote(gateUsage(g.Command)), shellQuote(script), g.BaseEnv)
}

// hasGateUsageWrapper checks the assistant's launch directory for a wrapper
// that handles usage before loading any extension code.
func (n *Node) hasGateUsageWrapper(launchCwd string, g proto.CommandGate) bool {
	if launchCwd == "" || !safeCommandName(g.Command) || g.Script == "" {
		return false
	}
	script := filepath.Join(launchCwd, ".claude", "skills", filepath.FromSlash(g.Script))
	body, err := readSafeRegularBodyFile(filepath.Join(n.assistantBin(launchCwd), g.Command))
	return err == nil && string(body) == gateCommandWrapper(g, script)
}

// gateUsagePipeline accepts one literal usage invocation under an optional
// timeout, with stdout/stderr duplication and stdin-only line filters.
func gateUsagePipeline(command string, gates []proto.CommandGate, name string) bool {
	tree, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil || len(tree.Stmts) != 1 {
		return false
	}
	pipeline := larkPipeline(tree.Stmts[0])
	if len(pipeline) == 0 {
		return false
	}
	for i, stmt := range pipeline {
		call, ok := stmt.Cmd.(*syntax.CallExpr)
		if !ok || len(call.Assigns) != 0 || len(call.Args) == 0 {
			return false
		}
		for _, redirect := range stmt.Redirs {
			fd, dynamic := executionWord(redirect.Word)
			if redirect.Op != syntax.DplOut || dynamic || fd != "1" && fd != "2" ||
				redirect.N != nil && redirect.N.Value != "1" && redirect.N.Value != "2" {
				return false
			}
		}
		words := make([]string, len(call.Args))
		for j, arg := range call.Args {
			value, dynamic := executionWord(arg)
			if dynamic {
				return false
			}
			words[j] = value
		}
		if i == 0 {
			if words[0] == "timeout" && gateOf(gates, "timeout") < 0 && len(words) > 2 && timeoutArg.MatchString(words[1]) {
				words = words[2:]
			}
			if len(words) != 2 || words[0] != name || !gateUsageRequested(words[1:]) {
				return false
			}
		} else if gateOf(gates, words[0]) >= 0 || !gateUsageLineFilter(words) {
			return false
		}
	}
	return true
}

func gateUsageLineFilter(words []string) bool {
	if words[0] != "head" && words[0] != "tail" {
		return false
	}
	var count string
	switch len(words) {
	case 1:
		return true
	case 2:
		flag, ok := strings.CutPrefix(words[1], "-")
		if !ok {
			return false
		}
		count = strings.TrimPrefix(flag, "n")
	case 3:
		if words[1] != "-n" {
			return false
		}
		count = words[2]
	}
	return count != "" && strings.Trim(count, "0123456789") == ""
}
