package profileexport

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type manifest struct {
	FormatVersion        int         `json:"format_version"`
	ExportedAt           time.Time   `json:"exported_at"`
	ManagerID            string      `json:"manager_id"`
	Format               string      `json:"format"`
	Sections             []string    `json:"sections"`
	KBMode               string      `json:"kb_mode"`
	IncludeTodos         bool        `json:"include_todos"`
	IncludeExtensionData bool        `json:"include_extension_data"`
	Files                []fileEntry `json:"files"`
	Summary              summary     `json:"summary"`
	Skipped              []string    `json:"skipped,omitempty"`
}

type fileEntry struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type summary struct {
	Files        int                  `json:"files"`
	Bytes        int64                `json:"bytes"`
	Preferences  int                  `json:"preferences"`
	OpenTodos    int                  `json:"open_todos"`
	Directions   int                  `json:"directions"`
	Extensions   int                  `json:"extensions"`
	Credentials  int                  `json:"credentials"`
	KB           map[string]*category `json:"kb"`
	SkippedFiles int                  `json:"skipped_files"`
}

type bundle struct {
	manifest
	write writeFile
}

func Export(ctx context.Context, home, output string, configure ...Option) (manifest, error) {
	opts := options{includeTodos: true, includeExtensionData: true}
	for _, apply := range configure {
		apply(&opts)
	}
	opts.managerID = cmp.Or(opts.managerID, assistantwire.AssistantID)
	opts.kbMode = cmp.Or(opts.kbMode, "no-chats")
	if opts.kbMode != "no-chats" && opts.kbMode != "all" && opts.kbMode != "none" {
		return manifest{}, errors.New("include-kb must be no-chats, all or none")
	}
	if opts.format == "" {
		opts.format = "dir"
		if strings.HasSuffix(output, ".tar.gz") {
			opts.format = "tar.gz"
		}
	}
	if opts.format != "dir" && opts.format != "tar.gz" {
		return manifest{}, errors.New("format must be dir or tar.gz")
	}
	src, err := discover(home, opts)
	if err != nil {
		return manifest{}, err
	}
	if err := src.checkRoots(); err != nil {
		return manifest{}, err
	}
	if !opts.dryRun || output != "" {
		output, err = destination(src, output)
		if err != nil {
			return manifest{}, err
		}
	}
	profile := newProfile()
	if err := profile.load(ctx, src, opts.includeTodos); err != nil {
		return manifest{}, err
	}
	out := bundle{manifest: manifest{
		FormatVersion: 1, ExportedAt: time.Now().UTC(), ManagerID: opts.managerID, Format: opts.format,
		Sections: []string{"profile", "kb", "extensions"}, KBMode: opts.kbMode, IncludeTodos: opts.includeTodos,
		IncludeExtensionData: opts.includeExtensionData, Skipped: profile.skipped,
		Summary: summary{Preferences: len(profile.preferences), OpenTodos: len(profile.todos), Directions: len(profile.directions),
			Extensions: len(profile.extensions), Credentials: len(profile.credentials), KB: map[string]*category{}},
	}}
	if opts.includeTodos {
		out.Sections = append(out.Sections, "todos")
	}
	build := func(write writeFile) error {
		out.write = write
		if err := out.collect(ctx, src, profile); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return out.json("manifest.json", out.manifest)
	}
	if opts.dryRun {
		err = build(func(string, []byte) error { return nil })
	} else {
		err = publish(output, opts.format, build)
	}
	if err != nil {
		return manifest{}, err
	}
	return out.manifest, nil
}

func (out *bundle) collect(ctx context.Context, src source, profile *profile) error {
	if err := out.add("README.md", []byte(guide)); err != nil {
		return err
	}
	if profile.about != "" {
		if err := out.add("profile/about.md", []byte(profile.about)); err != nil {
			return err
		}
	}
	if err := out.add("profile/credentials-todo.md", []byte(profile.checklist())); err != nil {
		return err
	}
	for _, file := range []struct {
		name string
		data any
	}{
		{"profile/settings.json", profile.preferences}, {"profile/models.json", profile.models},
		{"profile/ui-layout.json", profile.layout}, {"profile/routines-watches.json", profile.routines},
		{"extensions/manifest.json", map[string]any{"extensions": profile.extensions}},
	} {
		if err := out.json(file.name, file.data); err != nil {
			return err
		}
	}
	if out.IncludeTodos {
		if err := out.json("todos/open-todos.json", map[string]any{"todos": profile.todos, "directions": profile.directions}); err != nil {
			return err
		}
	}
	if err := out.knowledge(ctx, src.kb); err != nil {
		return err
	}
	if err := out.walk(ctx, src.memory, ".", "profile/memory", func(root fs.FS, name string) error {
		if strings.EqualFold(path.Ext(name), ".md") {
			return out.copy(root, name, "profile/memory/"+name)
		}
		return nil
	}); err != nil {
		return err
	}
	if out.IncludeExtensionData {
		for _, item := range profile.extensions {
			prefix, target := "data/"+item.slot, "extensions/data/"+item.ID
			if err := out.walk(ctx, src.extensions, prefix, target, func(root fs.FS, name string) error {
				return out.copy(root, name, target+strings.TrimPrefix(name, prefix))
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (out *bundle) json(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return out.add(name, append(data, '\n'))
}

func (out *bundle) add(name string, data []byte) error {
	if !validPath(name) {
		return errors.New("unsafe profile member path")
	}
	if name != "manifest.json" {
		digest := sha256.Sum256(data)
		out.Files = append(out.Files, fileEntry{Path: name, Bytes: int64(len(data)), SHA256: hex.EncodeToString(digest[:])})
		out.Summary.Files++
		out.Summary.Bytes += int64(len(data))
	}
	return out.write(name, data)
}
