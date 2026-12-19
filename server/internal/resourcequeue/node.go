package resourcequeue

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/procinfo"
)

// ReadMirror handles the node side of the two read-only runner calls. A failed
// queue read still returns its freshness snapshot to the manager.
func ReadMirror(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var in struct {
		Mirror  Mirror   `json:"mirror"`
		Project string   `json:"project"`
		Commit  string   `json:"commit"`
		Groups  []string `json:"groups"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	switch method {
	case "resource.queue":
		snap, _ := ReadQueue(ctx, in.Mirror)
		return snap, nil
	case "resource.result":
		return ReadResult(ctx, in.Mirror, in.Project, in.Commit, in.Groups)
	}
	return nil, errors.New("unknown mirror operation")
}

// ProbeProcess binds a lane only to a live process of the verified Agent.
// The second read closes the PID-reuse window during lineage resolution.
func ProbeProcess(raw json.RawMessage, owner func(int) string, gone func(int, string) bool) (any, error) {
	var in struct {
		Session string `json:"session_id"`
		PID     int    `json:"pid"`
		Start   string `json:"start"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.PID < 2 || in.Session == "" {
		return nil, errors.New("process and session required")
	}
	start := procinfo.StartMark(in.PID)
	if in.Start != "" {
		if gone(in.PID, in.Start) || start != "" && start != in.Start {
			return map[string]bool{"gone": true}, nil
		}
		return map[string]string{"start": start}, nil
	}
	if start == "" || owner(in.PID) != in.Session ||
		procinfo.StartMark(in.PID) != start || gone(in.PID, start) {
		return nil, errors.New("process is not owned by this Agent session")
	}
	return map[string]string{"start": start}, nil
}
