// Package modruntime publishes a manager's effective built-in module contributions.
//
//persona:layer application
package modruntime

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/update"
)

// Runtime owns the loader, core route bindings and jobs of one manager. Bind, then Load during construction.
// After Load the settings coordinator is the only publisher. Requests take a snapshot without a lock.
type Runtime struct {
	active    atomic.Pointer[Snapshot]
	loader    *kernel.Loader
	core      []routeBinding
	coreTools map[string]bool
	wrap      func(string, http.HandlerFunc) http.HandlerFunc
	logf      func(string, ...any)
	jobs      kernel.Jobs
}

// Snapshot is one generation of the manager HTTP router, admitted modules and advertised features.
type Snapshot struct {
	kernel   *kernel.Kernel
	mux      *http.ServeMux
	routes   []string
	features []string
	off      []string // cold choices at boot and hot choices applied to this snapshot
}

// Load publishes the startup snapshot. Only this call supplies ports and module instances to the loader.
func (r *Runtime) Load(mods []modapi.Module, off []string, ports modapi.Ports, coreTools map[string]bool,
	wrap func(string, http.HandlerFunc) http.HandlerFunc, logf func(string, ...any)) {
	if mods == nil {
		mods = kernel.Builtin()
	}
	r.loader = kernel.NewLoader(mods, ports, logf)
	r.coreTools = coreTools
	r.wrap = wrap
	r.logf = logf
	next := r.build(slices.Clone(off))
	r.active.Store(next)
	r.logf("modules: loaded %s", LoadedNames(next.kernel))
}

// Current returns the currently published generation.
func (r *Runtime) Current() *Snapshot { return r.active.Load() }

type snapshotKey struct{ runtime *Runtime }

// Capture pins the contributions used by nested reads for the life of one request.
func (r *Runtime) Capture(ctx context.Context) context.Context {
	key := snapshotKey{r}
	if _, captured := ctx.Value(key).(*Snapshot); captured {
		return ctx
	}
	return context.WithValue(ctx, key, r.Current())
}

// For returns a request's captured snapshot, or the current one for a standalone read.
func (r *Runtime) For(ctx context.Context) *Snapshot {
	if snapshot, captured := ctx.Value(snapshotKey{r}).(*Snapshot); captured {
		return snapshot
	}
	return r.Current()
}

// Kernel is the immutable contribution index. Before Load it is nil.
func (s *Snapshot) Kernel() *kernel.Kernel {
	if s == nil {
		return nil
	}
	return s.kernel
}

// Routes gives the admitted relay patterns, in registration order.
func (s *Snapshot) Routes() []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s.routes)
}

// Features gives the effective module flags for manager.hello and manager.status.
func (s *Snapshot) Features() []string {
	if s == nil {
		return []string{"modules"}
	}
	return slices.Clone(s.features)
}

// SwitchedOff reports whether the module choice applied in this snapshot is off.
func (s *Snapshot) SwitchedOff(id string) bool { return slices.Contains(s.off, id) }

// Switch is the effective choice read by provider seams. Cold choices still reflect startup. A nil snapshot (before
// Load) yields the zero Set, which has every module on.
func (s *Snapshot) Switch() moduleswitch.Set {
	if s == nil {
		return moduleswitch.Set{}
	}
	return moduleswitch.Off(s.off...)
}

// SwitchView reports the saved choices and the contributions loaded in this generation.
func (s *Snapshot) SwitchView(sw settings.ModuleSwitch) assistantwire.ModuleSwitchView {
	loaded := []string{}
	for _, mod := range s.kernel.Modules() {
		loaded = append(loaded, mod.ID)
	}
	slices.Sort(loaded)
	hot := s.kernel.HotModules()
	slices.Sort(hot)
	return assistantwire.ModuleSwitchView{
		Enabled: append([]string{}, sw.Enabled...), Disabled: sw.Disabled, OptIn: settings.ModuleOptIns(s.kernel.OptIn()), Loaded: loaded,
		RestartRequired: s.RestartRequired(sw), HotReload: hot,
	}
}

// RestartRequired reports whether cold built-ins or startup-only provider and client choices are out of sync.
func (s *Snapshot) RestartRequired(sw settings.ModuleSwitch) bool {
	off := sw.OffFor(settings.ModuleOptIns(s.kernel.OptIn()))
	if !s.kernel.ColdMatchesSwitch(off) {
		return true
	}
	hot := s.kernel.HotModules()
	pending := func(id string) bool {
		return !slices.Contains(hot, id) && s.SwitchedOff(id) != slices.Contains(off, id)
	}
	for _, provider := range modapi.ExtensionModules() {
		if pending(string(provider.ID)) {
			return true
		}
	}
	for _, id := range modapi.ClientModules() {
		if clientModuleInEdition(id) && pending(id) {
			return true
		}
	}
	return false
}

// HotMatchesSwitch reports whether all saved hot choices have been applied.
func (s *Snapshot) HotMatchesSwitch(sw settings.ModuleSwitch) bool {
	return slices.Equal(s.off, s.withHotChoices(sw))
}

// Publish applies saved hot choices. The callback runs after publication and schedules change notifications.
// A switch that cannot be admitted leaves the current snapshot serving. The saved value remains available to retry.
func (r *Runtime) Publish(sw settings.ModuleSwitch, changed func(toolsChanged bool)) error {
	before := r.Current()
	off := before.withHotChoices(sw)
	if slices.Equal(off, before.off) {
		return nil
	}
	next := r.build(off)
	if !before.kernel.SameColdModules(next.kernel) {
		return i18n.Err("assistant-profile.module_switch_live_conflict")
	}
	for _, id := range before.kernel.HotModules() {
		if !slices.Contains(off, id) && (slices.Contains(before.off, id) || before.kernel.Loaded(id)) && !next.kernel.Loaded(id) {
			return i18n.Err("assistant-profile.module_switch_live_unavailable", i18n.Args{"id": id})
		}
	}
	r.active.Store(next)
	changed(!before.kernel.SameMCPTools(next.kernel))
	r.jobs.Reconcile()
	return nil
}

func (s *Snapshot) withHotChoices(sw settings.ModuleSwitch) []string {
	desired := sw.OffFor(settings.ModuleOptIns(s.kernel.OptIn()))
	off := slices.Clone(s.off)
	for _, id := range s.kernel.HotModules() {
		switch {
		case slices.Contains(desired, id) && !slices.Contains(off, id):
			off = append(off, id)
		case !slices.Contains(desired, id):
			off = slices.DeleteFunc(off, func(held string) bool { return held == id })
		}
	}
	return off
}

func (r *Runtime) build(off []string) *Snapshot {
	builder := routeBuilder{bindings: slices.Clone(r.core), wrap: r.wrap, coreTools: r.coreTools}
	k := r.loader.Load(func(id string) bool { return slices.Contains(off, id) }, builder.admit)
	routes := make([]string, 0, len(builder.bindings))
	for _, route := range builder.bindings {
		if route.relay {
			routes = append(routes, route.pattern)
		}
	}
	return &Snapshot{kernel: k, mux: builder.router(), routes: routes, features: features(k, off), off: off}
}

// LoadedNames names the loaded modules for startup logs. The core-only smoke check reads this line.
func LoadedNames(k *kernel.Kernel) string {
	var ids []string
	for _, info := range k.Modules() {
		ids = append(ids, info.ID)
	}
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, ", ")
}

func features(k *kernel.Kernel, off []string) []string {
	out := []string{"modules"} // publishing marker, including when all modules are off or built out
	for _, m := range k.Modules() {
		if m.Feature != "" && !slices.Contains(out, m.Feature) {
			out = append(out, m.Feature)
		}
	}
	for _, id := range modapi.ClientModules() {
		if slices.Contains(off, id) || k.Loaded(id) || k.Skipped(id) != "" {
			continue
		}
		if !clientModuleInEdition(id) {
			continue
		}
		if f := "module." + id; !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func clientModuleInEdition(id string) bool {
	return update.ThisEdition != nodeproto.EditionCore || !slices.Contains(modapi.FullEditionClientModules(), id)
}

// StartJobs runs the module jobs and the manager's one Core reminder loop. The reminder waits for startup recovery
// and keeps its owner through every module switch.
func (r *Runtime) StartJobs(ctx context.Context, recovered <-chan struct{}, remind func(context.Context)) func() {
	coreReminder := modapi.BackgroundJob{
		Name: "todo-reminders",
		Run: func(ctx context.Context) error {
			select {
			case <-ctx.Done():
			case <-recovered:
				remind(ctx)
			}
			return ctx.Err()
		},
	}
	return r.jobs.Start(ctx, func() []modapi.BackgroundJob {
		return append(r.Current().Kernel().BackgroundJobs(), coreReminder)
	}, r.logf)
}
