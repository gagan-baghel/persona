// Package workspacenamingtest answers workspace naming the way another platform's node does, for tests of the code
// that receives a node's naming plan (#22866). workspacenaming.Resolve is node-side: it refuses a node context that is
// not the host's own, so a test on Linux or macOS cannot resolve a Windows node's context itself.
//
//persona:layer testkit
package workspacenamingtest

import (
	"runtime"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/workspacenaming"
)

// posixHome stands in for the Windows home while the plan is resolved on a POSIX host.
const posixHome = "/home/windows-node"

// WindowsPreview is what a Windows node whose home is home (`C:\Users\example`) answers for source. On a Windows host
// it is Resolve itself; elsewhere Resolve runs for a POSIX home and the plan's paths are respelled as the Windows node
// spells them (home, backslashes), with the node context and the digest to match.
func WindowsPreview(source workspacenaming.Source, home string) workspacenaming.Preview {
	windows := workspacenaming.NodeContext{Home: home, PathFlavor: "windows"}
	if runtime.GOOS == "windows" {
		return workspacenaming.Resolve(source, windows)
	}
	p := workspacenaming.Resolve(source, workspacenaming.NodeContext{Home: posixHome})
	if p.Plan == nil {
		return p
	}
	respell := func(path string) string {
		if rest, ok := strings.CutPrefix(path, posixHome); ok {
			path = home + rest
		}
		return strings.ReplaceAll(path, "/", `\`)
	}
	plan := *p.Plan
	plan.Node = windows
	plan.BasePath, plan.RootPath = respell(plan.BasePath), respell(plan.RootPath)
	plan.Repositories = slices.Clone(plan.Repositories)
	for i := range plan.Repositories {
		plan.Repositories[i].RelativePath = strings.ReplaceAll(plan.Repositories[i].RelativePath, "/", `\`)
		plan.Repositories[i].AbsolutePath = respell(plan.Repositories[i].AbsolutePath)
	}
	plan.Digest = workspacenaming.Digest(plan)
	p.Plan = &plan
	return p
}
