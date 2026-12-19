package models

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// Discovered external launcher opt-in gate (execution.discovered_opt_in):
//
// Core entries (Persona-managed launchers / live channel projections and the four official native engine entries
// claude, codex, cursor, agy) remain visible by default. Auto-scanned external tools (runtime socket broadcasts such as
// dsh, embedded runtimes, sub-provider launchers, pi-web/pi-files, paseo, opencode; non-core CLI probes such as pi,
// omp, traex; desktop app shells claude-desktop and codex-app; and custom shell/PATH wrappers) stay inactive until
// explicitly opted in.
//
// On first read when execution.discovered_opt_in has never been initialized, seedGrandfatheredDiscovered scans active
// model_config.*, model_config.overrides.v1.task.* and model_profiles references and records auto_grandfathered=true
// only for actively referenced external entries so live schedules/profiles keep running without interruption. Once
// initialized, explicit removals or disables never re-seed.

const (
	discoveredOptInKey     = "execution.discovered_opt_in"
	discoveredOptInVersion = 1
)

type entryClass struct {
	value string
}

func (c entryClass) String() string { return c.value }

var (
	entryClassCore               = entryClass{value: "core"}
	entryClassDiscoveredExternal = entryClass{value: "discovered_external"}
)

type discoveredOptInEntry = proto.DiscoveredOptInEntry

// discoveredOptInStore is the JSON value persisted under execution.discovered_opt_in.
type discoveredOptInStore struct {
	Version     int                    `json:"version"`
	Initialized bool                   `json:"initialized,omitempty"`
	Enabled     []discoveredOptInEntry `json:"enabled"`
}

// discoveredOptInUpdate is one toggle entry accepted by PUT /api/v1/execution/discovered.
type discoveredOptInUpdate struct {
	Machine  string `json:"machine"`
	Source   string `json:"source,omitempty"`
	Launcher string `json:"launcher,omitempty"`
	Enabled  bool   `json:"enabled"`
	Reason   string `json:"reason,omitempty"`
}

// putDiscoveredRequest accepts either a single toggle (machine/source/launcher + boolean enabled),
// a batch of updates, or a full replacement list (enabled: [...]).
type putDiscoveredRequest struct {
	Machine    string                  `json:"machine,omitempty"`
	Source     string                  `json:"source,omitempty"`
	Launcher   string                  `json:"launcher,omitempty"`
	EnabledRaw json.RawMessage         `json:"enabled,omitempty"`
	Updates    []discoveredOptInUpdate `json:"updates,omitempty"`
	Reason     string                  `json:"reason,omitempty"`
}

func defaultDiscoveredOptInStore() discoveredOptInStore {
	return discoveredOptInStore{
		Version:     discoveredOptInVersion,
		Initialized: true,
		Enabled:     []discoveredOptInEntry{},
	}
}

func normalizeDiscoveredStore(st discoveredOptInStore) discoveredOptInStore {
	if st.Version <= 0 {
		st.Version = discoveredOptInVersion
	}
	if st.Enabled == nil {
		st.Enabled = []discoveredOptInEntry{}
	}
	return st
}

// classifyDiscoveredEntry distinguishes always-visible Core entries from auto-scanned external tools that require
// opt-in activation.
func classifyDiscoveredEntry(l proto.Launcher) entryClass {
	if isExternalAdapterLauncher(l) {
		return entryClassDiscoveredExternal
	}
	if l.IsAgyProfile() {
		return entryClassCore
	}
	src := compat.Source(l.Source)
	if src == "persona" {
		return entryClassCore
	}
	agent := strings.TrimSpace(l.Agent)
	name := strings.TrimSpace(l.Name)
	baseURL := strings.TrimSpace(l.BaseURL)
	if l.BuiltinCompanion && (agent == "" || agent == "agy") {
		return entryClassCore
	}
	if baseURL == "" {
		switch name {
		case "claude":
			if (agent == "" || agent == "claude") && (src == "" || src == "builtin" || src == "zshrc" || src == "path") {
				return entryClassCore
			}
		case "codex":
			if (agent == "" || agent == "codex") && (src == "" || src == "builtin" || src == "zshrc" || src == "path") {
				return entryClassCore
			}
		case "cursor":
			if (agent == "" || agent == "cursor") && (src == "" || src == "builtin" || src == "zshrc" || src == "path") {
				return entryClassCore
			}
		case "agy":
			if (agent == "" || agent == "agy") && (src == "" || src == "builtin" || src == "zshrc" || src == "path" || src == proto.HostAgy || src == "antigravity") {
				return entryClassCore
			}
		}
	}
	return entryClassDiscoveredExternal
}

func discoveredSourceAndKind(l proto.Launcher) (source string, kind proto.DiscoveredSourceKind) {
	src := cmp.Or(compat.Source(l.Source), "zshrc")
	switch {
	case src == proto.SourceClaudeDesktop || src == proto.SourceCodexApp:
		return src, proto.DiscoveredSourceDesktopApp
	case src == "zshrc" || src == "path":
		return src, proto.DiscoveredSourceShellPath
	default:
		return src, proto.DiscoveredSourceRuntimeSocket
	}
}

func discoveredSourceKindOf(source string) proto.DiscoveredSourceKind {
	src := compat.Source(source)
	switch {
	case src == proto.SourceClaudeDesktop || src == proto.SourceCodexApp:
		return proto.DiscoveredSourceDesktopApp
	case src == "" || src == "zshrc" || src == "path":
		return proto.DiscoveredSourceShellPath
	default:
		return proto.DiscoveredSourceRuntimeSocket
	}
}

func discoveredEntryKey(sourceKind proto.DiscoveredSourceKind, source, launcher string) string {
	prefix := "external"
	switch sourceKind {
	case proto.DiscoveredSourceRuntimeSocket:
		prefix = "runtime"
	case proto.DiscoveredSourceShellPath:
		prefix = "shell"
	case proto.DiscoveredSourceDesktopApp:
		prefix = "desktop"
	}
	return prefix + ":" + cmp.Or(strings.TrimSpace(source), "*") + ":" + cmp.Or(strings.TrimSpace(launcher), "*")
}

func isExternalAdapterLauncher(l proto.Launcher) bool {
	return proto.IsExternalLauncher(l.Name) || compat.Source(l.Source) == proto.ExternalLauncherSource
}

func evictMemoSetting(ctx context.Context, key string) {
	if m, ok := ctx.Value(SettingsMemoKey{}).(*settingsMemo); ok && m != nil {
		m.mu.Lock()
		delete(m.vals, key)
		m.mu.Unlock()
	}
}

func (c *Component) discoveredOptIn(ctx context.Context) discoveredOptInStore {
	st := c.host.Store()
	if st == nil {
		return defaultDiscoveredOptInStore()
	}
	var cfg discoveredOptInStore
	found, err := MemoSetting(ctx, st, discoveredOptInKey, &cfg)
	if err != nil {
		c.host.Logf("execution: read %s: %v", discoveredOptInKey, err)
		return defaultDiscoveredOptInStore()
	}
	if found && (cfg.Version >= discoveredOptInVersion || cfg.Initialized) {
		return normalizeDiscoveredStore(cfg)
	}
	return c.seedGrandfatheredDiscovered(ctx)
}

// seedGrandfatheredDiscovered initializes execution.discovered_opt_in exactly once when the key is absent or
// uninitialized. Only external launchers actively referenced by model_config.*, model_config.overrides.v1.task.*, or
// model_profiles are grandfathered with auto_grandfathered=true.
func (c *Component) seedGrandfatheredDiscovered(ctx context.Context) discoveredOptInStore {
	st := c.host.Store()
	if st == nil {
		return defaultDiscoveredOptInStore()
	}
	c.models.discoveredMu.Lock()
	defer c.models.discoveredMu.Unlock()

	var existing discoveredOptInStore
	found, err := st.Setting(ctx, discoveredOptInKey, &existing)
	if err != nil {
		c.host.Logf("execution: read %s for seed: %v", discoveredOptInKey, err)
		return defaultDiscoveredOptInStore()
	}
	if found && (existing.Version >= discoveredOptInVersion || existing.Initialized) {
		return normalizeDiscoveredStore(existing)
	}

	refs := c.discoveredActiveReferences(ctx)
	managed := map[string]bool{}
	for _, m := range c.StoredLaunchers(ctx) {
		managed[m.Name] = true
	}
	seenByMachine := c.discoveredSeenSnapshot(ctx)

	now := time.Now().UTC()
	entries := []discoveredOptInEntry{}
	seenKeys := map[string]bool{}

	for _, name := range slices.Sorted(maps.Keys(refs)) {
		if name == "" || proto.IsExternalLauncher(name) || managed[name] {
			continue
		}
		reason := "referenced by " + strings.Join(refs[name], ", ")
		matchedExternal := false
		sawCore := false
		for _, mid := range slices.Sorted(maps.Keys(seenByMachine)) {
			for _, l := range seenByMachine[mid] {
				if l.Name != name || isExternalAdapterLauncher(l) {
					continue
				}
				if classifyDiscoveredEntry(l) == entryClassCore {
					sawCore = true
					continue
				}
				matchedExternal = true
				src, kind := discoveredSourceAndKind(l)
				key := discoveredEntryKey(kind, src, l.Name)
				dedupe := mid + "\x00" + src + "\x00" + l.Name
				if seenKeys[dedupe] {
					continue
				}
				seenKeys[dedupe] = true
				entries = append(entries, discoveredOptInEntry{
					Key:               key,
					Machine:           mid,
					Source:            src,
					Launcher:          l.Name,
					Enabled:           true,
					AutoGrandfathered: true,
					Reason:            reason,
					UpdatedAt:         now,
				})
			}
		}
		if !matchedExternal && !sawCore && name != "claude" && name != "codex" && name != "cursor" && name != "agy" {
			dedupe := "*\x00\x00" + name
			if !seenKeys[dedupe] {
				seenKeys[dedupe] = true
				entries = append(entries, discoveredOptInEntry{
					Key:               discoveredEntryKey("", "", name),
					Machine:           "*",
					Launcher:          name,
					Enabled:           true,
					AutoGrandfathered: true,
					Reason:            reason,
					UpdatedAt:         now,
				})
			}
		}
	}

	out := discoveredOptInStore{
		Version:     discoveredOptInVersion,
		Initialized: true,
		Enabled:     entries,
	}
	if err := st.PutSetting(ctx, discoveredOptInKey, out); err != nil {
		c.host.Logf("execution: write seeded %s: %v", discoveredOptInKey, err)
	}
	evictMemoSetting(ctx, discoveredOptInKey)
	return out
}

// discoveredSeenSnapshot reads every computer's last-seen launcher list without triggering live node scans.
func (c *Component) discoveredSeenSnapshot(ctx context.Context) map[string][]proto.Launcher {
	out := map[string][]proto.Launcher{}
	c.models.ZshrcMu.Lock()
	for mid, list := range c.models.Zshrc {
		out[mid] = slices.Clone(list)
	}
	c.models.ZshrcMu.Unlock()
	if len(out) > 0 {
		return out
	}
	if st := c.host.Store(); st != nil {
		var persisted map[string][]proto.Launcher
		if found, err := st.Setting(ctx, LaunchersZshrcKey, &persisted); err == nil && found {
			for mid, list := range persisted {
				out[mid] = slices.Clone(list)
			}
		}
	}
	return out
}

// discoveredActiveReferences scans active model_config.*, model_config.overrides.v1.task.* and model_profiles and
// returns launcher name -> sorted reference labels.
func (s *Component) discoveredActiveReferences(ctx context.Context) map[string][]string {
	refs := map[string][]string{}
	addRef := func(launcher, ref string) {
		launcher = strings.TrimSpace(launcher)
		if launcher == "" || ref == "" {
			return
		}
		if !slices.Contains(refs[launcher], ref) {
			refs[launcher] = append(refs[launcher], ref)
		}
	}
	addBinding := func(b assistantwire.ModelBinding, ref string) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(b.Provider), "launcher."); ok && name != "" {
			addRef(name, ref)
		}
	}

	st := s.host.Store()
	if pstore, ok := st.(SettingsPrefixStore); ok && st != nil {
		if raw, err := pstore.SettingsPrefix(ctx, ModelKeyPrefix); err == nil {
			for _, key := range slices.Sorted(maps.Keys(raw)) {
				id, ok := modelRecordKeyID(key)
				if !ok || key != ModelRecordKey(id) {
					continue // skip retired dormant keys such as model_config.task.<id>
				}
				var rec ModelRecord
				if err := json.Unmarshal(raw[key], &rec); err != nil {
					continue
				}
				label := "model_config:" + id
				if taskID, isTask := strings.CutPrefix(id, "task."); isTask {
					label = "task:" + taskID
				}
				addBinding(rec.Binding, label)
			}
		}
	} else if st != nil {
		for _, id := range ModelConfigIDs {
			if rec, err := s.ModelRecord(ctx, id); err == nil {
				addBinding(rec.Binding, "model_config:"+id)
			}
		}
		for _, tv := range s.host.TaskViews(ctx) {
			if rec, err := s.ModelRecord(ctx, "task."+tv.ID); err == nil {
				addBinding(rec.Binding, "task:"+tv.ID)
			}
		}
	}

	if ps, _, err := s.ReadModelProfiles(ctx); err == nil {
		for _, p := range ps.Profiles {
			pname := cmp.Or(strings.TrimSpace(p.ID), strings.TrimSpace(p.Name))
			for _, pid := range slices.Sorted(maps.Keys(p.Purposes)) {
				addBinding(p.Purposes[pid], "profile:"+pname+"."+pid)
			}
			for _, tier := range slices.Sorted(maps.Keys(p.Tiers)) {
				ref := "profile:" + pname + ".tier." + tier
				for _, c := range p.Tiers[tier].List() {
					addRef(c.Launcher, ref)
					if ch := strings.TrimSpace(c.Channel); ch != "" {
						if name, ok := proto.ShellChannelLauncher(ch); ok && name != "" {
							addRef(name, ref)
						} else if rt, ok := proto.NativeChannelRuntime(ch); ok && rt != "" {
							addRef(rt, ref)
						}
					}
					if rt := strings.TrimSpace(c.Runtime); rt != "" {
						addRef(rt, ref)
					}
				}
			}
		}
	}

	if launcher, ok := s.host.SavedLauncher(ctx); ok && strings.TrimSpace(launcher) != "" {
		addRef(launcher, "assistant.settings")
	}

	for name := range refs {
		sort.Strings(refs[name])
	}
	return refs
}

func (c *Component) matchDiscoveredEntry(machine string, l proto.Launcher, cfg discoveredOptInStore) (discoveredOptInEntry, bool) {
	src, _ := discoveredSourceAndKind(l)
	machine = strings.TrimSpace(machine)
	var best discoveredOptInEntry
	bestRank := [4]int{}
	found := false
	for _, e := range cfg.Enabled {
		em := strings.TrimSpace(e.Machine)
		es := compat.Source(strings.TrimSpace(e.Source))
		el := strings.TrimSpace(e.Launcher)
		if em == "" || (es == "" && el == "") {
			continue
		}
		machineRank := 0
		switch {
		case machine != "" && (em == machine || c.host.SameMachine(em, machine)):
			machineRank = 2
		case em == "*":
			machineRank = 1
		default:
			continue
		}
		if es != "" && es != src {
			continue
		}
		if el != "" && el != l.Name {
			continue
		}
		targetRank := 1 // source only
		if es != "" && el != "" {
			targetRank = 3
		} else if el != "" {
			targetRank = 2
		}
		explicitRank := 0
		if !e.AutoGrandfathered {
			explicitRank = 1
		}
		// On an identical specificity tie, disabled beats enabled (fail-safe).
		denyTie := 0
		if !e.Enabled {
			denyTie = 1
		}
		rank := [4]int{machineRank, targetRank, explicitRank, denyTie}
		if !found || compareRank4(rank, bestRank) > 0 {
			best = e
			bestRank = rank
			found = true
		}
	}
	return best, found
}

func compareRank4(a, b [4]int) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] > b[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func (c *Component) isDiscoveredAllowedWith(machine string, l proto.Launcher, hidden []string, cfg discoveredOptInStore) bool {
	if c.discoveredAllowAll {
		return true
	}
	if isExternalAdapterLauncher(l) {
		return true
	}
	if classifyDiscoveredEntry(l) == entryClassCore {
		return true
	}
	if slices.Contains(hidden, l.Name) {
		return false
	}
	entry, ok := c.matchDiscoveredEntry(machine, l, cfg)
	return ok && entry.Enabled
}

// IsDiscoveredAllowed is the single opt-in gate shared by launcherViewsFrom, machineLaunchersFrom, execDeclOf,
// healthLaunchersOf, and claudeDesktopProvider.
func (c *Component) IsDiscoveredAllowed(ctx context.Context, machine string, l proto.Launcher) bool {
	if c.discoveredAllowAll {
		return true
	}
	if isExternalAdapterLauncher(l) {
		return true
	}
	if classifyDiscoveredEntry(l) == entryClassCore {
		return true
	}
	if slices.Contains(c.HiddenLaunchers(ctx), l.Name) {
		return false
	}
	return c.isDiscoveredAllowedWith(machine, l, nil, c.discoveredOptIn(ctx))
}

// pruneDisallowedHealthRecords removes legacy or stale health records whose launchers are discovered external tools
// that are not currently opted in. It reads settings before taking s.health.mu to avoid lock inversion.
func (c *Component) pruneDisallowedHealthRecords(ctx context.Context, machineFilter string) int {
	if c.discoveredAllowAll {
		return 0
	}
	managed := map[string]bool{}
	for _, m := range c.StoredLaunchers(ctx) {
		managed[m.Name] = true
	}
	hidden := c.HiddenLaunchers(ctx)
	cfg := c.discoveredOptIn(ctx)
	seen := c.discoveredSeenSnapshot(ctx)

	findSeen := func(machine, name, agent string) proto.Launcher {
		for _, l := range seen[machine] {
			if l.Name == name {
				return l
			}
		}
		return proto.Launcher{Name: name, Agent: agent}
	}

	b := &c.health
	b.Mu.Lock()
	defer b.Mu.Unlock()
	c.HealthLoadLocked(ctx)
	removed := 0
	for key, r := range b.Recs {
		if r == nil {
			continue
		}
		if machineFilter != "" && machineFilter != "*" && r.Machine != machineFilter && !c.host.SameMachine(r.Machine, machineFilter) {
			continue
		}
		if managed[r.Launcher] {
			continue
		}
		l := findSeen(r.Machine, r.Launcher, r.Agent)
		if !c.isDiscoveredAllowedWith(r.Machine, l, hidden, cfg) {
			delete(b.Recs, key)
			delete(b.RecheckAt, key)
			removed++
		}
	}
	if removed > 0 {
		c.healthSaveLocked(ctx)
	}
	return removed
}

func (c *Component) discoveredInventory(ctx context.Context) (devices []assistantwire.Device, devByID map[string]assistantwire.Device, seenMap map[string][]proto.Launcher, machineIDs []string) {
	devices = c.host.DeviceList(ctx)
	devByID = map[string]assistantwire.Device{}
	for _, d := range devices {
		devByID[d.ID] = d
	}

	seenMap = c.discoveredSeenSnapshot(ctx)
	if len(seenMap) == 0 && len(devices) > 0 {
		for _, z := range c.ZshrcLaunchers(ctx, false) {
			if len(z.Launchers) > 0 {
				seenMap[z.MachineID] = slices.Clone(z.Launchers)
			}
		}
	}
	// Include any machine from devices or launchers.zshrc snapshot.
	machineIDs = make([]string, 0, len(devices)+len(seenMap))
	seenMid := map[string]bool{}
	for _, d := range devices {
		if !seenMid[d.ID] {
			seenMid[d.ID] = true
			machineIDs = append(machineIDs, d.ID)
		}
	}
	for _, mid := range slices.Sorted(maps.Keys(seenMap)) {
		if !seenMid[mid] {
			seenMid[mid] = true
			machineIDs = append(machineIDs, mid)
		}
	}
	return devices, devByID, seenMap, machineIDs
}

// DiscoveredToolsView implements GET /api/v1/execution/discovered[?machine=].
func (c *Component) DiscoveredToolsView(ctx context.Context, machineFilter string) proto.DiscoveredToolsResponse {
	ctx = WithSettingsMemo(ctx)
	cfg := c.discoveredOptIn(ctx)
	hidden := c.HiddenLaunchers(ctx)
	refs := c.discoveredActiveReferences(ctx)
	managed := map[string]bool{}
	for _, m := range c.StoredLaunchers(ctx) {
		managed[m.Name] = true
	}

	_, devByID, seenMap, machineIDs := c.discoveredInventory(ctx)

	filter := strings.TrimSpace(machineFilter)
	tools := []proto.DiscoveredToolView{}
	machines := []proto.DiscoveredMachineView{}

	for _, mid := range machineIDs {
		if filter != "" && mid != filter && !c.host.SameMachine(mid, filter) {
			continue
		}
		dev := devByID[mid]
		mview := proto.DiscoveredMachineView{
			Machine: mid,
			Name:    dev.Name,
			Online:  dev.Online,
			Tools:   []proto.DiscoveredToolView{},
		}
		dedupe := map[string]bool{}
		for _, l := range seenMap[mid] {
			if l.Name == "" || managed[l.Name] || isExternalAdapterLauncher(l) {
				continue
			}
			if classifyDiscoveredEntry(l) == entryClassCore {
				continue
			}
			src, kind := discoveredSourceAndKind(l)
			dk := src + "\x00" + l.Name
			if dedupe[dk] {
				continue
			}
			dedupe[dk] = true

			isHidden := slices.Contains(hidden, l.Name)
			matched, hasRule := c.matchDiscoveredEntry(mid, l, cfg)
			enabled := !isHidden && hasRule && matched.Enabled
			tv := proto.DiscoveredToolView{
				Key:         discoveredEntryKey(kind, src, l.Name),
				Machine:     mid,
				MachineName: dev.Name,
				Online:      dev.Online,
				Launcher:    l.Name,
				DisplayName: l.DisplayName,
				Agent:       cmp.Or(l.Agent, viewAgent(LauncherView{Name: l.Name, Agent: l.Agent})),
				Source:      src,
				SourceKind:  kind,
				Enabled:     enabled,
				Hidden:      isHidden,
				References:  slices.Clone(refs[l.Name]),
			}
			if hasRule {
				tv.AutoGrandfathered = matched.AutoGrandfathered && enabled
				tv.Reason = matched.Reason
				tv.UpdatedAt = matched.UpdatedAt
			}
			mview.Tools = append(mview.Tools, tv)
			tools = append(tools, tv)
		}
		sort.Slice(mview.Tools, func(i, j int) bool {
			if mview.Tools[i].SourceKind != mview.Tools[j].SourceKind {
				return mview.Tools[i].SourceKind < mview.Tools[j].SourceKind
			}
			if mview.Tools[i].Source != mview.Tools[j].Source {
				return mview.Tools[i].Source < mview.Tools[j].Source
			}
			return mview.Tools[i].Launcher < mview.Tools[j].Launcher
		})
		if len(mview.Tools) > 0 || filter != "" {
			machines = append(machines, mview)
		}
	}
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].Machine != tools[j].Machine {
			return tools[i].Machine < tools[j].Machine
		}
		if tools[i].Source != tools[j].Source {
			return tools[i].Source < tools[j].Source
		}
		return tools[i].Launcher < tools[j].Launcher
	})

	entries := slices.Clone(cfg.Enabled)
	if entries == nil {
		entries = []discoveredOptInEntry{}
	}
	return proto.DiscoveredToolsResponse{
		Version:  cfg.Version,
		Tools:    tools,
		Machines: machines,
		Entries:  entries,
	}
}

var errInvalidDiscoveredRequest = errors.New("invalid discovered opt-in request")

// updateDiscoveredOptIn applies PUT /api/v1/execution/discovered idempotently, invalidates the launcher list cache,
// and prunes health records for newly disabled external tools.
func (c *Component) updateDiscoveredOptIn(ctx context.Context, req putDiscoveredRequest) (proto.DiscoveredToolsResponse, error) {
	st := c.host.Store()
	if st == nil {
		return proto.DiscoveredToolsResponse{}, errors.New("no database")
	}

	raw := strings.TrimSpace(string(req.EnabledRaw))
	var replaceEntries []discoveredOptInEntry
	isReplace := false
	var updates []discoveredOptInUpdate

	switch {
	case len(req.Updates) > 0:
		updates = req.Updates
	case raw != "" && strings.HasPrefix(raw, "["):
		if err := json.Unmarshal(req.EnabledRaw, &replaceEntries); err != nil {
			return proto.DiscoveredToolsResponse{}, fmt.Errorf("%w: %v", errInvalidDiscoveredRequest, err)
		}
		isReplace = true
	case raw == "true" || raw == "false":
		updates = []discoveredOptInUpdate{{
			Machine:  req.Machine,
			Source:   req.Source,
			Launcher: req.Launcher,
			Enabled:  raw == "true",
			Reason:   req.Reason,
		}}
	default:
		return proto.DiscoveredToolsResponse{}, fmt.Errorf("%w: provide enabled (boolean or array) or updates", errInvalidDiscoveredRequest)
	}

	now := time.Now().UTC()
	var invalidateMachine string
	if isReplace {
		normalized := make([]discoveredOptInEntry, 0, len(replaceEntries))
		for _, e := range replaceEntries {
			e.Machine = strings.TrimSpace(e.Machine)
			e.Source = compat.Source(strings.TrimSpace(e.Source))
			e.Launcher = strings.TrimSpace(e.Launcher)
			e.Reason = strings.TrimSpace(e.Reason)
			if e.Machine == "" || (e.Source == "" && e.Launcher == "") {
				return proto.DiscoveredToolsResponse{}, fmt.Errorf("%w: each entry needs machine and source or launcher", errInvalidDiscoveredRequest)
			}
			if e.Key == "" {
				e.Key = discoveredEntryKey(discoveredSourceKindOf(e.Source), e.Source, e.Launcher)
			}
			if e.UpdatedAt.IsZero() {
				e.UpdatedAt = now
			}
			normalized = append(normalized, e)
		}
		c.models.discoveredMu.Lock()
		next := discoveredOptInStore{
			Version:     discoveredOptInVersion,
			Initialized: true,
			Enabled:     normalized,
		}
		err := st.PutSetting(ctx, discoveredOptInKey, next)
		c.models.discoveredMu.Unlock()
		if err != nil {
			return proto.DiscoveredToolsResponse{}, err
		}
		invalidateMachine = ""
	} else {
		// Validate all updates first.
		for i := range updates {
			updates[i].Machine = strings.TrimSpace(updates[i].Machine)
			updates[i].Source = compat.Source(strings.TrimSpace(updates[i].Source))
			updates[i].Launcher = strings.TrimSpace(updates[i].Launcher)
			updates[i].Reason = strings.TrimSpace(updates[i].Reason)
			if updates[i].Machine == "" || (updates[i].Source == "" && updates[i].Launcher == "") {
				return proto.DiscoveredToolsResponse{}, fmt.Errorf("%w: each update needs machine and source or launcher", errInvalidDiscoveredRequest)
			}
		}
		// Ensure initial grandfathering runs before mutating a single entry so unrelated active bindings stay intact.
		_ = c.discoveredOptIn(ctx)

		c.models.discoveredMu.Lock()
		var cur discoveredOptInStore
		_, err := st.Setting(ctx, discoveredOptInKey, &cur)
		if err != nil {
			c.models.discoveredMu.Unlock()
			return proto.DiscoveredToolsResponse{}, err
		}
		cur = normalizeDiscoveredStore(cur)
		cur.Initialized = true

		touchedMachines := map[string]bool{}
		for _, u := range updates {
			touchedMachines[u.Machine] = true
			cur.Enabled = applyDiscoveredUpdate(cur.Enabled, u, now)
		}
		err = st.PutSetting(ctx, discoveredOptInKey, cur)
		c.models.discoveredMu.Unlock()
		if err != nil {
			return proto.DiscoveredToolsResponse{}, err
		}
		if len(touchedMachines) == 1 {
			for m := range touchedMachines {
				if m != "*" {
					invalidateMachine = m
				}
			}
		}
	}

	evictMemoSetting(ctx, discoveredOptInKey)
	c.InvalidateLauncherListCache(invalidateMachine)
	c.pruneDisallowedHealthRecords(ctx, invalidateMachine)
	c.host.ProfileChanged(ctx)
	c.pushCursorHistory(ctx, invalidateMachine) // the computers' Cursor CLI history follows the opt-in

	resp := c.DiscoveredToolsView(ctx, "")
	resp.OK = true
	return resp, nil
}

func applyDiscoveredUpdate(entries []discoveredOptInEntry, u discoveredOptInUpdate, now time.Time) []discoveredOptInEntry {
	key := discoveredEntryKey(discoveredSourceKindOf(u.Source), u.Source, u.Launcher)
	// Remove exact existing entries for the same (machine, source, launcher) tuple.
	out := make([]discoveredOptInEntry, 0, len(entries)+1)
	for _, e := range entries {
		em := strings.TrimSpace(e.Machine)
		es := compat.Source(strings.TrimSpace(e.Source))
		el := strings.TrimSpace(e.Launcher)
		if em == u.Machine && es == u.Source && el == u.Launcher {
			continue
		}
		// When explicitly disabling a wildcard entry for a launcher, also clear any auto-grandfathered wildcard entry
		// targeting that launcher without a source restriction.
		if !u.Enabled && u.Machine == "*" && u.Launcher != "" && e.AutoGrandfathered && em == "*" && el == u.Launcher && es == "" {
			continue
		}
		out = append(out, e)
	}
	if u.Enabled {
		out = append(out, discoveredOptInEntry{
			Key:               key,
			Machine:           u.Machine,
			Source:            u.Source,
			Launcher:          u.Launcher,
			Enabled:           true,
			AutoGrandfathered: false,
			Reason:            u.Reason,
			UpdatedAt:         now,
		})
		return out
	}
	// When disabling, only keep an explicit enabled=false override if a broader enabled rule still matches this target
	// (e.g. wildcard machine "*" or source-wide rule). Otherwise simply leaving it absent keeps the store minimal and
	// clean while Initialized=true guarantees it will never be auto-re-seeded.
	needsExplicitDeny := false
	for _, e := range out {
		if !e.Enabled {
			continue
		}
		em := strings.TrimSpace(e.Machine)
		es := compat.Source(strings.TrimSpace(e.Source))
		el := strings.TrimSpace(e.Launcher)
		machineCovers := em == "*" || em == u.Machine
		sourceCovers := es == "" || es == u.Source
		launcherCovers := el == "" || el == u.Launcher
		if machineCovers && sourceCovers && launcherCovers {
			needsExplicitDeny = true
			break
		}
	}
	if needsExplicitDeny {
		out = append(out, discoveredOptInEntry{
			Key:               key,
			Machine:           u.Machine,
			Source:            u.Source,
			Launcher:          u.Launcher,
			Enabled:           false,
			AutoGrandfathered: false,
			Reason:            u.Reason,
			UpdatedAt:         now,
		})
	}
	return out
}
