package node

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// agyDesktopHubPIDsOf is swapped by unit tests to inject deterministic desktop host PIDs without touching disk.
var agyDesktopHubPIDsOf = readAgyDesktopHubPIDs

func (n *Node) agyDesktopHostPIDs() []int {
	if n == nil || agyDesktopHubPIDsOf == nil {
		return nil
	}
	if n.home == "" && strings.TrimSpace(os.Getenv("ANTIGRAVITY_APP_DATA_DIR")) == "" {
		return nil
	}
	return agyDesktopHubPIDsOf(n.home)
}

func agyDesktopDataRootsFor(home string) []string {
	if dir := strings.TrimSpace(os.Getenv("ANTIGRAVITY_APP_DATA_DIR")); dir != "" {
		return []string{dir}
	}
	if home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".gemini", "antigravity"),
		filepath.Join(home, ".gemini", "antigravity-ide"),
	}
}

// readAgyDesktopHubPIDs reads the local Antigravity Desktop / IDE daemon descriptors under
// ANTIGRAVITY_APP_DATA_DIR (when set), or ~/.gemini/antigravity and ~/.gemini/antigravity-ide,
// using the same ownership, permission, size, and filename invariants as the desktop companion.
func readAgyDesktopHubPIDs(home string) []int {
	roots := agyDesktopDataRootsFor(home)
	if len(roots) == 0 {
		return nil
	}
	var pids []int
	for _, root := range roots {
		dir := filepath.Join(root, "daemon")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasPrefix(name, "hub_") || !strings.HasSuffix(name, ".json") {
				continue
			}
			path := filepath.Join(dir, name)
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 16384 {
				continue
			}
			if !agyDesktopFileOwnedByCurrentUser(info) {
				continue
			}
			raw, ok := readAgyDesktopHubFile(path, info)
			if !ok {
				continue
			}
			var hub struct {
				PID       int    `json:"pid"`
				HTTPPort  int    `json:"httpPort"`
				CSRFToken string `json:"csrfToken"`
			}
			if json.Unmarshal(raw, &hub) != nil {
				continue
			}
			if hub.PID <= 1 || hub.HTTPPort < 1 || hub.HTTPPort > 65535 || strings.TrimSpace(hub.CSRFToken) == "" {
				continue
			}
			if name != fmt.Sprintf("hub_%d.json", hub.HTTPPort) {
				continue
			}
			if !agyDesktopHubAlive(hub.PID, hub.HTTPPort) {
				continue
			}
			pids = append(pids, hub.PID)
		}
	}
	return cleanHostPIDs(pids)
}
