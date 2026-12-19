package claudeplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/fslock"
)

// Owns says whether the plugin id that Claude Code asks a session of config directory dir to turn on is the one this
// build keeps (#24553): id is this build's plugin, installed there at the user scope, turned on at the bundled
// version, read from the node's own folder marketplace (MarketRoot, declared there as a directory marketplace), and
// that folder holds exactly the bundled files. why says what did not hold. Nothing is changed: it runs `claude plugin
// list --json` and `claude plugin marketplace list --json` for dir, under the check lock, so it never reads a
// directory a check is still changing.
func (m *Manager) Owns(ctx context.Context, id, dir string) (ok bool, why string) {
	if m.Bundle == nil {
		return false, "this build carries no plugin"
	}
	if id != m.Bundle.ID() {
		return false, fmt.Sprintf("%s is not this build's plugin (%s)", id, m.Bundle.ID())
	}
	if same, err := holdsExactly(m.MarketRoot(), m.Bundle.marketFiles()); err != nil || !same {
		return false, fmt.Sprintf("%s does not hold this build's plugin", m.MarketRoot())
	}
	if m.FindClaude == nil {
		return false, "no Claude Code to ask"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	unlock, err := fslock.LockFile(filepath.Join(m.DataDir, lockName))
	if err != nil {
		return false, err.Error()
	}
	defer unlock()
	claude, found := m.FindClaude(ctx)
	if !found {
		return false, "no Claude Code to ask"
	}
	run := m.Run
	if run == nil {
		run = ExecRunner(m.DataDir)
	}
	c := cli{run: run, exe: claude.Exe, dir: dir}
	entry, err := c.list(ctx, id)
	switch {
	case err != nil:
		return false, err.Error()
	case entry == nil:
		return false, fmt.Sprintf("%s is not installed in %s", id, dir)
	case !entry.Enabled:
		return false, fmt.Sprintf("%s is turned off in %s", id, dir)
	case entry.Version != m.Bundle.Version:
		return false, fmt.Sprintf("%s is %s in %s, this build's is %s", id, entry.Version, dir, m.Bundle.Version)
	case entry.ReadFromFolder != "" && !SameDir(entry.ReadFromFolder, m.MarketRoot()):
		return false, fmt.Sprintf("%s is read from %s in %s", id, entry.ReadFromFolder, dir)
	}
	market, err := c.marketplace(ctx, m.Bundle.market())
	switch {
	case err != nil:
		return false, err.Error()
	case market == nil:
		return false, fmt.Sprintf("no marketplace %s in %s", m.Bundle.market(), dir)
	case market.Source != "directory" || !SameDir(market.Path, m.MarketRoot()):
		return false, fmt.Sprintf("marketplace %s in %s is %s %s, not %s", m.Bundle.market(), dir, market.Source, market.Path, m.MarketRoot())
	}
	return true, ""
}

// marketEntry is one marketplace in `claude plugin marketplace list --json` (2.1.337: name, source, path,
// installLocation).
type marketEntry struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Path   string `json:"path"`
}

// marketplace is the marketplace name declared in c's directory, nil when there is none.
func (c cli) marketplace(ctx context.Context, name string) (*marketEntry, error) {
	out, err := c.run(ctx, c.exe, c.dir, "plugin", "marketplace", "list", "--json")
	if err != nil {
		return nil, err
	}
	var all []marketEntry
	if err := json.Unmarshal(bytes.TrimSpace(out), &all); err != nil {
		return nil, fmt.Errorf("claude plugin marketplace list: %w", err)
	}
	for _, e := range all {
		if e.Name == name {
			return &e, nil
		}
	}
	return nil, nil
}

// holdsExactly: root holds files (slash-separated paths) and nothing else, byte for byte; the temporary files syncDir
// leaves while it writes are not counted. A missing root holds nothing.
func holdsExactly(root string, files map[string][]byte) (bool, error) {
	seen := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") && strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		want, ok := files[filepath.ToSlash(rel)]
		if !ok || !d.Type().IsRegular() {
			return errNotExactly
		}
		got, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			return errNotExactly
		}
		seen++
		return nil
	})
	if errors.Is(err, errNotExactly) || errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil && seen == len(files), err
}

var errNotExactly = errors.New("not exactly the files")
