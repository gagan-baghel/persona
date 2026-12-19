// Settings › Models › Computers › Discovered Local Tools: external tools auto-scanned on each computer
// (runtime sockets, non-core CLIs, desktop apps, custom shell/PATH wrappers) stay inactive by default until
// explicitly enabled here. Existing bindings are auto-grandfathered on first upgrade and flagged clearly.
import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import {
  executionDiscovered, saveExecutionDiscovered,
  type DiscoveredSourceKind, type DiscoveredToolsResponse, type DiscoveredToolView,
} from "../../lib/execution";
import { Loading, Pill, Switch, toast } from "../../ui/atoms";
import { Group, SettingsHint } from "./SettingsParts";

function sourceKindLabel(kind: DiscoveredSourceKind): string {
  switch (kind) {
    case "runtime_socket":
      return t("execution.discovered_source_runtime");
    case "desktop_app":
      return t("execution.discovered_source_desktop");
    default:
      return t("execution.discovered_source_shell");
  }
}

function isCoreAutoEnabledTool(tool: DiscoveredToolView): boolean {
  const launcher = tool.launcher.trim();
  const agent = (tool.agent ?? "").trim();
  const source = tool.source.trim();
  return (
    launcher === "cursor" &&
    (agent === "" || agent === "cursor") &&
    (source === "" || source === "builtin" || source === "zshrc" || source === "path")
  );
}

export function DiscoveredToolsCard() {
  const [view, setView] = useState<DiscoveredToolsResponse | null>(null);
  const [error, setError] = useState("");
  const [missing, setMissing] = useState(false);
  const [busyKey, setBusyKey] = useState<string | null>(null);

  useEffect(() => {
    let live = true;
    executionDiscovered()
      .then((res) => {
        if (!live) return;
        setView({
          version: res.version ?? 1,
          tools: res.tools ?? [],
          machines: res.machines ?? [],
          entries: res.entries ?? [],
        });
        setError("");
      })
      .catch((e) => {
        if (!live) return;
        if (e instanceof ApiError && e.status === 404) setMissing(true);
        else setError(errorText(e));
      });
    return () => {
      live = false;
    };
  }, []);

  if (missing) return null;

  const toggle = async (tool: DiscoveredToolView, next: boolean) => {
    const rowKey = `${tool.machine}\u0000${tool.source}\u0000${tool.launcher}`;
    setBusyKey(rowKey);
    try {
      const updated = await saveExecutionDiscovered({
        machine: tool.machine,
        source: tool.source,
        launcher: tool.launcher,
        enabled: next,
      });
      setView({
        version: updated.version ?? 1,
        tools: updated.tools ?? [],
        machines: updated.machines ?? [],
        entries: updated.entries ?? [],
      });
      toast(
        next
          ? t("execution.discovered_enabled_toast", { tool: tool.display_name || tool.launcher })
          : t("execution.discovered_disabled_toast", { tool: tool.display_name || tool.launcher }),
        "ok",
      );
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setBusyKey(null);
    }
  };

  const machinesWithTools = (view?.machines ?? [])
    .map((m) => ({ ...m, tools: m.tools.filter((tool) => !isCoreAutoEnabledTool(tool)) }))
    .filter((m) => m.tools.length > 0);

  return (
    <Group title={t("execution.discovered_title")} footer={t("execution.discovered_footer")} anchor="discovered-tools">
      {!view && !error && <Loading />}
      {error && <SettingsHint alert>{error}</SettingsHint>}
      {view && machinesWithTools.length === 0 && <SettingsHint>{t("execution.discovered_empty")}</SettingsHint>}
      {machinesWithTools.map((machine) => (
        <div key={machine.machine} data-discovered-machine={machine.machine} className="divide-y divide-line">
          <div className="flex flex-wrap items-center gap-2 bg-inset/50 px-4 py-2">
            <span className="text-submeta font-medium text-ink-2">{machine.name || machine.machine}</span>
            {machine.name && machine.name !== machine.machine && (
              <span className="font-mono text-submeta text-ink-3">{machine.machine}</span>
            )}
            <span className="flex-1" />
            <Pill tone={machine.online ? "green" : "orange"} size="sm">
              {machine.online ? t("execution.discovered_online") : t("execution.discovered_offline")}
            </Pill>
          </div>
          {machine.tools.map((tool) => {
            const rowKey = `${tool.machine}\u0000${tool.source}\u0000${tool.launcher}`;
            const title = tool.display_name || tool.launcher;
            return (
              <div
                key={rowKey}
                data-discovered-tool={`${tool.machine}:${tool.launcher}`}
                className="flex items-start gap-3 px-4 py-3"
              >
                <div className="flex min-w-0 flex-1 flex-col gap-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-meta font-medium text-ink">{title}</span>
                    {tool.display_name && tool.display_name !== tool.launcher && (
                      <span className="font-mono text-submeta text-ink-3">{tool.launcher}</span>
                    )}
                    <Pill size="sm">{sourceKindLabel(tool.source_kind)}</Pill>
                    <span className="font-mono text-submeta text-ink-3">{tool.source}</span>
                    {tool.auto_grandfathered && (
                      <Pill tone="orange" size="sm">{t("execution.discovered_grandfathered")}</Pill>
                    )}
                    {tool.hidden && (
                      <Pill tone="orange" size="sm">{t("execution.discovered_hidden")}</Pill>
                    )}
                  </div>
                  {(tool.references?.length ?? 0) > 0 && (
                    <div className="text-submeta text-ink-2">
                      {t("execution.discovered_references", { refs: tool.references!.join(", ") })}
                    </div>
                  )}
                  {tool.auto_grandfathered && (
                    <div className="text-submeta text-ink-3">
                      {t("execution.discovered_grandfathered_hint")}
                    </div>
                  )}
                </div>
                <div className="shrink-0 pt-0.5">
                  <Switch
                    on={tool.enabled}
                    disabled={busyKey === rowKey || Boolean(tool.hidden)}
                    label={t("execution.discovered_toggle_label", { tool: title, machine: machine.name || machine.machine })}
                    onChange={(next) => void toggle(tool, next)}
                  />
                </div>
              </div>
            );
          })}
        </div>
      ))}
    </Group>
  );
}
