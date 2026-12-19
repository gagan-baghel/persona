// Lazy "Added here" card on DirectionDetail (#11516, #22441): reads GET /api/v1/assistant/directions/{id},
// displays first 5 sessions + "Show all N", standing wording, source badge, deep links, and row actions with Undo.
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import {
  filedSessionRoute,
  filedSessionStanding,
  filedSessionTitle,
  isDirectionSessionsRouteMissing,
  readDirectionDetail,
  subscribeDirectionFiledChanges,
  type DirectionDetailRead,
  type FiledSessionStanding,
} from "../../lib/direction-sessions";
import type { DirectionFiledSession } from "../../lib/direction-tree";
import { ago } from "../../lib/format";
import { stampedHeaders } from "../../lib/manager-choice";
import { href, onLinkClick } from "../../lib/router";
import { useAgentSessions } from "../../lib/sessions";
import { stateName } from "../../lib/state-labels";
import { onHubEvent, useStore } from "../../lib/store";
import type { Session } from "../../lib/types";
import { Button, cx, IconButton, Loading, Menu, useNow, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { StatusMark } from "../../ui/StatusMark";
import { lazyDialog } from "../../views/LazyOverlay";
import { runDirectionMove } from "../../views/MoveToDirectionDialog";
import { RowFailed } from "../../views/settings/SettingsParts";

/** Matches iOS `DirectionPageLogic.firstCount = 5` (DESIGN_SYSTEM §3.4 long list on a detail page). */
export const DIRECTION_FILED_FIRST_COUNT = 5;

const MoveToDirectionDialog = memo(
  lazyDialog(() => import("../../views/MoveToDirectionDialog").then((m) => m.MoveToDirectionDialog)),
);

const NO_CONVERSATIONS: readonly Session[] = [];

export interface DirectionFiledSessionsCardProps {
  id: string;
  manager?: string;
  onDetailLoaded?: (detail: DirectionDetailRead) => void;
  /** Optional controlled reader for unit tests. */
  readDetail?: (id: string, signal?: AbortSignal) => Promise<DirectionDetailRead>;
}

function standingText(standing: FiledSessionStanding, now: number): string {
  switch (standing.kind) {
    case "state":
      return stateName(standing.state);
    case "computer_offline":
      return t("direction-sessions.standing_computer_offline");
    case "list_unknown":
      return t("direction-sessions.standing_list_unknown");
    case "not_listed":
      return standing.at
        ? t("direction-sessions.standing_added", { ago: ago(standing.at, now) })
        : t("direction-sessions.standing_not_listed");
    case "computer_removed":
      return t("direction-sessions.standing_computer_removed");
    case "unknown_standing":
      return "";
  }
}

function standingTone(standing: FiledSessionStanding): string {
  if (standing.kind !== "state") return "text-ink-3";
  if (standing.state === "needs_you") return "text-status-needs-ink";
  if (standing.state === "working") return "text-orange";
  return "text-ink-3";
}

export function DirectionFiledSessionsCard({
  id,
  manager,
  onDetailLoaded,
  readDetail,
}: DirectionFiledSessionsCardProps) {
  const agentSessions = useAgentSessions();
  const conversations = useStore((s) => s.assistant?.conversations ?? NO_CONVERSATIONS);
  const now = useNow(60_000);

  const [detail, setDetail] = useState<DirectionDetailRead | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(undefined);
  const [gone, setGone] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const [rowMenu, setRowMenu] = useState<{ session: DirectionFiledSession; anchor: HTMLElement } | null>(null);
  const [moveTarget, setMoveTarget] = useState<Pick<Session, "machine_id" | "session_id" | "title"> | null>(null);

  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const onDetailLoadedRef = useRef(onDetailLoaded);
  onDetailLoadedRef.current = onDetailLoaded;

  const headers = useMemo(() => stampedHeaders(manager), [manager]);

  const load = useCallback(() => {
    abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    const seq = ++seqRef.current;
    setLoading(true);
    setError(undefined);
    setGone(false);
    const reader = readDetail
      ? readDetail(id, ac.signal)
      : readDirectionDetail(id, { signal: ac.signal, headers });
    reader.then(
      (res) => {
        if (seq !== seqRef.current) return;
        setDetail(res);
        setLoading(false);
        setError(undefined);
        onDetailLoadedRef.current?.(res);
      },
      (err: unknown) => {
        if (ac.signal.aborted || seq !== seqRef.current) return;
        setLoading(false);
        if (err instanceof ApiError && err.status === 404 && err.code === "direction_not_found") {
          setGone(true);
          return;
        }
        if (isDirectionSessionsRouteMissing(err)) {
          setError(undefined);
          return;
        }
        setError(err);
      },
    );
  }, [id, headers, readDetail]);

  useEffect(() => {
    setDetail(null);
    setShowAll(false);
    setCollapsed(false);
    setRowMenu(null);
    setMoveTarget(null);
    load();
    return () => {
      abortRef.current?.abort();
    };
  }, [load]);

  // Re-read on hub reconnect (hello) and after any move made in this browser that touches this direction.
  useEffect(() => {
    const offHello = onHubEvent("hello", () => load());
    const offFiled = subscribeDirectionFiledChanges((ids) => {
      if (ids.includes(id) || ids.includes(null)) load();
    });
    return () => {
      offHello();
      offFiled();
    };
  }, [id, load]);

  const liveByKey = useMemo(
    () => new Map(agentSessions.map((s) => [`${s.machine_id}/${s.session_id}`, s])),
    [agentSessions],
  );

  const sessions = detail?.sessions ?? [];
  const ended = Boolean(detail?.ended_at);
  const visibleSessions = collapsed ? [] : showAll ? sessions : sessions.slice(0, DIRECTION_FILED_FIRST_COUNT);

  const menuItems: MenuItem[] = useMemo(() => {
    if (!rowMenu || ended) return [];
    const s = rowMenu.session;
    const live = liveByKey.get(`${s.machine_id}/${s.session_id}`) ?? conversations.find((c) => c.session_id === s.session_id);
    const title = filedSessionTitle(s, live, t("direction-sessions.agent_fallback"));
    return [
      {
        key: "move-other",
        label: t("direction-sessions.move_to_other"),
        icon: "folder",
        onSelect: () => setMoveTarget({ machine_id: s.machine_id, session_id: s.session_id, title }),
      },
      {
        key: "remove",
        label: t("direction-sessions.remove_from_direction"),
        icon: "x",
        onSelect: () => {
          void runDirectionMove({
            machineId: s.machine_id,
            sessionId: s.session_id,
            target: "",
            headers,
          });
        },
      },
    ];
  }, [rowMenu, ended, liveByKey, conversations, headers]);

  if (gone) {
    return (
      <section
        data-testid="direction-filed-sessions-gone"
        className="mt-4 rounded-card border border-line bg-inset px-4 py-3 text-meta text-ink-3"
      >
        {t("direction-sessions.not_available_page")}
      </section>
    );
  }

  return (
    <section
      data-testid="direction-filed-sessions-card"
      aria-label={t("direction-sessions.added_here")}
      className="mt-4 rounded-card border border-line bg-inset px-3.5 py-3"
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <h2 className="text-label font-semibold text-ink">{t("direction-sessions.added_here")}</h2>
          {detail && !detail.sessions_unavailable && (
            <span className="rounded-full bg-field px-2 py-0.5 text-submeta font-medium text-ink-2 tabular-nums">
              {sessions.length}
            </span>
          )}
        </div>
        {sessions.length > 0 && (
          <IconButton
            icon={collapsed ? "unfoldToggle" : "foldToggle"}
            label={collapsed ? t("sidebar.open_all") : t("sidebar.fold_all")}
            onClick={() => {
              if (collapsed) {
                setCollapsed(false);
                setShowAll(true);
              } else {
                setCollapsed(true);
              }
            }}
          />
        )}
      </div>

      {ended && (
        <p data-testid="direction-filed-ended" className="mt-2 flex items-center gap-1.5 text-meta text-ink-3">
          <Icon name="info" size={13} className="shrink-0" />
          <span>{t("direction-sessions.ended_readonly")}</span>
        </p>
      )}

      {loading && !detail && (
        <div className="py-3">
          <Loading />
        </div>
      )}

      {error !== undefined && !detail && (
        <div className="mt-2">
          <RowFailed text={errorText(error)} retry={t("todos.retry")} onRetry={load} />
        </div>
      )}

      {detail?.sessions_unavailable && (
        <div data-testid="direction-sessions-unavailable" className="mt-2">
          <RowFailed text={t("direction-sessions.sessions_unavailable")} retry={t("todos.retry")} onRetry={load} />
        </div>
      )}

      {detail && !detail.sessions_unavailable && sessions.length === 0 && (
        <div data-testid="direction-filed-sessions-empty" className="mt-2 py-2">
          <p className="text-meta font-medium text-ink-2">{t("direction-sessions.empty_title")}</p>
          {!ended && <p className="mt-0.5 text-label text-ink-3">{t("direction-sessions.empty_hint")}</p>}
        </div>
      )}

      {!collapsed && visibleSessions.length > 0 && (
        <ul className="mt-2 flex flex-col gap-0.5">
          {visibleSessions.map((s) => {
            const key = `${s.machine_id}/${s.session_id}`;
            const live = liveByKey.get(key) ?? conversations.find((c) => c.session_id === s.session_id);
            const route = filedSessionRoute(s, live, conversations);
            const title = filedSessionTitle(s, live, t("direction-sessions.agent_fallback"));
            const standing = filedSessionStanding(s, live?.state);
            const word = standingText(standing, now);
            return (
              <li
                key={key}
                data-testid="direction-filed-session-row"
                data-filed-session={key}
                className="group flex items-center gap-1 rounded-control transition-colors hover:bg-hover"
              >
                <a
                  href={href(route)}
                  onClick={(e) => onLinkClick(e, route)}
                  className="flex min-h-11 min-w-0 flex-1 items-center gap-2.5 px-2 py-1.5 text-left focus-visible:outline-2 focus-visible:outline-accent"
                >
                  <StatusMark state={standing.dot} size="sm" label={false} />
                  <span className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                      <span className="min-w-0 truncate text-meta font-medium text-ink">{title}</span>
                      {s.source === "leader" && (
                        <span
                          data-filed-source="leader"
                          className="shrink-0 rounded-full bg-field px-1.5 py-0.5 text-submeta font-medium text-ink-3"
                        >
                          {t("direction-sessions.source_leader")}
                        </span>
                      )}
                    </span>
                    {word && (
                      <span className={cx("block truncate text-label", standingTone(standing))}>
                        {word}
                      </span>
                    )}
                  </span>
                </a>
                {!ended && (
                  <IconButton
                    icon="more"
                    label={t("direction-sessions.row_actions", { title })}
                    onClick={(e) => {
                      e.stopPropagation();
                      const anchor = e.currentTarget;
                      setRowMenu((cur) => (cur?.anchor === anchor ? null : { session: s, anchor }));
                    }}
                    className="mr-1 shrink-0"
                  />
                )}
              </li>
            );
          })}
        </ul>
      )}

      {!collapsed && sessions.length > DIRECTION_FILED_FIRST_COUNT && (
        <div className="mt-2">
          <Button
            tone="quiet"
            testId="direction-sessions-show-all"
            onClick={() => setShowAll((v) => !v)}
            className="whitespace-nowrap text-label"
          >
            {showAll
              ? t("direction-sessions.show_first", { count: DIRECTION_FILED_FIRST_COUNT })
              : t("direction-sessions.show_all", { count: sessions.length })}
          </Button>
        </div>
      )}

      {rowMenu && (
        <Menu
          anchor={rowMenu.anchor}
          onClose={() => setRowMenu(null)}
          align="right"
          items={menuItems}
        />
      )}

      <MoveToDirectionDialog
        open={Boolean(moveTarget)}
        session={moveTarget}
        currentDirectionId={id}
        headers={headers}
        onClose={() => setMoveTarget(null)}
      />
    </section>
  );
}
