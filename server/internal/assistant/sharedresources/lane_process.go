package sharedresources

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Only an attested node can bind a process. On subsequent probes the empty mark
// means confirmed exit (including PID reuse). Transport errors mean unknown.
func (c *Component) laneProcess(ctx context.Context, machine, session string, pid int, start string) (string, error) {
	nodes := c.host.Nodes()
	if nodes == nil {
		return "", errors.New("resource node unavailable")
	}
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	raw, err := nodes.CallNode(check, machine, "resource.process", resourceParams(map[string]any{
		"session_id": session, "pid": pid, "start": start,
	}))
	if err != nil {
		return "", err
	}
	var reply struct {
		Start string `json:"start"`
		Gone  bool   `json:"gone"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", err
	}
	if start != "" && reply.Gone {
		return "", nil
	}
	if reply.Start == "" || start != "" && start != reply.Start {
		return "", errors.New("unconfirmed process")
	}
	return reply.Start, nil
}
