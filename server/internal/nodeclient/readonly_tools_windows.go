//go:build windows

package nodeclient

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"net"
	"os"
	"path/filepath"
	"time"
)

// The first sandbox command can create cap_sid after node startup. Give the
// node's bounded ACL refresh time to admit this same socket and capability.
func retryReadonlyToolDial(ctx context.Context, path string, req any, original error) (net.Conn, error) {
	if !errors.Is(original, windows.WSAEACCES) && !os.IsPermission(original) || filepath.Base(path) != "node.sock" {
		return nil, original
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, original
	}
	var call struct{ Kind, Name string }
	if json.Unmarshal(b, &call) != nil || call.Kind != "cli.call" {
		return nil, original
	}
	switch call.Name {
	case "report_to_supervisor", "task_spawn", "todo_decisions", "todo_decision_add":
	default:
		return nil, original
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, original
		case <-tick.C:
		}
		var d net.Dialer
		c, err := d.DialContext(ctx, "unix", path)
		if err == nil {
			return c, nil
		}
		if !errors.Is(err, windows.WSAEACCES) && !os.IsPermission(err) {
			return nil, err
		}
	}
}
