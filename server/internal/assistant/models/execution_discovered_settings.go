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

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// DiscoveredOptInKey is the persona_settings key for execution.discovered_opt_in.
const DiscoveredOptInKey = discoveredOptInKey

// DiscoveredOptInProposal holds a validated discovered-launcher opt-in change waiting for phone approval.
type DiscoveredOptInProposal struct {
	summary  string
	cardText func(i18n.Lang) string
	before   string
	after    string
	note     string
	apply    func(context.Context) (string, error)
}

// Summary returns the no-op message when nothing would change.
func (p *DiscoveredOptInProposal) Summary() string { return p.summary }

// HasApply reports whether the proposal changes persisted state and requires owner approval.
func (p *DiscoveredOptInProposal) HasApply() bool { return p != nil && p.apply != nil }

// CardText renders the owner-facing confirmation card text in l.
func (p *DiscoveredOptInProposal) CardText(l i18n.Lang) string {
	if p == nil || p.cardText == nil {
		return ""
	}
	return p.cardText(l)
}

// PreviewBefore returns the canonical pre-change summary included in approval card details and digest.
func (p *DiscoveredOptInProposal) PreviewBefore() string { return p.before }

// PreviewAfter returns the canonical post-change summary included in approval card details and digest.
func (p *DiscoveredOptInProposal) PreviewAfter() string { return p.after }

// PreviewNote returns an optional note shown alongside the approval card diff preview.
func (p *DiscoveredOptInProposal) PreviewNote() string { return p.note }

// Apply persists the approved opt-in change through the shared PUT /api/v1/execution/discovered path.
func (p *DiscoveredOptInProposal) Apply(ctx context.Context) (string, error) {
	if p == nil || p.apply == nil {
		return p.summary, nil
	}
	return p.apply(ctx)
}

type discoveredOptInSetInput struct {
	Machine  string `json:"machine"`
	Launcher string `json:"launcher"`
	Source   string `json:"source,omitempty"`
	Enabled  *bool  `json:"enabled"`
	Reason   string `json:"reason,omitempty"`
}

type discoveredSettingToolView struct {
	Key               string                     `json:"key"`
	Machine           string                     `json:"machine"`
	MachineName       string                     `json:"machine_name,omitempty"`
	Online            bool                       `json:"online"`
	Launcher          string                     `json:"launcher"`
	DisplayName       string                     `json:"display_name,omitempty"`
	Agent             string                     `json:"agent,omitempty"`
	Source            string                     `json:"source"`
	SourceKind        proto.DiscoveredSourceKind `json:"source_kind"`
	Path              string                     `json:"path,omitempty"`
	ShellKind         proto.LauncherShellKind    `json:"shell_kind,omitempty"`
	BaseURL           string                     `json:"base_url,omitempty"`
	Model             string                     `json:"model,omitempty"`
	Enabled           bool                       `json:"enabled"`
	Hidden            bool                       `json:"hidden,omitempty"`
	AutoGrandfathered bool                       `json:"auto_grandfathered,omitempty"`
	Reason            string                     `json:"reason,omitempty"`
	References        []string                   `json:"references,omitempty"`
}

type discoveredSettingGetView struct {
	Version int                         `json:"version"`
	Tools   []discoveredSettingToolView `json:"tools"`
	Entries []discoveredOptInEntry      `json:"entries"`
}

// GetDiscoveredOptInSetting implements persona_settings get for execution.discovered_opt_in.
func (c *Component) GetDiscoveredOptInSetting(ctx context.Context) (string, error) {
	ctx = WithSettingsMemo(ctx)
	view := c.DiscoveredToolsView(ctx, "")
	_, _, seenMap, _ := c.discoveredInventory(ctx)
	launcherByTuple := map[string]proto.Launcher{}
	for mid, list := range seenMap {
		for _, l := range list {
			src, _ := discoveredSourceAndKind(l)
			tuple := mid + "\x00" + src + "\x00" + l.Name
			if _, exists := launcherByTuple[tuple]; !exists {
				launcherByTuple[tuple] = l
			}
		}
	}
	tools := make([]discoveredSettingToolView, 0, len(view.Tools))
	for _, tv := range view.Tools {
		l := launcherByTuple[tv.Machine+"\x00"+tv.Source+"\x00"+tv.Launcher]
		tools = append(tools, discoveredSettingToolView{
			Key:               tv.Key,
			Machine:           tv.Machine,
			MachineName:       tv.MachineName,
			Online:            tv.Online,
			Launcher:          tv.Launcher,
			DisplayName:       tv.DisplayName,
			Agent:             tv.Agent,
			Source:            tv.Source,
			SourceKind:        tv.SourceKind,
			Path:              strings.TrimSpace(l.Path),
			ShellKind:         l.ShellKind,
			BaseURL:           strings.TrimSpace(l.BaseURL),
			Model:             strings.TrimSpace(l.Model),
			Enabled:           tv.Enabled,
			Hidden:            tv.Hidden,
			AutoGrandfathered: tv.AutoGrandfathered,
			Reason:            tv.Reason,
			References:        slices.Clone(tv.References),
		})
	}
	out := discoveredSettingGetView{
		Version: view.Version,
		Tools:   tools,
		Entries: view.Entries,
	}
	if out.Entries == nil {
		out.Entries = []discoveredOptInEntry{}
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// PrepareDiscoveredOptInSetting validates a persona_settings set request against live discovered launchers
// and builds a phone-confirmed proposal reusing updateDiscoveredOptIn.
func (c *Component) PrepareDiscoveredOptInSetting(ctx context.Context, raw json.RawMessage) (*DiscoveredOptInProposal, error) {
	var in discoveredOptInSetInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("invalid value for %s: %w", discoveredOptInKey, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("invalid value for %s: unexpected trailing content", discoveredOptInKey)
	}

	machineQuery := strings.TrimSpace(in.Machine)
	launcherName := strings.TrimSpace(in.Launcher)
	sourceFilter := compat.Source(strings.TrimSpace(in.Source))
	reason := textfmt.Clip(textfmt.OneLine(strings.TrimSpace(in.Reason)), 200)

	if machineQuery == "" {
		return nil, errors.New("machine is required (use a computer ID or name from persona_settings get)")
	}
	if machineQuery == "*" {
		return nil, errors.New("wildcard machine \"*\" is not allowed via persona_settings; specify one computer from get")
	}
	if launcherName == "" {
		return nil, errors.New("launcher is required (use a discovered launcher name from persona_settings get)")
	}
	if launcherName == "*" {
		return nil, errors.New("wildcard launcher \"*\" is not allowed via persona_settings; specify one discovered launcher")
	}
	if in.Enabled == nil {
		return nil, errors.New("enabled must be true or false")
	}
	targetEnabled := *in.Enabled

	ctx = WithSettingsMemo(ctx)
	_, devByID, seenMap, machineIDs := c.discoveredInventory(ctx)
	resolvedMachine, dev, err := c.resolveDiscoveredMachine(machineQuery, devByID, machineIDs)
	if err != nil {
		return nil, err
	}

	managed := map[string]bool{}
	for _, m := range c.StoredLaunchers(ctx) {
		managed[m.Name] = true
	}

	type matchedCandidate struct {
		launcher proto.Launcher
		source   string
		kind     proto.DiscoveredSourceKind
	}
	var allDiscoveredForName []matchedCandidate
	var matched []matchedCandidate
	sawCoreOrManaged := managed[launcherName]
	dedupe := map[string]bool{}
	for _, l := range seenMap[resolvedMachine] {
		if l.Name != launcherName || isExternalAdapterLauncher(l) {
			continue
		}
		if managed[l.Name] || classifyDiscoveredEntry(l) == entryClassCore {
			sawCoreOrManaged = true
			continue
		}
		src, kind := discoveredSourceAndKind(l)
		dk := src + "\x00" + l.Name
		if dedupe[dk] {
			continue
		}
		dedupe[dk] = true
		cand := matchedCandidate{launcher: l, source: src, kind: kind}
		allDiscoveredForName = append(allDiscoveredForName, cand)
		if sourceFilter == "" || src == sourceFilter {
			matched = append(matched, cand)
		}
	}

	if len(matched) == 0 {
		if len(allDiscoveredForName) > 0 && sourceFilter != "" {
			sources := make([]string, 0, len(allDiscoveredForName))
			for _, cand := range allDiscoveredForName {
				sources = append(sources, cand.source)
			}
			slices.Sort(sources)
			return nil, fmt.Errorf("discovered launcher %q on %s was not found with source %q (discovered sources: %s)", launcherName, resolvedMachine, sourceFilter, strings.Join(sources, ", "))
		}
		if sawCoreOrManaged {
			return nil, fmt.Errorf("launcher %q on %s is a core or Persona-managed launcher and is already enabled by default; %s only controls discovered external launchers", launcherName, resolvedMachine, discoveredOptInKey)
		}
		return nil, fmt.Errorf("discovered external launcher %q was not found on computer %s; call persona_settings get on %s to list discovered launchers", launcherName, resolvedMachine, discoveredOptInKey)
	}
	if len(matched) > 1 {
		sources := make([]string, 0, len(matched))
		for _, cand := range matched {
			sources = append(sources, cand.source)
		}
		slices.Sort(sources)
		return nil, fmt.Errorf("discovered launcher %q on %s matches multiple sources (%s); specify source", launcherName, resolvedMachine, strings.Join(sources, ", "))
	}

	cand := matched[0]
	hidden := c.HiddenLaunchers(ctx)
	isHidden := slices.Contains(hidden, cand.launcher.Name)
	if targetEnabled && isHidden {
		return nil, fmt.Errorf("discovered launcher %q on %s is hidden in launchers.hidden and would remain inactive; unhide it in Settings first", cand.launcher.Name, resolvedMachine)
	}

	cfg := c.discoveredOptIn(ctx)
	rule, hasRule := c.matchDiscoveredEntry(resolvedMachine, cand.launcher, cfg)
	currentlyEnabled := !isHidden && hasRule && rule.Enabled
	machineLabel := formatDiscoveredMachineLabel(resolvedMachine, dev)
	launcherLabel := formatDiscoveredLauncherLabel(cand.launcher)

	if currentlyEnabled == targetEnabled {
		state := "disabled"
		if targetEnabled {
			state = "enabled"
		}
		return &DiscoveredOptInProposal{
			summary: fmt.Sprintf("Discovered external launcher %s on %s is already %s.", launcherLabel, machineLabel, state),
		}, nil
	}
	if c.host.Store() == nil {
		return nil, errors.New("no database on this hub")
	}

	agent := cmp.Or(strings.TrimSpace(cand.launcher.Agent), viewAgent(LauncherView{Name: cand.launcher.Name, Agent: cand.launcher.Agent}))
	beforePreview := formatDiscoveredPreview(resolvedMachine, dev.Name, cand.launcher, cand.source, cand.kind, agent, currentlyEnabled)
	afterPreview := formatDiscoveredPreview(resolvedMachine, dev.Name, cand.launcher, cand.source, cand.kind, agent, targetEnabled)
	enabledRaw := json.RawMessage("false")
	if targetEnabled {
		enabledRaw = json.RawMessage("true")
	}
	applyReason := cmp.Or(reason, "approved via persona_settings")

	return &DiscoveredOptInProposal{
		before: beforePreview,
		after:  afterPreview,
		note:   reason,
		cardText: func(l i18n.Lang) string {
			details := formatDiscoveredCardDetails(l, cand.launcher, cand.source, cand.kind, agent)
			key := "assistant-settings_tool.change_discovered_opt_in_disable"
			if targetEnabled {
				key = "assistant-settings_tool.change_discovered_opt_in_enable"
			}
			return i18n.T(l, key, i18n.Args{
				"machine":  machineLabel,
				"launcher": launcherLabel,
				"details":  details,
			})
		},
		apply: func(ctx context.Context) (string, error) {
			_, err := c.updateDiscoveredOptIn(ctx, putDiscoveredRequest{
				Machine:    resolvedMachine,
				Source:     cand.source,
				Launcher:   cand.launcher.Name,
				EnabledRaw: enabledRaw,
				Reason:     applyReason,
			})
			if err != nil {
				return "", err
			}
			if targetEnabled {
				return fmt.Sprintf("Enabled discovered external launcher %s (%s) on %s.", launcherLabel, cand.source, machineLabel), nil
			}
			return fmt.Sprintf("Disabled discovered external launcher %s (%s) on %s.", launcherLabel, cand.source, machineLabel), nil
		},
	}, nil
}

func (c *Component) resolveDiscoveredMachine(query string, devByID map[string]assistantwire.Device, machineIDs []string) (string, assistantwire.Device, error) {
	for _, mid := range machineIDs {
		if mid == query {
			return mid, devByID[mid], nil
		}
	}
	for _, mid := range machineIDs {
		if c.host.SameMachine(mid, query) {
			return mid, devByID[mid], nil
		}
	}
	var byName []string
	for _, mid := range machineIDs {
		dev := devByID[mid]
		if dev.Name != "" && strings.EqualFold(strings.TrimSpace(dev.Name), query) {
			byName = append(byName, mid)
		}
	}
	if len(byName) == 1 {
		return byName[0], devByID[byName[0]], nil
	}
	if len(byName) > 1 {
		slices.Sort(byName)
		return "", assistantwire.Device{}, fmt.Errorf("computer name %q matches multiple computers (%s); specify the machine ID", query, strings.Join(byName, ", "))
	}
	if len(machineIDs) == 0 {
		return "", assistantwire.Device{}, fmt.Errorf("unknown computer %q (no computers with discovered launchers are available)", query)
	}
	known := slices.Clone(machineIDs)
	slices.Sort(known)
	return "", assistantwire.Device{}, fmt.Errorf("unknown computer %q (known computers: %s)", query, strings.Join(known, ", "))
}

func formatDiscoveredMachineLabel(machineID string, dev assistantwire.Device) string {
	name := strings.TrimSpace(dev.Name)
	if name == "" || name == machineID {
		return textfmt.Clip(machineID, 12)
	}
	return name
}

func formatDiscoveredLauncherLabel(l proto.Launcher) string {
	disp := strings.TrimSpace(l.DisplayName)
	if disp == "" || disp == l.Name {
		return l.Name
	}
	return fmt.Sprintf("%s (%s)", disp, l.Name)
}

func discoveredSourceKindI18nKey(kind proto.DiscoveredSourceKind) string {
	switch kind {
	case proto.DiscoveredSourceRuntimeSocket:
		return "assistant-settings_tool.discovered_opt_in_source_runtime_socket"
	case proto.DiscoveredSourceDesktopApp:
		return "assistant-settings_tool.discovered_opt_in_source_desktop_app"
	default:
		return "assistant-settings_tool.discovered_opt_in_source_shell_path"
	}
}

func formatDiscoveredCardDetails(l i18n.Lang, launcher proto.Launcher, source string, kind proto.DiscoveredSourceKind, agent string) string {
	parts := []string{i18n.T(l, discoveredSourceKindI18nKey(kind)) + ": " + source}
	if p := strings.TrimSpace(launcher.Path); p != "" {
		parts = append(parts, "path "+p)
	} else if launcher.ShellKind != "" {
		parts = append(parts, string(launcher.ShellKind)+" "+launcher.Name)
	}
	if agent != "" {
		parts = append(parts, "agent "+agent)
	}
	if model := strings.TrimSpace(launcher.Model); model != "" {
		parts = append(parts, "model "+model)
	}
	if baseURL := strings.TrimSpace(launcher.BaseURL); baseURL != "" {
		parts = append(parts, "base_url "+baseURL)
	}
	return textfmt.Clip(textfmt.OneLine(strings.Join(parts, ", ")), 200)
}

func formatDiscoveredPreview(machineID, machineName string, l proto.Launcher, source string, kind proto.DiscoveredSourceKind, agent string, enabled bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "machine: %s\n", machineID)
	if name := strings.TrimSpace(machineName); name != "" && name != machineID {
		fmt.Fprintf(&b, "machine_name: %s\n", name)
	}
	fmt.Fprintf(&b, "launcher: %s\n", l.Name)
	if disp := strings.TrimSpace(l.DisplayName); disp != "" && disp != l.Name {
		fmt.Fprintf(&b, "display_name: %s\n", disp)
	}
	fmt.Fprintf(&b, "source: %s (%s)\n", source, kind)
	if agent != "" {
		fmt.Fprintf(&b, "agent: %s\n", agent)
	}
	if l.ShellKind != "" {
		fmt.Fprintf(&b, "shell_kind: %s\n", l.ShellKind)
	}
	if p := strings.TrimSpace(l.Path); p != "" {
		fmt.Fprintf(&b, "path: %s\n", p)
	}
	if baseURL := strings.TrimSpace(l.BaseURL); baseURL != "" {
		fmt.Fprintf(&b, "base_url: %s\n", baseURL)
	}
	if model := strings.TrimSpace(l.Model); model != "" {
		fmt.Fprintf(&b, "model: %s\n", model)
	}
	fmt.Fprintf(&b, "enabled: %t", enabled)
	return b.String()
}
