// Lazy unified Direction assignment dialog for orthogonal pins + directions (#32533):
// Presents 3 mutually exclusive organization states for a non-direction conversation
// (Standalone chat / File under an existing direction / Standalone direction), or manages
// an active direction (Direction details + inline-confirmed End direction preserving pin state).
import { useEffect, useMemo, useState } from "react";
import { t } from "../i18n";
import { api, enc, errorText } from "../lib/api";
import {
  findFiledDirectionId,
  type DirectionFilingAnswer,
  type DirectionFilingTarget,
} from "../lib/direction-sessions";
import { canFileSessionToDirection, useDirectionSessionsOn } from "../lib/direction-sessions-gate";
import {
  directionTitle,
  leaderDirections,
  refreshDirectionTree,
  useDirectionTree,
  type Direction,
} from "../lib/direction-tree";
import { sessionTitle } from "../lib/format";
import { navigate, type Route } from "../lib/router";
import { refreshAssistant, useStore } from "../lib/store";
import type { Session } from "../lib/types";
import { Button, cx, Dialog, toast } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { SearchField } from "../ui/SearchField";
import { runDirectionMove, type MoveNotifyFn } from "./MoveToDirectionDialog";

type AssignmentMode = "standalone" | "filed" | "direction";

export interface DirectionAssignmentDialogProps {
  open: boolean;
  session?: Session | null;
  /** Whether `session` is currently an active direction leader. */
  leader?: boolean;
  /** Controlled direction choices (skips global direction tree store in tests). */
  directions?: readonly Direction[];
  /** Controlled currently filed direction id (skips global direction tree lookup in tests). */
  currentDirectionId?: string | null;
  /** Controlled filing capability (skips store gate in tests). */
  canFile?: boolean;
  headers?: HeadersInit;
  onClose: () => void;
  onNavigate?: (to: Route) => void;
  onFile?: (machineId: string, sessionId: string, target: DirectionFilingTarget) => Promise<DirectionFilingAnswer>;
  onLead?: (session: Session, on: boolean) => Promise<unknown>;
  onNotify?: MoveNotifyFn;
  onRefresh?: () => Promise<unknown> | void;
}

export function DirectionAssignmentDialog(props: DirectionAssignmentDialogProps) {
  if (props.directions !== undefined && props.currentDirectionId !== undefined && props.canFile !== undefined) {
    return (
      <DirectionAssignmentDialogView
        {...props}
        directions={props.directions}
        currentDirectionId={props.currentDirectionId}
        canFile={props.canFile}
      />
    );
  }
  return <StoreDirectionAssignmentDialog {...props} />;
}

function StoreDirectionAssignmentDialog(props: DirectionAssignmentDialogProps) {
  const tree = useDirectionTree();
  const assistant = useStore((s) => s.assistant);
  const sessionsEnabled = useDirectionSessionsOn();
  const directions = useMemo(
    () => props.directions ?? leaderDirections(tree),
    [props.directions, tree],
  );
  const inferredCurrent = useMemo(() => {
    if (props.currentDirectionId !== undefined) return props.currentDirectionId;
    if (!props.session) return null;
    return findFiledDirectionId(props.session.machine_id, props.session.session_id, tree) ?? null;
  }, [props.currentDirectionId, props.session, tree]);
  const canFile = props.canFile ?? Boolean(
    props.session
    && sessionsEnabled
    && (inferredCurrent || canFileSessionToDirection(props.session, { tree, assistant })),
  );
  return (
    <DirectionAssignmentDialogView
      {...props}
      directions={directions}
      currentDirectionId={inferredCurrent}
      canFile={canFile}
    />
  );
}

interface DirectionAssignmentDialogViewProps
  extends Omit<DirectionAssignmentDialogProps, "directions" | "currentDirectionId" | "canFile"> {
  directions: readonly Direction[];
  currentDirectionId: string | null;
  canFile: boolean;
}

function RadioDot({ checked }: { checked: boolean }) {
  return (
    <span
      aria-hidden
      className={cx(
        "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border",
        checked ? "border-accent bg-accent text-white" : "border-line-strong bg-surface",
      )}
    >
      {checked && <span className="size-1.5 rounded-full bg-white" />}
    </span>
  );
}

function DirectionAssignmentDialogView({
  open,
  session,
  leader = false,
  directions,
  currentDirectionId,
  canFile,
  headers,
  onClose,
  onNavigate,
  onFile,
  onLead,
  onNotify,
  onRefresh,
}: DirectionAssignmentDialogViewProps) {
  const initialMode: AssignmentMode = currentDirectionId ? "filed" : "standalone";
  const [mode, setMode] = useState<AssignmentMode>(initialMode);
  const [selectedDirectionId, setSelectedDirectionId] = useState<string>(currentDirectionId ?? "");
  const [query, setQuery] = useState("");
  const [confirmingEnd, setConfirmingEnd] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const availableDirections = useMemo(
    () => directions.filter((d) => !session || d.id !== session.session_id),
    [directions, session],
  );

  useEffect(() => {
    if (!open) return;
    setMode(currentDirectionId ? "filed" : "standalone");
    setSelectedDirectionId(currentDirectionId ?? availableDirections[0]?.id ?? "");
    setQuery("");
    setConfirmingEnd(false);
    setBusy(false);
    setError("");
  }, [open, session?.session_id, leader, currentDirectionId]);

  const filteredDirections = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return availableDirections;
    return availableDirections.filter((d) => directionTitle(d).toLowerCase().includes(q));
  }, [availableDirections, query]);

  const title = session ? (session.title || sessionTitle(session) || t("direction-sessions.agent_fallback")) : "";
  const notify: MoveNotifyFn = onNotify ?? ((msg, tone, action) => toast(msg, tone, action));
  const doLead = onLead ?? ((s: Session, on: boolean) => api(`/assistant/directions/${enc(s.session_id)}/${on ? "make" : "end"}`, { method: "POST", json: {} }));
  const doRefresh = async () => {
    if (onRefresh) {
      await Promise.resolve(onRefresh()).catch(() => {});
      return;
    }
    await Promise.allSettled([refreshAssistant(), refreshDirectionTree()]);
  };

  const handleOpenDetails = () => {
    if (!session || busy) return;
    (onNavigate ?? navigate)({ name: "todos", direction: session.session_id, manager: session.manager });
    onClose();
  };

  const handleEndDirection = async () => {
    if (!session || busy) return;
    setBusy(true);
    setError("");
    try {
      await doLead(session, false);
      notify(t("conversation-menu.leader_ended", { title }), "ok");
      await doRefresh();
      onClose();
    } catch (err) {
      setError(t("conversation-menu.leader_failed", { error: errorText(err) }));
    } finally {
      setBusy(false);
    }
  };

  const effectiveSelectedId = selectedDirectionId && availableDirections.some((d) => d.id === selectedDirectionId)
    ? selectedDirectionId
    : availableDirections[0]?.id ?? "";

  const hasChanged = mode === "direction"
    || (mode === "standalone" && Boolean(currentDirectionId))
    || (mode === "filed" && canFile && Boolean(effectiveSelectedId) && effectiveSelectedId !== (currentDirectionId ?? ""));

  const canSubmit = !busy && hasChanged && (mode !== "filed" || (canFile && Boolean(effectiveSelectedId)));

  const handleSubmit = async () => {
    if (!session || !canSubmit) return;
    setBusy(true);
    setError("");
    try {
      if (mode === "direction") {
        await doLead(session, true);
        notify(t("conversation-menu.leader_made", { title }), "ok");
        await doRefresh();
        onClose();
        return;
      }
      const target: DirectionFilingTarget = mode === "filed" ? effectiveSelectedId : "";
      const targetName = mode === "filed"
        ? directionTitle(availableDirections.find((d) => d.id === effectiveSelectedId)!)
        : undefined;
      const answer = await runDirectionMove({
        machineId: session.machine_id,
        sessionId: session.session_id,
        target,
        targetName,
        headers,
        onFile,
        onNotify: notify,
        onRefresh: doRefresh,
      });
      if (answer) onClose();
    } catch (err) {
      setError(mode === "direction" ? t("conversation-menu.leader_failed", { error: errorText(err) }) : errorText(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open && Boolean(session)}
      onClose={busy ? () => {} : onClose}
      title={t("direction-sessions.assign_title")}
      width={440}
    >
      <div className="flex flex-col gap-3" data-direction-assignment-dialog="">
        {title && (
          <p className="truncate text-label text-ink-2" title={title}>
            {title}
          </p>
        )}

        {leader ? (
          <div className="flex flex-col gap-3">
            <div
              data-direction-active-card=""
              className="flex items-start gap-2.5 rounded-control border border-line bg-field px-3 py-2.5"
            >
              <span
                aria-hidden
                className="flex size-7 shrink-0 items-center justify-center rounded-control bg-accent-tint text-accent-ink"
              >
                <Icon name="target" size={14} stroke={2} />
              </span>
              <div className="min-w-0 flex-1">
                <div className="text-meta font-medium text-ink">{t("direction-sessions.assign_active_title")}</div>
                <p className="mt-0.5 text-label text-ink-2">{t("direction-sessions.assign_active_desc")}</p>
              </div>
            </div>

            <button
              type="button"
              data-direction-open-details=""
              disabled={busy}
              onClick={handleOpenDetails}
              className="flex min-h-10 w-full items-center gap-2 rounded-control border border-line bg-surface px-3 py-2 text-left text-meta text-ink transition-colors motion-reduce:transition-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent disabled:opacity-60"
            >
              <Icon name="target" size={14} stroke={1.9} className="shrink-0 text-ink-3" />
              <span className="min-w-0 flex-1 truncate">{t("external-sources.direction_details")}</span>
              <Icon name="chevronRight" size={13} stroke={2.1} className="shrink-0 text-ink-3" />
            </button>

            <div className="border-t border-line pt-3">
              {confirmingEnd ? (
                <div
                  data-direction-end-confirm-panel=""
                  className="flex flex-col gap-2.5 rounded-control border border-line bg-field px-3 py-2.5"
                >
                  <p className="text-label text-ink-2">{t("direction-sessions.assign_end_confirm_detail")}</p>
                  <div className="flex items-center justify-end gap-2">
                    <Button
                      tone="secondary"
                      disabled={busy}
                      onClick={() => {
                        setConfirmingEnd(false);
                        setError("");
                      }}
                      className="whitespace-nowrap"
                    >
                      {t("common.cancel")}
                    </Button>
                    <Button
                      tone="danger"
                      disabled={busy}
                      data-direction-end-confirm=""
                      onClick={() => void handleEndDirection()}
                      className="whitespace-nowrap"
                    >
                      {t("conversation-menu.end_leader_confirm")}
                    </Button>
                  </div>
                </div>
              ) : (
                <button
                  type="button"
                  data-direction-end-trigger=""
                  disabled={busy}
                  onClick={() => {
                    setConfirmingEnd(true);
                    setError("");
                  }}
                  className="flex min-h-10 w-full items-center gap-2 rounded-control px-2.5 py-2 text-left text-meta text-red transition-colors motion-reduce:transition-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent disabled:opacity-60"
                >
                  <Icon name="x" size={14} stroke={2} className="shrink-0" />
                  <span className="min-w-0 flex-1 truncate">{t("conversation-menu.end_leader")}</span>
                </button>
              )}
            </div>

            {error && (
              <p role="alert" className="text-label text-red">
                {error}
              </p>
            )}

            {!confirmingEnd && (
              <div className="flex justify-end">
                <Button tone="secondary" onClick={onClose} disabled={busy} className="whitespace-nowrap">
                  {t("common.close")}
                </Button>
              </div>
            )}
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            <div
              role="radiogroup"
              aria-label={t("direction-sessions.assign_role_group")}
              className="flex flex-col gap-2"
            >
              {/* 1. Standalone chat */}
              <div
                className={cx(
                  "rounded-control border",
                  mode === "standalone" ? "border-accent bg-accent-tint" : "border-line bg-surface hover:bg-hover",
                )}
              >
                <button
                  type="button"
                  role="radio"
                  aria-checked={mode === "standalone"}
                  data-direction-mode="standalone"
                  disabled={busy}
                  onClick={() => {
                    setMode("standalone");
                    setError("");
                  }}
                  className="flex w-full items-start gap-2.5 px-3 py-2.5 text-left focus-visible:outline-2 focus-visible:outline-accent"
                >
                  <RadioDot checked={mode === "standalone"} />
                  <span className="min-w-0 flex-1">
                    <span className="block text-meta font-medium text-ink">
                      {t("direction-sessions.assign_standalone")}
                    </span>
                    <span className="mt-0.5 block text-label text-ink-2">
                      {t("direction-sessions.assign_standalone_desc")}
                    </span>
                  </span>
                </button>
              </div>

              {/* 2. Filed under an existing direction */}
              <div
                className={cx(
                  "rounded-control border",
                  mode === "filed" ? "border-accent bg-accent-tint" : "border-line bg-surface hover:bg-hover",
                )}
              >
                <button
                  type="button"
                  role="radio"
                  aria-checked={mode === "filed"}
                  data-direction-mode="filed"
                  disabled={busy}
                  onClick={() => {
                    setMode("filed");
                    setError("");
                  }}
                  className="flex w-full items-start gap-2.5 px-3 py-2.5 text-left focus-visible:outline-2 focus-visible:outline-accent"
                >
                  <RadioDot checked={mode === "filed"} />
                  <span className="min-w-0 flex-1">
                    <span className="block text-meta font-medium text-ink">
                      {t("direction-sessions.assign_filed")}
                    </span>
                    <span className="mt-0.5 block text-label text-ink-2">
                      {t("direction-sessions.assign_filed_desc")}
                    </span>
                  </span>
                </button>

                {mode === "filed" && (
                  <div className="border-t border-line/70 px-3 pt-2 pb-2.5">
                    {!canFile ? (
                      <p className="py-1 text-label text-ink-3">{t("direction-sessions.not_available")}</p>
                    ) : availableDirections.length === 0 ? (
                      <p className="py-1 text-label text-ink-3">{t("direction-sessions.no_directions")}</p>
                    ) : (
                      <div className="flex flex-col gap-1.5">
                        {availableDirections.length > 3 && (
                          <SearchField
                            value={query}
                            onChange={setQuery}
                            placeholder={t("direction-sessions.assign_search_placeholder")}
                            tone="inset"
                          />
                        )}
                        <div role="list" className="flex max-h-[260px] flex-col gap-0.5 overflow-y-auto">
                          {filteredDirections.length === 0 ? (
                            <p className="py-2 text-center text-label text-ink-3">{t("sidebar.no_match")}</p>
                          ) : (
                            filteredDirections.map((d) => {
                              const name = directionTitle(d);
                              const chosen = effectiveSelectedId === d.id;
                              return (
                                <button
                                  key={d.id}
                                  type="button"
                                  role="listitem"
                                  disabled={busy}
                                  data-direction-option={d.id}
                                  aria-pressed={chosen}
                                  onClick={() => {
                                    setSelectedDirectionId(d.id);
                                    setError("");
                                  }}
                                  className={cx(
                                    "flex min-h-9 w-full items-center gap-2 rounded-control px-2.5 py-1.5 text-left text-meta transition-colors motion-reduce:transition-none focus-visible:outline-2 focus-visible:outline-accent",
                                    chosen ? "bg-surface font-medium text-ink shadow-hairline" : "text-ink-2 hover:bg-hover hover:text-ink",
                                  )}
                                >
                                  <Icon name="target" size={13} stroke={1.9} className={cx("shrink-0", chosen ? "text-accent" : "text-ink-3")} />
                                  <span className="min-w-0 flex-1 truncate">{name}</span>
                                  {chosen && <Icon name="check" size={13} stroke={2.4} className="shrink-0 text-accent" />}
                                </button>
                              );
                            })
                          )}
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </div>

              {/* 3. Standalone direction */}
              <div
                className={cx(
                  "rounded-control border",
                  mode === "direction" ? "border-accent bg-accent-tint" : "border-line bg-surface hover:bg-hover",
                )}
              >
                <button
                  type="button"
                  role="radio"
                  aria-checked={mode === "direction"}
                  data-direction-mode="direction"
                  disabled={busy}
                  onClick={() => {
                    setMode("direction");
                    setError("");
                  }}
                  className="flex w-full items-start gap-2.5 px-3 py-2.5 text-left focus-visible:outline-2 focus-visible:outline-accent"
                >
                  <RadioDot checked={mode === "direction"} />
                  <span className="min-w-0 flex-1">
                    <span className="block text-meta font-medium text-ink">
                      {t("direction-sessions.assign_direction")}
                    </span>
                    <span className="mt-0.5 block text-label text-ink-2">
                      {t("direction-sessions.assign_direction_desc")}
                    </span>
                  </span>
                </button>

                {mode === "direction" && (
                  <div
                    data-direction-confirm-copy=""
                    className="border-t border-line/70 px-3 py-2 text-label text-ink-2"
                  >
                    {t("direction-sessions.assign_direction_confirm_detail")}
                  </div>
                )}
              </div>
            </div>

            {error && (
              <p role="alert" className="text-label text-red">
                {error}
              </p>
            )}

            <div className="mt-0.5 flex items-center justify-end gap-2">
              <Button tone="secondary" onClick={onClose} disabled={busy} className="whitespace-nowrap">
                {t("common.cancel")}
              </Button>
              <Button
                tone="primary"
                data-direction-assign-submit=""
                onClick={() => void handleSubmit()}
                disabled={!canSubmit}
                className="whitespace-nowrap"
              >
                {mode === "direction" ? t("direction-sessions.assign_make_action") : t("common.save")}
              </Button>
            </div>
          </div>
        )}
      </div>
    </Dialog>
  );
}
