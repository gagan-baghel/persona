// Reusable assistant scope switcher and fail-closed recovery for assistant-scoped Admin pages (Extensions, and future
// manager-scoped pages such as Usage Sources). Single-assistant hubs without an explicit `?assistant=` stay zero-clutter.
import { useCallback, useEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { when, whenExact } from "../lib/format";
import { Button, cx } from "../ui/atoms";
import { AdminError, getAdminManagers } from "./api";
import { AdminIcon } from "./icons";
import { Card, Dot, EmptyState, Tag } from "./parts";
import type { AdminManager, AdminManagersView } from "./types";

export type AssistantScopeProblem = "offline" | "unknown" | "invalid";

export interface AdminManagersState {
  /** null on older hubs (404) or when the roster could not be read; undefined while initial load is in flight. */
  roster: AdminManagersView | null | undefined;
  loading: boolean;
  reload: () => void;
}

export function useAdminManagers(): AdminManagersState {
  const [roster, setRoster] = useState<AdminManagersView | null | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const seq = useRef(0);

  const reload = useCallback(() => {
    const n = ++seq.current;
    setLoading(true);
    void getAdminManagers().then(
      (view) => {
        if (n !== seq.current) return;
        setRoster(view);
        setLoading(false);
      },
      () => {
        if (n !== seq.current) return;
        setRoster((prev) => prev ?? null);
        setLoading(false);
      },
    );
  }, []);

  useEffect(() => {
    reload();
    return () => {
      seq.current++;
    };
  }, [reload]);

  return { roster, loading, reload };
}

/** Classifies fail-closed assistant routing errors (`503 assistant_offline`, `404 no_manager`, `400 invalid_manager`). */
export function assistantScopeProblem(error: unknown, selectedId?: string): AssistantScopeProblem | null {
  if (!(error instanceof AdminError)) return null;
  if (error.status === 503 && error.code === "assistant_offline") return "offline";
  if (selectedId !== undefined && error.status === 404 && error.code === "no_manager") return "unknown";
  if (selectedId !== undefined && error.status === 400 && error.code === "invalid_manager") return "invalid";
  return null;
}

/** Disambiguation suffix shown only when multiple assistants share the same display name. */
export function assistantDisambiguator(manager: AdminManager, managers: AdminManager[]): string {
  const nameKey = (m: AdminManager) => (m.name || m.id).trim().toLowerCase();
  const peers = managers.filter((m) => nameKey(m) === nameKey(manager));
  if (peers.length <= 1) return "";
  const host = manager.host?.trim() ?? "";
  if (host && peers.filter((m) => (m.host?.trim() ?? "") === host).length === 1) return host;
  return manager.id;
}

/** Secondary identifier for the non-default scope warning (`host · id` when distinct, otherwise `host` or `id`). */
export function assistantIdentityDetail(manager: AdminManager): string {
  const host = manager.host?.trim() ?? "";
  if (host && host !== manager.id) return `${host} · ${manager.id}`;
  return host || manager.id;
}

function defaultOf(roster: AdminManagersView | null | undefined) {
  const managers = roster?.managers ?? [];
  const defaultId = roster?.default || managers.find((m) => m.default)?.id || "";
  const defaultManager = defaultId ? managers.find((m) => m.id === defaultId) : undefined;
  return { managers, defaultId, defaultManager };
}

export function AssistantScopeBar({
  roster,
  selectedId,
  onSelect,
  scopeNote,
  suppressNotice = false,
}: {
  roster: AdminManagersView | null | undefined;
  selectedId: string | undefined;
  onSelect: (id?: string) => void;
  /** Optional page-specific sentence appended to the non-default scope notice. */
  scopeNote?: string;
  /** Suppresses the non-default notice when a full-page recovery card is already displayed. */
  suppressNotice?: boolean;
}) {
  const { managers, defaultId, defaultManager } = defaultOf(roster);
  const effectiveId = selectedId !== undefined ? selectedId : defaultId;
  const activeManager = effectiveId ? managers.find((m) => m.id === effectiveId) : undefined;
  const isNonDefault = selectedId !== undefined && (!defaultId || selectedId !== defaultId);
  const showSwitcher = managers.length >= 2 || (selectedId !== undefined && managers.length > 0);
  const showNonDefaultNotice = !suppressNotice && isNonDefault && (Boolean(activeManager) || (roster === null && selectedId.trim() !== ""));

  if (!showSwitcher && !showNonDefaultNotice) return null;

  const defaultTarget = defaultId || undefined;

  return (
    <section
      data-assistant-scope-bar
      aria-label={t("admin-parts.assistant_scope_label")}
      className="mb-5 overflow-hidden rounded-card bg-surface shadow-card"
    >
      {showSwitcher && (
        <div className="flex flex-col gap-2 px-3.5 py-2.5 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-3">
          <span className="inline-flex shrink-0 items-center gap-1.5 text-label font-medium text-ink-3">
            <AdminIcon name="spark" size={13} />
            {t("admin-parts.assistant_scope_title")}
          </span>
          <div role="radiogroup" aria-label={t("admin-parts.assistant_scope_label")} className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
            {managers.map((m) => {
              const active = m.id === effectiveId;
              const isDef = Boolean(m.default || (defaultId && m.id === defaultId));
              const disambig = assistantDisambiguator(m, managers);
              return (
                <button
                  key={m.id}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  onClick={() => {
                    if (!active) onSelect(m.id);
                  }}
                  title={assistantIdentityDetail(m)}
                  className={cx(
                    "inline-flex h-8 max-w-full items-center gap-1.5 rounded-control px-2.5 text-tree-row transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-tint focus-visible:ring-offset-1 focus-visible:ring-offset-line-strong",
                    active
                      ? "bg-accent-tint font-medium text-ink inset-ring-1 inset-ring-line-strong"
                      : "text-ink-2 hover:bg-hover hover:text-ink",
                    !m.online && !active && "text-ink-3",
                  )}
                >
                  <Dot tone={m.online ? "green" : "gray"} />
                  <span className="truncate whitespace-nowrap">{m.name || m.id}</span>
                  {disambig && <span className="truncate whitespace-nowrap font-mono text-submeta text-ink-3">{disambig}</span>}
                  {isDef && <Tag tone="gray">{t("admin-parts.assistant_default")}</Tag>}
                  {!m.online && <Tag tone="gray">{t("admin-parts.assistant_offline_tag")}</Tag>}
                </button>
              );
            })}
          </div>
        </div>
      )}
      {showNonDefaultNotice && (
        <div
          data-assistant-non-default
          role="status"
          className={cx("flex flex-wrap items-center gap-x-3 gap-y-2 bg-orange-tint px-3.5 py-2.5", showSwitcher && "border-t border-line")}
        >
          <AdminIcon name="info" size={14} className="mt-0.5 shrink-0 self-start text-orange" />
          <p className="min-w-[180px] flex-1 text-label leading-relaxed text-ink">
            {activeManager
              ? t("admin-parts.assistant_non_default_notice", { name: activeManager.name || activeManager.id, detail: assistantIdentityDetail(activeManager) })
              : t("admin-parts.assistant_non_default_unlisted", { id: selectedId ?? "" })}
            {scopeNote ? ` ${scopeNote}` : ""}
          </p>
          <Button className="h-7 shrink-0 px-2.5" onClick={() => onSelect(defaultTarget)}>
            {defaultManager?.name
              ? t("admin-parts.assistant_switch_default_named", { name: defaultManager.name })
              : t("admin-parts.assistant_switch_default")}
          </Button>
        </div>
      )}
    </section>
  );
}

/** Fail-closed recovery card for offline, unknown, or malformed assistant selectors; never falls back silently. */
export function AssistantScopeRecovery({
  problem,
  roster,
  selectedId,
  onSelect,
  onRetry,
}: {
  problem: AssistantScopeProblem;
  roster: AdminManagersView | null | undefined;
  selectedId: string | undefined;
  onSelect: (id?: string) => void;
  onRetry: () => void;
}) {
  const { managers, defaultId, defaultManager } = defaultOf(roster);
  const effectiveId = selectedId !== undefined ? selectedId : defaultId;
  const activeManager = effectiveId ? managers.find((m) => m.id === effectiveId) : undefined;
  const onlineDefault = defaultManager && defaultManager.id !== effectiveId && defaultManager.online ? defaultManager : undefined;
  const onlineAlternative = managers.find((m) => m.id !== effectiveId && m.online);
  const fallbackTarget = defaultManager && defaultManager.id !== selectedId
    ? { id: defaultManager.id as string | undefined, label: t("admin-parts.assistant_switch_default_named", { name: defaultManager.name || defaultManager.id }) }
    : onlineAlternative
      ? { id: onlineAlternative.id as string | undefined, label: t("admin-parts.assistant_switch_named", { name: onlineAlternative.name || onlineAlternative.id }) }
      : selectedId !== undefined
        ? { id: undefined, label: t("admin-parts.assistant_switch_default") }
        : null;

  if (problem === "offline") {
    const lastSeen = activeManager?.last_seen ? when(activeManager.last_seen) : "";
    const lastSeenExact = activeManager?.last_seen ? whenExact(activeManager.last_seen) : "";
    const switchAction = onlineDefault
      ? { id: onlineDefault.id, label: t("admin-parts.assistant_switch_default_named", { name: onlineDefault.name || onlineDefault.id }) }
      : onlineAlternative
        ? { id: onlineAlternative.id, label: t("admin-parts.assistant_switch_named", { name: onlineAlternative.name || onlineAlternative.id }) }
        : fallbackTarget;
    return (
      <Card>
        <EmptyState
          icon="unlink"
          title={activeManager ? t("admin-parts.assistant_offline_title_named", { name: activeManager.name || activeManager.id }) : t("admin-parts.assistant_offline_title")}
          action={
            <div className="flex flex-wrap items-center justify-center gap-2">
              <Button icon="retry" onClick={onRetry}>
                {t("admin-parts.retry")}
              </Button>
              {switchAction && (
                <Button tone="primary" onClick={() => onSelect(switchAction.id)}>
                  {switchAction.label}
                </Button>
              )}
            </div>
          }
        >
          <p>{t("admin-parts.assistant_offline_detail")}</p>
          {lastSeen && (
            <p className="mt-1.5 text-submeta text-ink-3" title={lastSeenExact || undefined}>
              {t("admin-parts.assistant_last_seen", { when: lastSeen })}
            </p>
          )}
        </EmptyState>
      </Card>
    );
  }

  if (problem === "unknown") {
    return (
      <Card>
        <EmptyState
          icon="alert"
          title={t("admin-parts.assistant_unknown_title", { id: selectedId ?? "" })}
          action={
            fallbackTarget && (
              <Button tone="primary" onClick={() => onSelect(fallbackTarget.id)}>
                {fallbackTarget.label}
              </Button>
            )
          }
        >
          {t("admin-parts.assistant_unknown_detail")}
        </EmptyState>
      </Card>
    );
  }

  return (
    <Card>
      <EmptyState
        icon="alert"
        title={t("admin-parts.assistant_invalid_title")}
        action={
          fallbackTarget && (
            <Button tone="primary" onClick={() => onSelect(fallbackTarget.id)}>
              {fallbackTarget.label}
            </Button>
          )
        }
      >
        {t("admin-parts.assistant_invalid_detail")}
      </EmptyState>
    </Card>
  );
}
