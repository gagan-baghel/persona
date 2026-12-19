// Package kernel is the host side of the module contract (internal/modapi; docs/architecture/core-and-modules.md):
// it loads the built-in modules that are compiled in and switched on, serves modapi.Host to each, and answers the
// core's questions about what they added. The core asks the kernel, never a module's package: a module that is not
// loaded is absent (no setting, no schedule contribution, nothing).
package kernel

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"net/http"
	"slices"
	"sync"

	"github.com/nwverse/persona/server/internal/modapi"
)

var (
	builtinMu sync.Mutex
	builtin   func() []modapi.Module
)

// Provide sets where Builtin comes from. Only the composition root calls it (internal/modules/all, from its init),
// so a binary has exactly the modules that root lists and its build tags keep.
func Provide(list func() []modapi.Module) {
	builtinMu.Lock()
	defer builtinMu.Unlock()
	builtin = list
}

// Builtin are the modules compiled into this binary, in the composition root's order; none when nothing links
// internal/modules/all (a core-only test binary).
func Builtin() []modapi.Module {
	builtinMu.Lock()
	list := builtin
	builtinMu.Unlock()
	if list == nil {
		return nil
	}
	return slices.Clone(list())
}

// served are the manifest slots this host serves: a module that declares any other slot is not loaded, so nothing
// it expects goes missing quietly. The rest of modapi.Info is declared but not yet served.
func served(info modapi.Info) error {
	if info.Feature != "" && info.Feature != "module."+info.ID {
		return fmt.Errorf("feature %q must name its own module as %q", info.Feature, "module."+info.ID)
	}
	unserved := map[string][]string{"prompt_sections": info.PromptSections,
		"shell_places": info.ShellPlaces, "chat_card_kinds": info.ChatCardKinds, "composer_actions": info.ComposerActions,
		"chat_accessories": info.ChatAccessories, "db_migrations": info.DBMigrations,
		"i18n_namespaces": info.I18nNamespaces, "node_programs": info.NodePrograms, "channel_kinds": info.ChannelKinds,
		"frame_handlers": info.FrameHandlers, "push_categories": info.PushCategories}
	var names []string
	for name, list := range unserved {
		if len(list) > 0 {
			names = append(names, name)
		}
	}
	for _, name := range info.Schedules {
		names = append(names, "schedules "+name)
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	return fmt.Errorf("declares slots this host does not serve yet: %v", names)
}

const switchedOffReason = "switched off"

// Kernel is an immutable index of the loaded modules and what they added.
type Kernel struct {
	manifests []modapi.Info
	loaded    []LoadedModule
	optIn     []string // ids of valid built-in modules handed to NewWithOptions with "default": "off"
	hot       []string
	skipped   map[string]string // id → why it is not loaded
	settings  map[string]modapi.Setting

	routes     map[string]http.HandlerFunc
	routeOrder []string
	tools      map[string]*modapi.MCPTool
	toolOrder  []string
	jobs       map[string]modapi.BackgroundJob
	jobOrder   []string
	ports      modapi.Ports
}

// LoadedModule is the runtime identity and feature flag of an admitted built-in.
type LoadedModule struct {
	ID      string
	Feature string
}

// New loads mods without runtime core ports (registration-only tests).
func New(mods []modapi.Module, off func(id string) bool, logf func(format string, args ...any)) *Kernel {
	return NewWithPorts(mods, off, modapi.Ports{}, logf)
}

// NewWithPorts loads mods with the narrow core ports in ports.
func NewWithPorts(mods []modapi.Module, off func(id string) bool, ports modapi.Ports, logf func(format string, args ...any)) *Kernel {
	return NewLoader(mods, ports, logf).Load(off, nil)
}

// Loader keeps a manager's module instances, ports and successful registrations. Only the manager's serialized
// publisher uses it after startup. Each Load builds a separate index over those contributions.
type Loader struct {
	modules       []modapi.Module
	ports         modapi.Ports
	logf          func(string, ...any)
	registrations map[string]*host
}

func NewLoader(mods []modapi.Module, ports modapi.Ports, logf func(string, ...any)) *Loader {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Loader{modules: slices.Clone(mods), ports: ports, logf: logf, registrations: make(map[string]*host)}
}

// Check reserves the routes and tool names of one module in the host namespace. It runs after all other
// admission checks. A nil result commits the whole module.
type Check func(routes iter.Seq2[string, http.HandlerFunc], tools []string) error

// Load admits the enabled modules in dependency order and checks their contributions against the host namespace.
func (l *Loader) Load(off func(string) bool, check Check) *Kernel {
	logf := l.logf
	k := &Kernel{skipped: map[string]string{}, settings: map[string]modapi.Setting{}, routes: map[string]http.HandlerFunc{}, tools: map[string]*modapi.MCPTool{}, jobs: map[string]modapi.BackgroundJob{}, ports: l.ports}
	skip := func(id, why string) {
		k.skipped[id] = why
		if why != switchedOffReason {
			logf("module %s not loaded: %s", id, why)
		}
	}
	type candidate struct {
		m    modapi.Module
		info modapi.Info
	}
	var pending []candidate
	seen := map[string]bool{}
	for _, m := range l.modules {
		info := m.Info()
		why := ""
		switch {
		case info.ID == "":
			logf("module without an id not loaded")
			continue
		case seen[info.ID]:
			logf("module %s listed twice: the later entry is ignored", info.ID)
			continue
		case info.API != modapi.API:
			why = fmt.Sprintf("written for module API %d, this host serves %d", info.API, modapi.API)
		case info.Origin != modapi.OriginBuiltin:
			why = fmt.Sprintf("origin %q: only built-in modules load here", info.Origin)
		case !info.Default.Valid():
			why = fmt.Sprintf("default %q: must be %q or %q", info.Default, modapi.DefaultOn, modapi.DefaultOff)
		}
		seen[info.ID] = true
		k.manifests = append(k.manifests, info)
		if why == "" && info.DefaultOff() {
			k.optIn = append(k.optIn, info.ID)
		}
		if why == "" && info.HotReload {
			k.hot = append(k.hot, info.ID)
		}
		if why == "" && off != nil && off(info.ID) {
			why = switchedOffReason
		}
		if why == "" {
			if err := served(info); err != nil {
				why = err.Error()
			}
		}
		if why != "" {
			skip(info.ID, why)
			continue
		}
		pending = append(pending, candidate{m, info})
	}
	waiting := func(id string) bool {
		return slices.ContainsFunc(pending, func(c candidate) bool { return c.info.ID == id })
	}
	// Each round registers the first module whose needs are loaded and whose wants are not still waiting; when none
	// is (wants in a cycle), the first whose needs are loaded. A module whose needs can no longer load is left out.
	for len(pending) > 0 {
		next := -1
		for _, strict := range []bool{true, false} {
			next = slices.IndexFunc(pending, func(c candidate) bool {
				return !slices.ContainsFunc(c.info.Needs, func(n string) bool { return !k.Loaded(n) }) &&
					(!strict || !slices.ContainsFunc(c.info.Wants, waiting))
			})
			if next >= 0 {
				break
			}
		}
		if next < 0 {
			for _, c := range pending {
				for _, n := range c.info.Needs {
					if !k.Loaded(n) {
						skip(c.info.ID, "needs "+n+", which is not loaded")
						break
					}
				}
			}
			break
		}
		c := pending[next]
		pending = slices.Delete(pending, next, next+1)
		h := l.registrations[c.info.ID]
		if h == nil {
			h = &host{info: c.info, settings: map[string]modapi.Setting{}, routes: map[string]http.HandlerFunc{}, tools: map[string]*modapi.MCPTool{}, jobs: map[string]modapi.BackgroundJob{}, ports: l.ports, logf: logf}
			if err := c.m.Register(h); err != nil {
				skip(c.info.ID, "register: "+err.Error())
				continue
			}
			l.registrations[c.info.ID] = h
		}
		if err := k.take(h, check); err != nil {
			skip(c.info.ID, err.Error())
			continue
		}
		k.loaded = append(k.loaded, LoadedModule{ID: c.info.ID, Feature: c.info.Feature})
	}
	return k
}

// take keeps what h was given, all of it or nothing.
func (k *Kernel) take(h *host, check Check) error {
	for key := range h.settings {
		if _, ok := k.settings[key]; ok {
			return fmt.Errorf("setting %s is another module's", key)
		}
	}
	for pattern := range h.routes {
		if _, ok := k.routes[pattern]; ok {
			return fmt.Errorf("route %s is another module's", pattern)
		}
	}
	for name := range h.tools {
		if _, ok := k.tools[name]; ok {
			return fmt.Errorf("tool %s is another module's", name)
		}
	}
	for name := range h.jobs {
		if _, ok := k.jobs[name]; ok {
			return fmt.Errorf("background job %s is another module's", name)
		}
	}
	if check != nil {
		if err := check(h.eachRoute, h.toolOrder); err != nil {
			return err
		}
	}
	for key, s := range h.settings {
		k.settings[key] = s
	}
	for pattern, handler := range h.routes {
		k.routes[pattern] = handler
	}
	k.routeOrder = append(k.routeOrder, h.routeOrder...)
	for name, tool := range h.tools {
		k.tools[name] = tool
	}
	k.toolOrder = append(k.toolOrder, h.toolOrder...)
	for name, job := range h.jobs {
		k.jobs[name] = job
	}
	k.jobOrder = append(k.jobOrder, h.jobOrder...)
	return nil
}

// Loaded says whether module id is loaded.
func (k *Kernel) Loaded(id string) bool {
	return k != nil && slices.ContainsFunc(k.loaded, func(m LoadedModule) bool { return m.ID == id })
}

// Modules lists the admitted modules in load order.
func (k *Kernel) Modules() []LoadedModule {
	if k == nil {
		return nil
	}
	return slices.Clone(k.loaded)
}

// Manifests returns the compiled manifests, including modules left out of the running kernel.
func (k *Kernel) Manifests() []modapi.Info {
	return slices.Clone(k.manifests)
}

// Rejected reports that loading this module failed for a reason beyond its switch.
func (k *Kernel) Rejected(id string) bool {
	why := k.Skipped(id)
	return why != "" && why != switchedOffReason
}

// ColdMatchesSwitch reports whether the desired switch matches the cold modules in this build.
func (k *Kernel) ColdMatchesSwitch(off []string) bool {
	for _, m := range k.loaded {
		if !slices.Contains(k.hot, m.ID) && slices.Contains(off, m.ID) {
			return false
		}
	}
	for id := range k.skipped {
		if !slices.Contains(k.hot, id) && !slices.Contains(off, id) {
			return false
		}
	}
	return true
}

// HotModules lists the compiled modules that declare hot reload, including ones that are off.
func (k *Kernel) HotModules() []string { return slices.Clone(k.hot) }

// SameColdModules reports whether both indexes admit the same cold modules.
func (k *Kernel) SameColdModules(other *Kernel) bool {
	for _, pair := range [][2]*Kernel{{k, other}, {other, k}} {
		for _, m := range pair[0].loaded {
			if !slices.Contains(k.hot, m.ID) && !pair[1].Loaded(m.ID) {
				return false
			}
		}
	}
	return true
}

// OptIn are the ids of the valid built-in modules whose manifest declares "default": "off",
// in input order.
func (k *Kernel) OptIn() []string {
	if k == nil {
		return nil
	}
	return slices.Clone(k.optIn)
}

// Skipped is why module id, compiled in, is not loaded ("" when it is loaded or not compiled in).
func (k *Kernel) Skipped(id string) string {
	if k == nil {
		return ""
	}
	return k.skipped[id]
}

// Setting is the loaded module setting key, if any.
func (k *Kernel) Setting(key string) (modapi.Setting, bool) {
	if k == nil {
		return modapi.Setting{}, false
	}
	s, ok := k.settings[key]
	return s, ok
}

// HubRoutes are the loaded modules' route patterns in registration order.
func (k *Kernel) HubRoutes() []string {
	if k == nil {
		return nil
	}
	return slices.Clone(k.routeOrder)
}

// HubRoute is a loaded module's handler for pattern.
func (k *Kernel) HubRoute(pattern string) (http.HandlerFunc, bool) {
	if k == nil {
		return nil, false
	}
	handler, ok := k.routes[pattern]
	return handler, ok
}

// OwnerWordsProgress is the progress conversation over the queue of the owner's words the kernel hands its modules
// (modapi.Ports.OwnerUtterances), for the core's own calls into it (the presence signal, the progress card's form);
// modapi.NoOwnerWordsProgress without a queue, or without a kernel.
func (k *Kernel) OwnerWordsProgress() modapi.OwnerWordsProgressPort {
	if k == nil || k.ports.OwnerUtterances == nil {
		return modapi.NoOwnerWordsProgress{}
	}
	return k.ports.OwnerUtterances.OwnerWordsProgress()
}

// MCPTools are the loaded modules' tools in registration order.
func (k *Kernel) MCPTools() []modapi.MCPTool {
	if k == nil {
		return nil
	}
	out := make([]modapi.MCPTool, 0, len(k.toolOrder))
	for _, name := range k.toolOrder {
		tool, _ := k.MCPTool(name)
		out = append(out, tool)
	}
	return out
}

// MCPTool is a loaded module's tool by name.
func (k *Kernel) MCPTool(name string) (modapi.MCPTool, bool) {
	if k == nil {
		return modapi.MCPTool{}, false
	}
	stored, ok := k.tools[name]
	if !ok {
		return modapi.MCPTool{}, false
	}
	tool := *stored
	tool.InputSchema = slices.Clone(tool.InputSchema)
	return tool, true
}

// SameMCPTools compares the admitted tool registrations. Dynamic availability is evaluated for each caller.
func (k *Kernel) SameMCPTools(other *Kernel) bool { return maps.Equal(k.tools, other.tools) }

// BackgroundJobs are the loaded modules' loops in registration order.
func (k *Kernel) BackgroundJobs() []modapi.BackgroundJob {
	if k == nil {
		return nil
	}
	out := make([]modapi.BackgroundJob, 0, len(k.jobOrder))
	for _, name := range k.jobOrder {
		out = append(out, k.jobs[name])
	}
	return out
}

// host is modapi.Host for one module while it registers: it takes only what the module's manifest declares.
type host struct {
	info     modapi.Info
	settings map[string]modapi.Setting

	routes     map[string]http.HandlerFunc
	routeOrder []string
	tools      map[string]*modapi.MCPTool
	toolOrder  []string
	jobs       map[string]modapi.BackgroundJob
	jobOrder   []string
	ports      modapi.Ports
	logf       func(format string, args ...any)
}

func (h *host) Logf(format string, args ...any)            { h.logf(h.info.ID+": "+format, args...) }
func (h *host) Tasks() modapi.TaskPort                     { return h.ports.Tasks }
func (h *host) Todos() modapi.TodoPort                     { return h.ports.Todos }
func (h *host) Prompts() modapi.PromptPort                 { return h.ports.Prompts }
func (h *host) OwnerUtterances() modapi.OwnerUtterancePort { return h.ports.OwnerUtterances }

func (h *host) AddSetting(s modapi.Setting) error {
	switch {
	case !slices.Contains(h.info.Settings, s.Key):
		return fmt.Errorf("setting %q is not in the manifest's settings", s.Key)
	case s.Value == nil || s.Check == nil || s.Describe == nil:
		return fmt.Errorf("setting %q needs Value, Check and Describe", s.Key)
	}
	if _, ok := h.settings[s.Key]; ok {
		return fmt.Errorf("setting %q added twice", s.Key)
	}
	h.settings[s.Key] = s
	return nil
}

func (h *host) AddHubRoute(pattern string, handler http.HandlerFunc) error {
	switch {
	case !slices.Contains(h.info.HubRoutes, pattern):
		return fmt.Errorf("route %q is not in the manifest's hub_routes", pattern)
	case handler == nil:
		return fmt.Errorf("route %q needs a handler", pattern)
	}
	if _, ok := h.routes[pattern]; ok {
		return fmt.Errorf("route %q added twice", pattern)
	}
	h.routes[pattern] = handler
	h.routeOrder = append(h.routeOrder, pattern)
	return nil
}

func (h *host) eachRoute(yield func(string, http.HandlerFunc) bool) {
	for _, pattern := range h.routeOrder {
		if !yield(pattern, h.routes[pattern]) {
			return
		}
	}
}

func (h *host) AddMCPTool(tool modapi.MCPTool) error {
	name := tool.Name
	switch {
	case !slices.Contains(h.info.MCPTools, name):
		return fmt.Errorf("tool %q is not in the manifest's mcp_tools", name)
	case tool.Run == nil:
		return fmt.Errorf("tool %q needs a handler", name)
	}
	if _, ok := h.tools[name]; ok {
		return fmt.Errorf("tool %q added twice", name)
	}
	tool.InputSchema = slices.Clone(tool.InputSchema)
	h.tools[name] = &tool
	h.toolOrder = append(h.toolOrder, name)
	return nil
}

func (h *host) AddBackgroundJob(name string, run func(context.Context) error) error {
	switch {
	case !slices.Contains(h.info.BackgroundJobs, name):
		return fmt.Errorf("background job %q is not in the manifest's background_jobs", name)
	case run == nil:
		return fmt.Errorf("background job %q needs a run function", name)
	}
	if _, ok := h.jobs[name]; ok {
		return fmt.Errorf("background job %q added twice", name)
	}
	h.jobs[name] = modapi.BackgroundJob{Owner: h.info.ID, Name: name, Run: run}
	h.jobOrder = append(h.jobOrder, name)
	return nil
}
