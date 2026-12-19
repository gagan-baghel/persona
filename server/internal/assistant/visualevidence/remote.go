package visualevidence

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// ResolveRemoteTarget resolves the task-bound machine and valid non-root agent workspace
// directories permitted to serve a screenshot. agent returns one bound agent's machine and
// Cwd. sameMachine recognizes physical aliases; it must return false for an empty side.
func ResolveRemoteTarget(requested string, count int, agent func(i int) (machine, cwd string),
	sameMachine func(a, b string) bool) (machine string, cwds []string, ok bool) {
	requested = strings.TrimSpace(requested)
	validCwd := func(raw string) (string, bool) {
		c := strings.TrimSpace(raw)
		if c == "" || strings.ContainsRune(c, '\\') || strings.HasPrefix(c, "~") || !strings.HasPrefix(c, "/") {
			return "", false
		}
		for _, seg := range strings.Split(c, "/") {
			if seg == ".." {
				return "", false
			}
		}
		c = path.Clean(c)
		if c == "/" || c == "." || c == "" {
			return "", false
		}
		return c, true
	}

	targetMachine := requested
	if targetMachine == "" {
		if count > 0 {
			if agMachine, agCwd := agent(count - 1); agMachine != "" {
				if _, okCwd := validCwd(agCwd); okCwd {
					targetMachine = agMachine
				}
			}
		}
		if targetMachine == "" {
			for i := count - 1; i >= 0; i-- {
				agMachine, agCwd := agent(i)
				if agMachine != "" {
					if _, okCwd := validCwd(agCwd); okCwd {
						targetMachine = agMachine
						break
					}
				}
			}
		}
	}
	if targetMachine == "" {
		return "", nil, false
	}

	seen := map[string]bool{}
	var canonicalMachine string
	for i := 0; i < count; i++ {
		agMachine, agCwd := agent(i)
		if agMachine == "" {
			continue
		}
		if agMachine != targetMachine && !sameMachine(targetMachine, agMachine) {
			continue
		}
		if canonicalMachine == "" {
			canonicalMachine = agMachine
		}
		if c, okCwd := validCwd(agCwd); okCwd && !seen[c] {
			seen[c] = true
			cwds = append(cwds, c)
		}
	}
	if canonicalMachine == "" || len(cwds) == 0 {
		return "", nil, false
	}
	return canonicalMachine, cwds, true
}

// RemoteReadCode separates a confirmed missing remote file from a node/RPC outage and a
// timeout. Permission, pathguard and malformed-response failures are not "not found".
func RemoteReadCode(ctx context.Context, err error) string {
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return "timeout"
	}
	var wireErr *rpc.Error
	if errors.As(err, &wireErr) && wireErr.Code == proto.CodeNotFound {
		return CodeNotFound
	}
	return CodeRemoteUnavailable
}
