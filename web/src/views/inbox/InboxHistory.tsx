// The Inbox's History tab (`/inbox?view=history`, #22964; formerly the Notifications page at `/notifications`), lazy:
// what Persona told you (notify_user alerts, scheduled-task pushes and runs) and the cards and to-do decisions you
// already answered, newest first (lib/notifications-timeline.ts), as one compact row each under the day it happened
// (#23235, the design the owner approved on 2026-12-06). Requests still waiting are Needs you's and not drawn here;
// nothing is counted, and History has no handled / unhandled state of its own. The kind chips filter it; `focus` lands
// on one record.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { t } from "../../i18n";
import { api, ApiError, credentialOwner, errorText, getToken, subscribeCredentialOwner } from "../../lib/api";
import { useScopedAgentSessions, useScopedInteractions, useScopedMachines, useScopedTodos } from "../../lib/current-assistant";
import { useCachedDirectionNames } from "../../lib/direction-names";
import { when } from "../../lib/format";
import { historyDays, mergeRoutineRuns, runHolding } from "../../lib/inbox-history";
import { chosenManager, onManagerChoice, shownManager, stampedHeaders } from "../../lib/manager-choice";
import {
  buildUnifiedNotifications,
  filterUnifiedNotifications,
  runsToFallbackNotifications,
  type AssistantNotification,
  type InteractionHistoryRecord,
  type UnifiedNotificationItem,
  type UnifiedNotificationTypeFilter,
} from "../../lib/notifications-timeline";
import { isResumed } from "../../lib/reconnect";
import type { Run } from "../../lib/routines";
import { onHubEvent, useStore } from "../../lib/store";
import { userCards } from "../../lib/supervisor-held";
import { Button, cx, Loading, Menu } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import type { MenuAt } from "../../ui/menu-model";
import { useEscapeClose } from "../../ui/overlay";
import { scrollBehavior } from "../../ui/stream/motion";
import { HistoryDetails } from "./HistoryDetails";
import { nextRow, ROW_BUTTON } from "./history-keys";
import { HistoryRow, HistoryRunRow } from "./HistoryRow";

let notificationsScope = 0;
const currentNotificationsScope = () => notificationsScope;
function subscribeNotificationsScope(listener: () => void) {
  const changed = () => {
    notificationsScope++;
    listener();
  };
  const stop = [onManagerChoice(changed), subscribeCredentialOwner(changed)];
  return () => {
    stop.forEach((off) => off());
  };
}

/** The record `focus` names: a timeline id (`ntf:…`, `ix:…`, `todo:…`) or a notification record's own id (a link from the
 *  hub, `/notifications/<id>`). */
export function focusedItem(items: readonly UnifiedNotificationItem[], focus: string | undefined): UnifiedNotificationItem | undefined {
  if (!focus) return undefined;
  return items.find((item) => item.id === focus) ?? items.find((item) => item.id === `ntf:${focus}`);
}

/** `reload`: bumped by the Inbox header's refresh. `focus`: a record to land on (see focusedItem). */
export function InboxHistory({ focus, reload = 0 }: { focus?: string; reload?: number }) {
  const scope = useSyncExternalStore(subscribeNotificationsScope, currentNotificationsScope, currentNotificationsScope);
  return <HistoryPanel key={scope} scope={scope} focus={focus} reload={reload} />;
}

function HistoryPanel({ scope, focus, reload }: { scope: number; focus?: string; reload: number }) {
  const [origin] = useState(() => ({
    manager: shownManager(),
    chosen: chosenManager(),
    token: getToken(),
    owner: credentialOwner(),
  }));
  const alive = useRef(false);
  useLayoutEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const current = useCallback(
    () => alive.current && scope === currentNotificationsScope() && shownManager() === origin.manager && credentialOwner() === origin.owner,
    [origin, scope],
  );
  const readOptions = useMemo(
    () => ({
      token: origin.token,
      tokenOwner: origin.owner,
      headers: stampedHeaders(origin.chosen ?? undefined),
      isAuthContextCurrent: current,
    }),
    [current, origin],
  );

  const pendingInteractions = userCards(useScopedInteractions());
  const todos = useScopedTodos();
  const machines = useScopedMachines();
  const agentSessions = useScopedAgentSessions();
  const assistant = useStore((s) => s.assistant);
  const directionNames = useCachedDirectionNames();

  const [notifications, setNotifications] = useState<AssistantNotification[]>([]);
  const [interactionHistory, setInteractionHistory] = useState<InteractionHistoryRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [fallbackMode, setFallbackMode] = useState(false);
  const [typeFilter, setTypeFilter] = useState<UnifiedNotificationTypeFilter>("all");
  const [filterMenu, setFilterMenu] = useState<MenuAt | null>(null);
  const filterButton = useRef<HTMLButtonElement>(null);
  const [openId, setOpenId] = useState<string | undefined>(undefined);
  const seq = useRef(0);

  const load = useCallback(async () => {
    if (!current()) return;
    const mine = ++seq.current;
    setLoading(true);

    const fetchNotifications = async (): Promise<{ list: AssistantNotification[]; fallback: boolean }> => {
      try {
        const res = await api<{ notifications?: AssistantNotification[] }>("/assistant/notifications?limit=150", readOptions);
        return { list: res.notifications ?? [], fallback: false };
      } catch (err) {
        if (err instanceof ApiError && (err.status === 404 || err.status === 405)) {
          const runs = await api<{ runs?: Run[] }>("/assistant/runs", readOptions);
          return { list: runsToFallbackNotifications(runs.runs ?? []), fallback: true };
        }
        throw err;
      }
    };

    const fetchHistory = async (): Promise<InteractionHistoryRecord[]> => {
      const res = await api<{ interactions?: InteractionHistoryRecord[] }>("/interactions/history?limit=100", readOptions);
      return res.interactions ?? [];
    };

    const [notifRes, histRes] = await Promise.allSettled([fetchNotifications(), fetchHistory()]);
    if (mine !== seq.current || !current()) return;

    const errors: string[] = [];
    if (notifRes.status === "fulfilled") {
      setNotifications(notifRes.value.list);
      setFallbackMode(notifRes.value.fallback);
    } else {
      errors.push(errorText(notifRes.reason));
    }
    if (histRes.status === "fulfilled") {
      setInteractionHistory(histRes.value);
    } else {
      errors.push(errorText(histRes.reason));
    }
    setError(errors.length > 0 ? errors[0] : "");
    setLoading(false);
  }, [current, readOptions]);

  // the Inbox header's refresh (the first load is the effect below)
  useEffect(() => {
    if (reload) void load();
  }, [reload, load]);

  useEffect(() => {
    void load();
    let timer: number | undefined;
    const scheduleReload = () => {
      clearTimeout(timer);
      timer = window.setTimeout(() => void load(), 250);
    };
    const offs = [
      onHubEvent("assistant_notifications", scheduleReload),
      onHubEvent("assistant_schedule", scheduleReload),
      onHubEvent("interaction_resolved", scheduleReload),
      onHubEvent("hello", (msg) => !isResumed(msg) && scheduleReload()),
    ];
    return () => {
      offs.forEach((off) => off());
      clearTimeout(timer);
    };
  }, [load]);

  const items = useMemo(
    () =>
      buildUnifiedNotifications({
        notifications,
        pendingInteractions,
        interactionHistory,
        todos,
        conversations: assistant?.conversations,
        agentSessions,
        machines,
        directionNames,
        assistantMachineId: assistant?.machine_id,
        assistantMainId: assistant?.main,
        manager: origin.chosen ?? undefined,
        ackSupported: !fallbackMode,
      }),
    [
      notifications,
      pendingInteractions,
      interactionHistory,
      todos,
      assistant?.conversations,
      assistant?.machine_id,
      assistant?.main,
      agentSessions,
      machines,
      directionNames,
      origin.chosen,
      fallbackMode,
    ],
  );

  // A link naming a record lands on it once it is loaded: the filter opens up to show it, the list scrolls to it and it
  // is outlined. Once per record named, so a reload or a filter changed afterwards leaves the reader where they are.
  const target = focusedItem(items, focus);
  const landed = useRef<string | undefined>(undefined);
  const list = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (!target || landed.current === target.id) return;
    const row = [...(list.current?.querySelectorAll<HTMLElement>("[data-notification-row]") ?? [])].find((el) => el.dataset.notificationRow === target.id);
    if (!row) {
      // filtered out: show everything, and land on it when it is drawn
      setTypeFilter("all");
      return;
    }
    landed.current = target.id;
    row.scrollIntoView?.({ block: "center" });
    row.focus({ preventScroll: true });
  });

  const visibleItems = useMemo(() => filterUnifiedNotifications(items, typeFilter), [items, typeFilter]);
  // Consecutive routine successes of one task are one row; each day of records carries a heading of its own.
  const days = useMemo(() => historyDays(mergeRoutineRuns(visibleItems), Date.now()), [visibleItems]);
  const openRun = runHolding(
    days.flatMap((d) => d.entries),
    target?.id,
  );
  // the record whose details are on show; a reload or a filter that drops it closes the panel
  const shown = openId ? visibleItems.find((i) => i.id === openId) : undefined;

  // The keyboard walks the list (#23907): the details go back to the row they came from, so ↑ / ↓ carry on from
  // where the reader was, and Esc closes them through the shared escape stack (an open menu closes first).
  const closeDetails = useCallback(() => {
    const rows = list.current ? [...list.current.querySelectorAll<HTMLElement>("[data-notification-row]")] : [];
    const row = rows.find((el) => el.dataset.notificationRow === openId)?.querySelector<HTMLElement>(ROW_BUTTON);
    setOpenId(undefined);
    row?.focus();
  }, [openId]);
  useEscapeClose(Boolean(openId), closeDetails);
  const walk = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey || e.nativeEvent.isComposing) return;
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    const box = list.current;
    const rows = box ? [...box.querySelectorAll<HTMLElement>(ROW_BUTTON)] : [];
    const from = e.target instanceof HTMLElement ? e.target.closest<HTMLElement>(ROW_BUTTON) : null;
    const to = nextRow(rows, from, e.key);
    if (!to) return;
    e.preventDefault();
    to.focus();
    to.scrollIntoView?.({ behavior: scrollBehavior(), block: "nearest" });
  };

  // One menu rather than a row of chips (#23839): the trigger says the kind on show, and no choice carries a count
  // (#22964) - a count of what needs you is the hub's to give, not this list's.
  const typeTabs: { id: UnifiedNotificationTypeFilter; label: string }[] = [
    { id: "all", label: t("notifications.type_all") },
    { id: "notify_user", label: t("notifications.type_notify_user") },
    { id: "needs_user", label: t("notifications.type_needs_user") },
    { id: "interaction", label: t("notifications.type_interaction") },
    { id: "routine_push", label: t("notifications.type_routine_push") },
  ];
  const chosenTab = typeTabs.find((tab) => tab.id === typeFilter) ?? typeTabs[0];

  return (
    <div className="relative flex min-h-0 flex-1" onKeyDown={walk}>
      <div className="min-h-0 flex-1 overflow-y-auto" data-inbox-history>
      <div className="mx-auto flex max-w-4xl flex-col px-4 py-4 sm:px-8">
        <div className="flex items-center justify-end">
          <button
            type="button"
            ref={filterButton}
            data-history-filter={typeFilter}
            aria-label={t("notifications.filters")}
            aria-haspopup="menu"
            aria-expanded={Boolean(filterMenu)}
            onClick={(e) => setFilterMenu({ anchor: e.currentTarget })}
            className="inline-flex h-7 items-center gap-1 rounded-control bg-field pr-2 pl-2.5 text-label text-ink-2 transition-colors hover:bg-hover hover:text-ink"
          >
            <span>{chosenTab.label}</span>
            <Icon name="chevron" size={12} stroke={2.2} className={cx("shrink-0 transition-transform duration-150", filterMenu && "rotate-180")} />
          </button>
          {filterMenu && (
            <Menu
              anchor={filterMenu.anchor ?? null}
              onClose={() => setFilterMenu(null)}
              align="right"
              width={176}
              items={typeTabs.map((tab) => ({
                key: tab.id,
                label: tab.label,
                radio: true,
                checked: tab.id === typeFilter,
                onSelect: () => setTypeFilter(tab.id),
              }))}
            />
          )}
        </div>

        {fallbackMode && (
          <div role="status" className="mt-3 rounded-control border border-line bg-field px-3 py-2 text-label text-ink-2">
            {t("notifications.fallback_notice")}
          </div>
        )}

        {error && (
          <div role="alert" className="mt-3 flex items-center justify-between gap-3 rounded-control bg-danger-wash px-3.5 py-2.5 text-label text-red">
            <span className="min-w-0 break-words">{t("notifications.load_failed", { error })}</span>
            <Button size="sm" tone="secondary" busy={loading} onClick={() => void load()} className="touch-hit">
              {t("inbox-inboxlist.retry")}
            </Button>
          </div>
        )}

        {loading && items.length === 0 && !error ? (
          <div className="flex justify-center py-12">
            <Loading label={t("notifications.loading")} />
          </div>
        ) : visibleItems.length === 0 ? (
          (!error || items.length > 0) && <div data-notifications-empty role="status" className="mt-3 rounded-card bg-surface px-6 py-10 text-center shadow-card">
            {items.length > 0 ? (
              <>
                <p className="text-meta font-medium text-ink">{t("notifications.empty_filtered")}</p>
                <Button tone="secondary" className="mt-2 touch-hit" onClick={() => {
                  setTypeFilter("all");
                  filterButton.current?.focus();
                }}>{t("inbox-inboxlist.clear_filters")}</Button>
              </>
            ) : (
              <>
                <p className="text-meta font-medium text-ink">{t("notifications.empty_all_title")}</p>
                <p className="mt-1 text-label text-ink-3">{t("notifications.empty_all_body")}</p>
              </>
            )}
          </div>
        ) : (
          <div ref={list} data-notifications-list>
            {days.map((day) => (
              <section key={day.day} data-history-day={day.today ? "today" : day.day}>
                <h2 className="px-1 pt-3.5 pb-1.5 text-label font-semibold text-ink-3">{day.today ? t("notifications.history_today") : when(day.at)}</h2>
                <div className="divide-y divide-line overflow-hidden rounded-card bg-surface shadow-card">
                  {day.entries.map((entry) =>
                    entry.kind === "row" ? (
                      <HistoryRow key={entry.item.id} item={entry.item} focused={entry.item.id === target?.id} selected={entry.item.id === openId} showTime={day.today} onOpen={(i) => setOpenId(i.id)} />
                    ) : (
                      <HistoryRunRow key={entry.id} id={entry.id} items={entry.items} focus={target?.id} selected={openId} showTime={day.today} defaultOpen={openRun === entry.id} onOpen={(i) => setOpenId(i.id)} />
                    ),
                  )}
                </div>
              </section>
            ))}
          </div>
        )}
        </div>
      </div>
      {shown && <HistoryDetails item={shown} onClose={closeDetails} />}
    </div>
  );
}

export default InboxHistory;
