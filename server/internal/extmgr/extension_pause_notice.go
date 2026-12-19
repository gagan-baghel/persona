package extmgr

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/i18n"
)

// auditExtensionRestartPaused records an extension whose auto-restart paused: {reason: "crashes" | "suspected_oom",
// count, window, signal?}.
const auditExtensionRestartPaused = "auto_restart_paused"

// pausedBy is what paused auto-restart, from the health host.Spec.OnPaused hands over: the suspected-OOM breaker
// (else repeated quick crashes), how many exits tripped it, and the last exit's signal, if any.
func pausedBy(health host.RestartHealth) (oom bool, count int, signal string) {
	if health.SuspectedOOM() {
		return true, health.OOMKills(), health.KilledBySignal()
	}
	return false, health.RecentCrashes(), health.KilledBySignal()
}

// extensionPaused records that extension id's auto-restart paused after repeated quick crashes or suspected
// out-of-memory kills (pausedBy) and tells the owner's devices, each with the extension's name in its language. Nothing
// restarts it until the owner does, so the push is graded P0. The host calls this once per pause; current says the
// runtime that paused is still the extension's (nil: always), and a replaced one pushes nothing. The collapse id is the
// extension's, so a later pause replaces an earlier one on the phone.
func (h *Manager) extensionPaused(id string, name func(i18n.Lang) string, oom bool, count int, signal string, current func() bool) {
	reason, body := "crashes", "hub-extension_paused.crashes_body"
	if oom {
		reason, body = "suspected_oom", "hub-extension_paused.suspected_oom_body"
	}
	detail := map[string]any{"reason": reason, "count": count, "window": host.CrashWindow.String()}
	if signal != "" {
		detail["signal"] = signal
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	h.audit(ctx, id, auditExtensionRestartPaused, "host", detail)
	cancel()
	if current != nil && !current() {
		return
	}
	h.pushLocalizedAt(assistantwire.LevelP0, func(l i18n.Lang) map[string]any {
		n := id
		if name != nil {
			if s := name(l); s != "" {
				n = s
			}
		}
		a := i18n.Args{"name": n}
		return map[string]any{
			"aps": map[string]any{"alert": map[string]any{
				"title": i18n.T(l, "hub-extension_paused.title", a),
				"body":  i18n.T(l, body, a),
			}, "thread-id": "extension_health", "interruption-level": "active"},
			"extension_paused": map[string]any{"extension": id, "reason": reason},
		}
	}, "extension_paused."+id)
}
