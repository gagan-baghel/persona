package netdiag

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/nwverse/persona/server/internal/localpath"
)

// A computer's exposed loopback ports for tunnels between computers (#18406, nodeproto.NetTunnel): the only ports of
// this computer another of the user's computers may reach, and only on 127.0.0.1 or ::1. The list is this computer's
// own decision, kept in its data directory (~/.persona/net-expose.json) and edited with `persona-node net expose`;
// with no file, or one that cannot be read, nothing is exposed. The resident node reads it again before every
// net.accept, so the file is what holds, and reports it to the manager, which refuses a port it does not list.

// NetExposeFile is the list's name in the node's data directory (identity.DataDir).
const NetExposeFile = "net-expose.json"

// netExposeMost bounds the list: far more is a mistake, and every port is a door.
const netExposeMost = 64

// netExposeFile is the file's form.
type netExposeFile struct {
	Ports []int `json:"ports"`
}

// NetExposePath is the list's path in data directory dir.
func NetExposePath(dir string) string { return filepath.Join(dir, NetExposeFile) }

// LoadNetExpose reads the list at path: ascending, each port once. A missing file is an empty list; a file that cannot
// be read or holds anything but valid ports is an error, and the caller exposes nothing.
func LoadNetExpose(path string) ([]int, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []int{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f netExposeFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	ports, err := NormalizeNetPorts(f.Ports)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return ports, nil
}

// SaveNetExpose writes ports as the list at path (normalized, NormalizeNetPorts), replacing the file whole and
// readable by its owner only.
func SaveNetExpose(path string, ports []int) error {
	ports, err := NormalizeNetPorts(ports)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(netExposeFile{Ports: ports}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return localpath.WriteAtomic(path, bytes.NewReader(append(b, '\n'))) // WriteAtomic's temp file is 0600, and the rename keeps it
}

// NormalizeNetPorts is ports ascending, each once; an error for a port outside 1–65535 or more than netExposeMost.
func NormalizeNetPorts(ports []int) ([]int, error) {
	out := make([]int, 0, len(ports))
	for _, p := range ports {
		if p < 1 || p > 65535 {
			return nil, fmt.Errorf("port %d is not a TCP port (1-65535)", p)
		}
		out = append(out, p)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > netExposeMost {
		return nil, fmt.Errorf("%d ports: at most %d can be exposed", len(out), netExposeMost)
	}
	return out, nil
}
