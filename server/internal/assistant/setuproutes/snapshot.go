package setuproutes

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/proto"
)

// snapshot reads stored configuration and the host's last known inventory. It never probes a launcher, writes
// readiness, sends a test push, or repairs a channel. A relayed request proves the hub is online; WorkQueued matters
// only for an offline hub, which cannot serve this request.
func snapshot(ctx context.Context, host Host) assistantwire.CapabilityMatrixSnapshot {
	out := assistantwire.CapabilityMatrixSnapshot{
		HubOnline:        true,
		PushEnabled:      pushEnabled(ctx, host),
		ChannelConnected: channelConnected(ctx, host),
	}
	store := host.Store()
	if store == nil {
		return out
	}
	var profile struct {
		MachineID     string `json:"machine_id"`
		MainMachineID string `json:"main_machine_id"`
		Launcher      string `json:"launcher"`
	}
	profileFound, profileErr := store.Setting(ctx, settings.ProfileKey, &profile)
	if profileErr != nil {
		return out
	}
	var managed []models.StoredLauncher
	managedFound, managedErr := store.Setting(ctx, models.LaunchersManagedKey, &managed)
	if managedErr != nil {
		return out
	}
	if !managedFound {
		managed = nil
	}
	hello := host.Hello(ctx)
	launcher, configured, ok := resolveMainLauncher(ctx, store, profileFound, profile.Launcher, hello.Assistant.Launcher, managed)
	if !ok {
		return out
	}
	out.ModelConfigured = configured
	machine := strings.TrimSpace(profile.MainMachineID)
	if machine == "" {
		machine = strings.TrimSpace(profile.MachineID)
	}
	if machine == "" {
		machine = strings.TrimSpace(hello.Assistant.MachineID)
	}
	var discovered map[string][]proto.Launcher
	discoveredFound, discoveredErr := store.Setting(ctx, models.LaunchersZshrcKey, &discovered)
	if discoveredErr != nil || !discoveredFound {
		discovered = nil
	}
	for _, device := range host.DeviceList(ctx) {
		if device.ID != machine {
			continue
		}
		out.LauncherInstalled = launcherInstalled(machine, launcher, device, hello, discovered, managed)
		break
	}
	return out
}

func resolveMainLauncher(
	ctx context.Context,
	store platform.Store,
	profileFound bool,
	profileLauncher, helloLauncher string,
	managed []models.StoredLauncher,
) (launcher string, configured bool, ok bool) {
	baseLauncher := ""
	if profileFound {
		baseLauncher = strings.TrimSpace(profileLauncher)
	}
	if baseLauncher == "" {
		baseLauncher = strings.TrimSpace(helloLauncher)
	}
	effective := assistantwire.ModelBinding{Provider: models.LauncherProvider(baseLauncher)}
	if parentID := models.ModelCategoryID(models.PurposeMain); parentID != "" && parentID != models.PurposeMain {
		var parent models.ModelRecord
		parentFound, parentErr := store.Setting(ctx, models.ModelRecordKey(parentID), &parent)
		if parentErr != nil {
			return "", false, false
		}
		if parentFound {
			effective = models.MergeModel(effective, parent.Binding)
		}
	}
	if effective.Provider == models.LauncherProvider(models.ClaudeDesktopLauncher) && !hasManagedLauncher(managed, models.ClaudeDesktopLauncher) {
		effective = assistantwire.ModelBinding{Provider: models.LauncherProvider("claude"), ConfigDir: effective.ConfigDir}
	}
	var override models.ModelRecord
	overrideFound, overrideErr := store.Setting(ctx, models.ModelRecordKey(models.PurposeMain), &override)
	if overrideErr != nil {
		return "", false, false
	}
	if overrideFound {
		effective = models.MergeModel(effective, override.Binding)
	}
	provider := strings.TrimSpace(effective.Provider)
	model := strings.TrimSpace(effective.Model)
	configured = provider != "" || model != ""
	if provider == "" {
		return "claude", configured, true
	}
	if name, hasPrefix := strings.CutPrefix(provider, "launcher."); hasPrefix {
		return strings.TrimSpace(name), configured, true
	}
	return "", configured, true
}

func launcherInstalled(
	machine, launcher string,
	device assistantwire.Device,
	hello assistantwire.Hello,
	discovered map[string][]proto.Launcher,
	managed []models.StoredLauncher,
) bool {
	if launcher == "" {
		return false
	}
	if launcher == "claude" {
		return device.ClaudeVersion != ""
	}
	if proto.IsExternalLauncher(launcher) {
		return false
	}
	if stored, found := findManagedLauncher(managed, launcher); found {
		return managedLauncherOnMachine(stored, machine)
	}
	for _, configured := range hello.Models.Launchers[machine] {
		if configured.Name == launcher && usableDiscoveredLauncher(configured.Launcher) {
			return true
		}
	}
	for _, item := range discovered[machine] {
		if item.Name == launcher && usableDiscoveredLauncher(item) {
			return true
		}
	}
	return false
}

func findManagedLauncher(managed []models.StoredLauncher, name string) (models.StoredLauncher, bool) {
	for _, item := range managed {
		if item.Name == name {
			return item, true
		}
	}
	return models.StoredLauncher{}, false
}

func hasManagedLauncher(managed []models.StoredLauncher, name string) bool {
	_, found := findManagedLauncher(managed, name)
	return found
}

func managedLauncherOnMachine(l models.StoredLauncher, machine string) bool {
	if l.Kind == "api" {
		return false
	}
	switch l.Share {
	case "", models.ShareAll:
		return true
	case models.ShareSelected:
		return slices.Contains(l.ScopeMachines, machine)
	default:
		return false
	}
}

func usableDiscoveredLauncher(l proto.Launcher) bool {
	if proto.IsExternalLauncher(l.Name) || l.Source == proto.ExternalLauncherSource {
		return false
	}
	src := proto.CanonicalLauncherSource(l.Source)
	return src != proto.SourceClaudeDesktop && src != proto.SourceCodexApp
}

func pushEnabled(ctx context.Context, host Host) bool {
	var status assistantwire.NotifyPushReadyResult
	if err := host.AppCall(ctx, assistantwire.AppNotify, assistantwire.NotifyPushReady, buswire.None{}, &status); err != nil {
		return false
	}
	return status.Enabled
}

func channelConnected(ctx context.Context, host Host) bool {
	var listed struct {
		Channels []channel.View `json:"channels"`
	}
	if err := host.AppCall(ctx, assistantwire.AppChannels, assistantwire.ChannelsList, buswire.None{}, &listed); err != nil {
		return false
	}
	for _, item := range listed.Channels {
		if item.State == channel.StateConnected {
			return true
		}
	}
	return false
}
