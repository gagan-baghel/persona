package models

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// launcher_import is the managed MCP facade over the shell-alias import engine; the tool, its owner card and its
// recovery boundary stay in the assistant root (launcher_import_tool.go). Its request deliberately has no credential,
// header, environment or URL fields: discovery and commit both read those only through launchers.zshrc. Explicit
// output DTOs keep the secret-bearing ImportGroup and StoredLauncher out of model-facing JSON.
const (
	launcherImportMaxInputBytes = 64 << 10
	launcherImportMaxNames      = 128
	// LauncherImportTimeout bounds one launcher_import preview, preparation or commit.
	LauncherImportTimeout = 30 * time.Second
)

type launcherImportInput struct {
	Action        string   `json:"action"`
	Machine       string   `json:"machine"`
	Names         []string `json:"names"`
	Split         bool     `json:"split"`
	HideOriginals bool     `json:"hide_originals"`
}

// launcherImportProvider is safe for both preview and commit readback. ID is present only for a stored provider;
// Existing and CreateAs describe the import landing. No field contains a credential, header or environment value.
type launcherImportProvider struct {
	ID         string                   `json:"id,omitempty"`
	Name       string                   `json:"name"`
	Aliases    []string                 `json:"aliases,omitempty"`
	BaseURL    string                   `json:"base_url"`
	Models     []proto.ProviderModel    `json:"models"`
	HasKey     bool                     `json:"has_key"`
	HasHeaders bool                     `json:"has_headers"`
	HasEnv     bool                     `json:"has_env"`
	EnvNames   []string                 `json:"env_names,omitempty"`
	Existing   string                   `json:"existing,omitempty"`
	CreateAs   string                   `json:"create_as,omitempty"`
	Differs    []string                 `json:"differs,omitempty"`
	Variants   []launcherImportProvider `json:"variants,omitempty"`
}

type launcherImportPreviewOutput struct {
	Machine   string                   `json:"machine"`
	Providers []launcherImportProvider `json:"providers"`
}

type launcherImportCommitOutput struct {
	Machine   string                   `json:"machine"`
	Created   []string                 `json:"created"`
	Updated   []string                 `json:"updated"`
	Hidden    []string                 `json:"hidden"`
	Providers []launcherImportProvider `json:"providers"`
}

// The launcher_import diagnostics: fixed texts, so a model never sees a discovered credential in an error.
var (
	ErrLauncherImportName      = errors.New("launcher_import: every name must identify a preview provider or shell alias")
	ErrLauncherImportDiscovery = errors.New("launcher_import: could not discover providers; check machine availability and node version")
	ErrLauncherImportCommit    = errors.New("launcher_import: import did not complete; check current provider state before retrying")
	ErrLauncherImportReadback  = errors.New("launcher_import: import committed, but non-sensitive readback is unavailable")
	ErrLauncherImportOperation = errors.New("launcher_import: operation failed without diagnostic details; check current provider state before retrying because the outcome may be uncertain")
)

// LauncherImport is one checked launcher_import request.
type LauncherImport struct{ in launcherImportInput }

// Preview reports whether the request only previews (action "preview") rather than commits.
func (r LauncherImport) Preview() bool { return r.in.Action == "preview" }

// DecodeLauncherImport reads exactly one launcher_import request object, refusing unknown fields, and checks it.
func DecodeLauncherImport(args json.RawMessage) (LauncherImport, error) {
	var in launcherImportInput
	if len(args) > launcherImportMaxInputBytes {
		return LauncherImport{}, fmt.Errorf("launcher_import: input exceeds %d bytes", launcherImportMaxInputBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return LauncherImport{}, errors.New("launcher_import: invalid JSON input")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return LauncherImport{}, errors.New("launcher_import: exactly one JSON object is required")
	}
	in.Action = strings.TrimSpace(in.Action)
	in.Machine = strings.TrimSpace(in.Machine)
	if in.Action != "preview" && in.Action != "commit" {
		return LauncherImport{}, errors.New("launcher_import: action must be preview or commit")
	}
	if in.Machine == "" {
		return LauncherImport{}, errors.New("launcher_import: machine is required")
	}
	if in.Action == "preview" && (in.Split || in.HideOriginals) {
		return LauncherImport{}, errors.New("launcher_import: split and hide_originals apply only to commit")
	}
	if in.Action == "commit" && len(in.Names) == 0 {
		return LauncherImport{}, errors.New("launcher_import: commit requires a nonempty names list")
	}
	if len(in.Names) > launcherImportMaxNames {
		return LauncherImport{}, fmt.Errorf("launcher_import: names accepts at most %d entries", launcherImportMaxNames)
	}
	names := make([]string, 0, len(in.Names))
	for _, name := range in.Names {
		name = strings.TrimSpace(name)
		if name == "" {
			return LauncherImport{}, errors.New("launcher_import: names cannot contain an empty name")
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	in.Names = names
	return LauncherImport{in: in}, nil
}

// launcherImportGroups applies names without weakening the engine's grouping rules. A preview provider name selects
// its whole group; a raw shell alias (or a variant's normalized name) selects only that alias. Selected aliases are
// merged again through MergeZshrcAliases, so models, Existing and variants follow the same rules as an unfiltered import.
func (c *Component) launcherImportGroups(ctx context.Context, in launcherImportInput) ([]ImportGroup, []StoredLauncher, error) {
	aliases, err := ZshrcAliases(ctx, c, in.Machine)
	if err != nil {
		return nil, nil, ErrLauncherImportDiscovery
	}
	stored, known, err := c.StoredKnown(ctx)
	if err != nil {
		return nil, nil, ErrLauncherImportDiscovery
	}
	groups := MergeZshrcAliases(in.Machine, aliases, known)
	if len(in.Names) == 0 {
		return groups, stored, nil
	}
	selected := map[string]bool{}
	for _, name := range in.Names {
		found := false
		for _, g := range groups {
			if g.Name == name {
				for _, alias := range g.Aliases {
					selected[alias] = true
				}
				found = true
				break
			}
			if slices.Contains(g.Aliases, name) {
				selected[name] = true
				found = true
				break
			}
			for _, variant := range g.VariantGroups {
				if variant.Name == name {
					selected[variant.Aliases[0]] = true
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return nil, nil, ErrLauncherImportName
		}
	}
	aliases = slices.DeleteFunc(slices.Clone(aliases), func(a ZshrcAlias) bool { return !selected[a.Alias] })
	return MergeZshrcAliases(in.Machine, aliases, known), stored, nil
}

func launcherImportProviderOf(g ImportGroup) launcherImportProvider {
	out := launcherImportProvider{
		Name: g.Name, Aliases: NonNil(slices.Clone(g.Aliases)), BaseURL: g.BaseURL,
		Models: slices.Clone(g.Models), HasKey: g.HasKey, HasHeaders: g.HasHeaders, HasEnv: g.HasEnv,
		EnvNames: slices.Clone(g.EnvNames), Existing: g.Existing, CreateAs: g.CreateAs, Differs: slices.Clone(g.Differs),
	}
	if out.Models == nil {
		out.Models = []proto.ProviderModel{}
	}
	for _, variant := range g.VariantGroups {
		out.Variants = append(out.Variants, launcherImportProviderOf(variant))
	}
	return out
}

func launcherImportStoredProvider(l StoredLauncher) launcherImportProvider {
	models := slices.Clone(l.Models)
	if models == nil {
		models = []proto.ProviderModel{}
	}
	return launcherImportProvider{
		ID: "launcher." + l.Name, Name: l.Name, BaseURL: l.LaunchBaseURL(), Models: models,
		HasKey: l.KeySealed != "", HasHeaders: l.HeadersSealed != "", HasEnv: l.EnvSealed != "",
	}
}

func launcherImportJSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", errors.New("launcher_import: could not encode the non-sensitive result")
	}
	return string(raw), nil
}

// LauncherImportPreview is the non-sensitive JSON of what importing r's names would create or update.
func (c *Component) LauncherImportPreview(ctx context.Context, r LauncherImport) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, LauncherImportTimeout)
	defer cancel()
	groups, stored, err := c.launcherImportGroups(ctx, r.in)
	if err != nil {
		return "", err
	}
	ctx = WithSettingsMemo(ctx)
	rc := c.ZshrcLaunchers(ctx, false)
	ImportNames(groups, c.ImportTaken(ctx, rc, stored))
	c.ImportPreviewSources(ctx, r.in.Machine, rc, stored, groups)
	out := launcherImportPreviewOutput{Machine: r.in.Machine, Providers: make([]launcherImportProvider, 0, len(groups))}
	for _, g := range groups {
		out.Providers = append(out.Providers, launcherImportProviderOf(g))
	}
	return launcherImportJSON(out)
}

func launcherImportBool(l i18n.Lang, value bool) string {
	if value {
		return i18n.T(l, "assistant-settings_tool.on")
	}
	return i18n.T(l, "assistant-settings_tool.off")
}

func launcherImportCard(l i18n.Lang, picks []ImportGroup, in launcherImportInput) string {
	lines := make([]string, 0, len(picks)+1)
	for _, g := range picks {
		action, name := i18n.T(l, "assistant-settings_tool.launcher_import_create"), cmp.Or(g.CreateAs, g.Name)
		if g.Existing != "" {
			action, name = i18n.T(l, "assistant-settings_tool.launcher_import_update"), g.Existing
		}
		models := make([]string, 0, len(g.Models))
		for _, model := range g.Models {
			models = append(models, model.ID)
		}
		modelList := i18n.T(l, "assistant-settings_tool.none")
		if len(models) > 0 {
			modelList = strings.Join(models, ", ")
		}
		lines = append(lines, i18n.T(l, "assistant-settings_tool.launcher_import_provider", i18n.Args{
			"action": action, "name": name, "aliases": strings.Join(g.Aliases, ", "), "base_url": g.BaseURL,
			"models": modelList, "key": launcherImportBool(l, g.HasKey), "headers": launcherImportBool(l, g.HasHeaders),
			"env": launcherImportBool(l, g.HasEnv),
		}))
	}
	lines = append(lines, i18n.T(l, "assistant-settings_tool.launcher_import_options", i18n.Args{
		"split": launcherImportBool(l, in.Split), "hide": launcherImportBool(l, in.HideOriginals),
	}))
	return strings.Join(lines, "\n")
}

// A LauncherImportPlan is a prepared launcher_import commit: the providers its owner card names and the import it
// applies once approved.
type LauncherImportPlan struct {
	c      *Component
	in     launcherImportInput
	groups []ImportGroup
	picks  []ImportGroup
	body   ImportBody
	rc     []ZshrcLaunchers
	remote map[string]remoteAliases
}

// PrepareLauncherImport discovers r's providers again and plans their import. The caller bounds ctx and recovers.
func (c *Component) PrepareLauncherImport(ctx context.Context, r LauncherImport) (LauncherImportPlan, error) {
	in := r.in
	groups, stored, err := c.launcherImportGroups(ctx, in)
	if err != nil {
		return LauncherImportPlan{}, err
	}
	ctx = WithSettingsMemo(ctx)
	rc := c.ZshrcLaunchers(ctx, false)
	ImportNames(groups, c.ImportTaken(ctx, rc, stored))
	body := ImportBody{Machine: in.Machine, Providers: make([]string, 0, len(groups)), HideAliases: in.HideOriginals}
	for _, g := range groups {
		body.Providers = append(body.Providers, g.Name)
		if in.Split && len(g.VariantGroups) > 0 {
			body.Split = append(body.Split, g.Name)
		}
	}
	picks, err := ImportPicks(groups, body)
	if err != nil || len(picks) == 0 {
		return LauncherImportPlan{}, ErrLauncherImportName
	}
	remote := c.ImportRemoteAliases(ctx, groups, body, rc, stored)
	return LauncherImportPlan{c: c, in: in, groups: groups, picks: picks, body: body, rc: rc, remote: remote}, nil
}

// Card is the owner card's text for the plan in l.
func (p LauncherImportPlan) Card(l i18n.Lang) string { return launcherImportCard(l, p.picks, p.in) }

// Commit imports the planned providers; any failure is ErrLauncherImportCommit.
func (p LauncherImportPlan) Commit(ctx context.Context) (LauncherImportResult, error) {
	result, err := p.c.ImportLaunchers(ctx, p.groups, p.body, p.rc, p.remote)
	if err != nil {
		return LauncherImportResult{}, ErrLauncherImportCommit
	}
	return result, nil
}

// Readback is a commit's non-sensitive JSON: the providers it created or updated as the store now holds them.
func (p LauncherImportPlan) Readback(ctx context.Context, result LauncherImportResult) (string, error) {
	var list []StoredLauncher
	var err error
	func() {
		p.c.LockModels()
		defer p.c.UnlockModels()
		list, err = p.c.ReadStoredLaunchers(ctx)
	}()
	if err != nil {
		return "", ErrLauncherImportReadback
	}
	out := launcherImportCommitOutput{
		Machine: p.in.Machine, Created: NonNil(result.Created), Updated: NonNil(result.Updated), Hidden: NonNil(result.Hidden),
		Providers: make([]launcherImportProvider, 0, len(result.Created)+len(result.Updated)),
	}
	for _, name := range append(slices.Clone(result.Created), result.Updated...) {
		if i := slices.IndexFunc(list, func(l StoredLauncher) bool { return l.Name == name }); i >= 0 && !slices.ContainsFunc(out.Providers, func(p launcherImportProvider) bool { return p.Name == name }) {
			out.Providers = append(out.Providers, launcherImportStoredProvider(list[i]))
		}
	}
	return launcherImportJSON(out)
}

// RedactLauncherImportError is the fixed diagnostic err stands for. Approval wraps some apply errors with %w, so the
// known diagnostics are matched, but the sentinel itself is returned: the original wrapper or its Error method may
// still contain discovered credentials.
func RedactLauncherImportError(err error) error {
	for _, fixed := range []error{
		ErrLauncherImportName, ErrLauncherImportDiscovery, ErrLauncherImportCommit,
		ErrLauncherImportReadback, ErrLauncherImportOperation,
	} {
		if errors.Is(err, fixed) {
			return fixed
		}
	}
	return ErrLauncherImportOperation
}
