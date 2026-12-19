package todocli

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/hubclient"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
)

type binding struct {
	ID      string `json:"todo_id"`
	Manager string `json:"manager"`
	Title   string `json:"title"`
	BoundAt string `json:"bound_at"`
}
type bindings map[string]binding

func bindingPath() string { return filepath.Join(identity.HomeDir(), "cwd-todos.json") }

func readBindings() (bindings, string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, "", err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, "", err
	}
	entries := bindings{}
	data, err := os.ReadFile(bindingPath())
	if errors.Is(err, os.ErrNotExist) {
		return entries, dir, nil
	}
	if err != nil {
		return nil, "", err
	}
	if json.Unmarshal(data, &entries) != nil || entries == nil {
		return nil, "", errors.New(i18n.T(i18n.Terminal(), "todo-cli.invalid"))
	}
	for _, b := range entries {
		if !hubclient.ValidID(b.ID) {
			return nil, "", errors.New(i18n.T(i18n.Terminal(), "todo-cli.invalid"))
		}
	}
	return entries, dir, nil
}

func (entries bindings) nearest(dir string) (string, binding, error) {
	for {
		if b, ok := entries[dir]; ok {
			return dir, b, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", binding{}, errors.New(i18n.T(i18n.Terminal(), "todo-cli.unbound"))
		}
		dir = parent
	}
}

func (entries bindings) save() error {
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	path := bindingPath()
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return managerconf.WriteFileAtomic(path, append(data, '\n'), 0600)
}

func bind(t todo) (string, error) {
	entries, dir, err := readBindings()
	if err != nil {
		return "", err
	}
	entries[dir] = binding{t.ID, t.Manager, t.Title, time.Now().UTC().Format(time.RFC3339)}
	return dir, entries.save()
}

func local(o options, out io.Writer) error {
	entries, dir, err := readBindings()
	if err != nil {
		return err
	}
	if o.command == "unbind" {
		path, b, err := entries.nearest(dir)
		if err != nil {
			return err
		}
		delete(entries, path)
		if err = entries.save(); err != nil {
			return err
		}
		return o.print(out, map[string]any{"dir": path, "removed": b}, path+"  "+b.ID)
	}
	var lines []string
	for _, path := range slices.Sorted(maps.Keys(entries)) {
		b := entries[path]
		lines = append(lines, path+"  "+b.ID+"  "+b.Title)
	}
	return o.print(out, entries, lines...)
}
