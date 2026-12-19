package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// startEvidenceDir under Node.dir holds one bundle per failed agent start: a copy of the generated agent-start script,
// the pane text at failure, and a small record. The start script self-deletes and typedStart.done removes it, so
// without this the only trace is a truncated journal line (#21297). Everything is local operator diagnostics at
// 0700/0600, matching Node.dir; it is never sent to the hub.
const startEvidenceDir = "start-evidence"

// startEvidenceMaxBundles bounds disk use: only the newest this many bundles survive a write.
const startEvidenceMaxBundles = 20

type startEvidenceRecord struct {
	At        time.Time `json:"at"`
	Engine    string    `json:"engine,omitempty"`
	Pane      string    `json:"pane,omitempty"`
	Workspace string    `json:"workspace,omitempty"`
	Cwd       string    `json:"cwd,omitempty"`
	Launcher  string    `json:"launcher,omitempty"`
	Code      string    `json:"code,omitempty"`
	Error     string    `json:"error,omitempty"`
	// ScriptKind is "file" when an agent-start script was preserved, "inline" for a typed command, "" otherwise.
	ScriptKind string `json:"script_kind,omitempty"`
}

// saveStartEvidence writes one mode-0700 bundle under Node.dir/start-evidence and prunes older bundles. It never
// returns an error that changes the start result: evidence is best effort. scriptName is the original script basename
// when known; script is its content (the file may already be deleted).
func (n *Node) saveStartEvidence(rec startEvidenceRecord, scriptName string, script []byte, screen string) string {
	if n == nil || n.dir == "" {
		return ""
	}
	root := filepath.Join(n.dir, startEvidenceDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return ""
	}
	name := time.Now().UTC().Format("20060102T150405.000000000Z") + "-" + safeEvidenceToken(rec.Pane)
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return ""
	}
	if len(script) > 0 {
		rec.ScriptKind = "file"
		base := "agent-start.sh"
		if scriptName != "" {
			base = filepath.Base(scriptName)
		}
		_ = os.WriteFile(filepath.Join(dir, base), script, 0o600)
	} else if scriptName != "" {
		rec.ScriptKind = "inline"
	}
	if strings.TrimSpace(screen) != "" {
		_ = os.WriteFile(filepath.Join(dir, "pane.txt"), []byte(screen), 0o600)
	}
	if b, err := json.MarshalIndent(rec, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "record.json"), b, 0o600)
	}
	pruneStartEvidence(root, startEvidenceMaxBundles)
	return dir
}

// pruneStartEvidence keeps the newest keep bundle directories (by modification time) and removes the rest.
func pruneStartEvidence(root string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	type candidate struct {
		path string
		mod  time.Time
	}
	var dirs []candidate
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		dirs = append(dirs, candidate{filepath.Join(root, e.Name()), info.ModTime()})
	}
	if len(dirs) <= keep {
		return
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mod.After(dirs[j].mod) })
	for _, d := range dirs[keep:] {
		_ = os.RemoveAll(d.path)
	}
}

// safeEvidenceToken reduces a pane id such as "wRJ:p1" to a filesystem-safe suffix.
func safeEvidenceToken(pane string) string {
	var b strings.Builder
	for _, r := range pane {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "_")
	if len(s) > 40 {
		s = s[len(s)-40:]
	}
	if s == "" {
		return "pane"
	}
	return s
}
