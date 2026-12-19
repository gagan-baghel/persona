package node

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

// Unmigrated installations need this until the supported restore window
// excludes pre-Postgres session files. A failed write leaves the source intact.
func (n *Node) importLegacyState() {
	legacyPath := filepath.Join(n.dir, "sessions.json")
	if legacy := legacyState(legacyPath, n.logf); len(legacy) > 0 {
		allOk := true
		for id, v := range legacy {
			if n.peer == nil {
				allOk = false
				break
			}
			if err := n.notifyState(id, v); err != nil {
				allOk = false
				n.logf("legacy migration: state.put for %s failed: %v", id, err)
			}
		}
		n.state.merge(legacy)
		if allOk {
			_ = os.Rename(legacyPath, legacyPath+".migrated")
		} else {
			n.logf("legacy migration: kept %s for retry because not all entries could be notified", legacyPath)
		}
	}
}

// legacyState reads the pre-Postgres ~/.persona/sessions.json, if any.
// A corrupt legacy file is quarantined to path.corrupt and logged.
func legacyState(path string, logf func(string, ...any)) map[string]sessionState {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	var f struct {
		Sessions map[string]sessionState `json:"sessions"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		corruptPath := path + ".corrupt"
		_ = os.Rename(path, corruptPath)
		if logf != nil {
			logf("legacy sessions file %s is corrupt (quarantined to %s): %v", path, corruptPath, err)
		}
		return nil
	}
	return f.Sessions
}
