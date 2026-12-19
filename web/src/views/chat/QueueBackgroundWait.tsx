// Progressive inline background-wait disclosure for QueuePanel (#21108): loaded lazily with QueuePanel so
// first-screen bundle bytes stay unchanged. Surfaces shell/monitor background commands still holding an open
// foreground turn after the latest reply has already been written.
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { t } from "../../i18n";
import { stalledText } from "../../lib/background-work";
import { useStore } from "../../lib/store";
import type { BackgroundTask } from "../../lib/types";
import { TICKING_DURATION, workDuration } from "../../lib/work-groups";
import { Collapse, copyText, cx, Spinner, useNow } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { useEscapeClose } from "../../ui/overlay";
import { formatBackgroundWhat } from "./background-what";

const EPOCH_FLOOR_MS = 86_400_000;

function validStartMs(iso: string | undefined): number | null {
  const ms = Date.parse(iso ?? "");
  return Number.isFinite(ms) && ms > EPOCH_FLOOR_MS ? ms : null;
}

function taskSummary(task: BackgroundTask): string {
  const raw = task.description?.trim() || task.command?.trim() || "";
  return raw ? formatBackgroundWhat(raw).split("\n", 1)[0]?.trim() ?? "" : "";
}

function OfflineReader({ children }: { children: (offline: boolean) => ReactNode }) {
  const offline = useStore((s) => s.conn === "offline");
  return <>{children(offline)}</>;
}

export function ResolveOffline({ offline, children }: { offline?: boolean; children: (offline: boolean) => ReactNode }) {
  if (offline !== undefined) return <>{children(offline)}</>;
  return <OfflineReader>{children}</OfflineReader>;
}

function useBackgroundWaitClock(waitTasks: readonly BackgroundTask[], stalledSince: string | undefined, offline: boolean) {
  const hasTimedTask = waitTasks.some((task) => validStartMs(task.started_at) !== null);
  const hasStalledAt = validStartMs(stalledSince) !== null;
  const now = useNow(hasTimedTask ? 1000 : 60_000, !offline && (hasTimedTask || hasStalledAt));
  const stalledLabel = stalledText(stalledSince, now);
  const lead = waitTasks[0];
  const leadTitle = lead ? taskSummary(lead) : "";
  const more = Math.max(0, waitTasks.length - 1);
  const leadStarted = lead ? validStartMs(lead.started_at) : null;
  const leadDuration = leadStarted !== null ? workDuration(Math.max(0, now - leadStarted), TICKING_DURATION) : "";
  return { now, stalledLabel, leadTitle, more, leadDuration };
}

export interface WaitHeaderProps {
  waitTasks: readonly BackgroundTask[];
  stalledSince?: string;
  offline?: boolean;
  open: boolean;
  inspectorId: string;
  toggleRef: RefObject<HTMLButtonElement | null>;
  onToggle: () => void;
}

/** Interactive blocking-cause pill embedded inside QueuePanel's single header row when messages are queued. */
export function QueueWaitCausePill(props: WaitHeaderProps) {
  if (!props.waitTasks.length) return null;
  return (
    <ResolveOffline offline={props.offline}>
      {(offline) => <QueueWaitCausePillView {...props} offline={offline} />}
    </ResolveOffline>
  );
}

function QueueWaitCausePillView({ waitTasks, stalledSince, offline, open, inspectorId, toggleRef, onToggle }: WaitHeaderProps & { offline: boolean }) {
  const { stalledLabel, leadTitle, more, leadDuration } = useBackgroundWaitClock(waitTasks, stalledSince, offline);
  const stalled = Boolean(stalledLabel);
  const label = stalled
    ? stalledLabel
    : leadTitle
      ? t("chat-queuepanel.waiting_on", { task: leadTitle })
      : t("chat-queuepanel.waiting_fallback");

  return (
    <button
      ref={toggleRef}
      type="button"
      data-queue-wait-toggle
      aria-expanded={open}
      aria-controls={open ? inspectorId : undefined}
      title={leadTitle || label}
      onClick={onToggle}
      className={cx(
        "touch-hit inline-flex min-w-0 items-center gap-1.5 overflow-hidden rounded-full border px-2 py-0.5 text-submeta leading-tight font-medium whitespace-nowrap transition-colors",
        stalled
          ? "border-orange/40 bg-orange-tint text-orange hover:opacity-90"
          : "border-line-strong bg-field text-ink hover:bg-hover-2",
      )}
    >
      {stalled ? (
        <Icon name="warning" size={11} stroke={2.1} className="shrink-0" />
      ) : (
        <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-green" />
      )}
      <span className="min-w-0 truncate">{label}</span>
      {more > 0 && (
        <span className={cx("shrink-0 tabular-nums", stalled ? "opacity-85" : "text-ink-3")}>{`+${more}`}</span>
      )}
      {!stalled && leadDuration && (
        <span data-queue-wait-elapsed className="shrink-0 tabular-nums text-ink-3">{leadDuration}</span>
      )}
      <Icon name="chevron" size={11} stroke={2.2} className={cx("shrink-0 opacity-75 transition-transform duration-200", open && "rotate-180")} />
    </button>
  );
}

/** Compact single-line ambient wait strip docked at the top of the composer when no messages are queued yet. */
export function AmbientBackgroundWaitBar(props: WaitHeaderProps & { borderBottom?: boolean }) {
  if (!props.waitTasks.length) return null;
  return (
    <ResolveOffline offline={props.offline}>
      {(offline) => <AmbientBackgroundWaitBarView {...props} offline={offline} />}
    </ResolveOffline>
  );
}

function AmbientBackgroundWaitBarView({
  waitTasks,
  stalledSince,
  offline,
  open,
  inspectorId,
  toggleRef,
  onToggle,
  borderBottom = false,
}: WaitHeaderProps & { offline: boolean; borderBottom?: boolean }) {
  const { stalledLabel, leadTitle, more, leadDuration } = useBackgroundWaitClock(waitTasks, stalledSince, offline);
  const stalled = Boolean(stalledLabel);

  return (
    <div
      data-queue-ambient-wait
      className={cx(
        "flex min-h-8 items-center justify-between gap-2 px-3 py-1.5 text-label",
        borderBottom && "border-b border-line",
      )}
    >
      <div className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
        {stalled ? (
          <Icon name="warning" size={12} stroke={2.1} className="shrink-0 text-orange" />
        ) : (
          <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-green" />
        )}
        {stalled ? (
          <>
            <span className="min-w-0 truncate font-medium text-orange" title={stalledLabel}>
              {stalledLabel}
            </span>
            {leadTitle && (
              <span className="hidden min-w-0 items-center gap-1.5 sm:inline-flex">
                <span aria-hidden className="shrink-0 text-ink-3">·</span>
                <span className="min-w-0 truncate font-medium text-ink" title={leadTitle}>{leadTitle}</span>
              </span>
            )}
          </>
        ) : (
          <>
            <span
              className={cx("min-w-0 truncate font-medium text-ink-2", leadTitle && "max-w-[45%]")}
              title={t("chat-queuepanel.ambient_running")}
            >
              {t("chat-queuepanel.ambient_running")}
            </span>
            {leadTitle && (
              <>
                <span aria-hidden className="shrink-0 text-ink-3">·</span>
                <span className="min-w-0 truncate font-medium text-ink" title={leadTitle}>{leadTitle}</span>
              </>
            )}
          </>
        )}
        {more > 0 && <span className="shrink-0 tabular-nums text-ink-3">{`+${more}`}</span>}
      </div>
      <div className="flex shrink-0 items-center gap-2">
        {!stalled && leadDuration && (
          <span data-queue-wait-elapsed className="tabular-nums text-ink-3">{leadDuration}</span>
        )}
        <button
          ref={toggleRef}
          type="button"
          data-queue-wait-toggle
          aria-expanded={open}
          aria-controls={open ? inspectorId : undefined}
          onClick={onToggle}
          className="touch-hit inline-flex h-6 shrink-0 items-center gap-1 rounded-full border border-line bg-field px-2 text-submeta leading-none font-medium whitespace-nowrap text-ink-2 transition-colors hover:bg-hover-2 hover:text-ink"
        >
          <span>{t("chat-queuepanel.wait_details")}</span>
          <Icon name="chevron" size={11} stroke={2.2} className={cx("shrink-0 transition-transform duration-200", open && "rotate-180")} />
        </button>
      </div>
    </div>
  );
}

/** Compact one-line summary label used on landscape-phone triggers when only background wait tasks are active. */
export function CompactBackgroundWaitLabel({
  waitTasks,
  stalledSince,
  offline,
}: {
  waitTasks: readonly BackgroundTask[];
  stalledSince?: string;
  offline?: boolean;
}) {
  if (!waitTasks.length) return null;
  return (
    <ResolveOffline offline={offline}>
      {(resolved) => <CompactBackgroundWaitLabelView waitTasks={waitTasks} stalledSince={stalledSince} offline={resolved} />}
    </ResolveOffline>
  );
}

function CompactBackgroundWaitLabelView({
  waitTasks,
  stalledSince,
  offline,
}: {
  waitTasks: readonly BackgroundTask[];
  stalledSince?: string;
  offline: boolean;
}) {
  const { stalledLabel, leadTitle, more, leadDuration } = useBackgroundWaitClock(waitTasks, stalledSince, offline);
  const stalled = Boolean(stalledLabel);
  const text = stalled
    ? stalledLabel
    : leadTitle
      ? t("chat-queuepanel.waiting_on", { task: leadTitle })
      : t("chat-queuepanel.ambient_running");

  return (
    <>
      <Icon name={stalled ? "warning" : "clock"} size={13} className={cx("shrink-0", stalled && "text-orange")} />
      <span className={cx("min-w-0 flex-1 truncate", stalled && "text-orange")}>
        {more > 0 ? `${text} +${more}` : text}
      </span>
      {!stalled && leadDuration && (
        <span data-queue-wait-elapsed className="shrink-0 tabular-nums text-ink-3">{leadDuration}</span>
      )}
    </>
  );
}

export interface QueueWaitInspectorProps {
  waitTasks: readonly BackgroundTask[];
  stalledSince?: string;
  offline?: boolean;
  open: boolean;
  inspectorId: string;
  toggleRef: RefObject<HTMLButtonElement | null>;
  hasBelow: boolean;
  onClose: () => void;
  onStopWait?: () => Promise<void> | void;
  stoppingWait?: boolean;
  onOpenBackgroundTask?: (task: BackgroundTask) => void;
  onCopyCommand?: (command: string) => void | Promise<void>;
  onNotify?: (message: string, tone?: "ok" | "error") => void;
}

/** Expandable inline background task inspector rendered under the unified composer top slot. */
export function QueueWaitInspector(props: QueueWaitInspectorProps) {
  if (!props.waitTasks.length) return null;
  return (
    <ResolveOffline offline={props.offline}>
      {(offline) => <QueueWaitInspectorView {...props} offline={offline} />}
    </ResolveOffline>
  );
}

function QueueWaitInspectorView({
  waitTasks,
  stalledSince,
  offline,
  open,
  inspectorId,
  toggleRef,
  hasBelow,
  onClose,
  onStopWait,
  stoppingWait = false,
  onOpenBackgroundTask,
  onCopyCommand,
  onNotify,
}: QueueWaitInspectorProps & { offline: boolean }) {
  const { now, stalledLabel } = useBackgroundWaitClock(waitTasks, stalledSince, offline);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const inspectorRef = useRef<HTMLDivElement>(null);

  const closeAndRestoreFocus = () => {
    onClose();
    queueMicrotask(() => toggleRef.current?.focus({ preventScroll: true }));
  };

  // Bubble-phase Escape via useEscapeClose lets composer pickers, image stage, dialogs, and menus handle Esc first.
  useEscapeClose(open, () => {
    if (document.querySelector('[role="dialog"],[role="menu"],[role="listbox"],[data-composer-image-stage="open"]')) return;
    const hadFocus = Boolean(inspectorRef.current?.contains(document.activeElement));
    onClose();
    if (hadFocus) queueMicrotask(() => toggleRef.current?.focus({ preventScroll: true }));
  });

  useEffect(() => {
    if (!copiedId) return;
    const timer = setTimeout(() => setCopiedId(null), 1600);
    return () => clearTimeout(timer);
  }, [copiedId]);

  const stalled = Boolean(stalledLabel);

  const handleCopy = async (task: BackgroundTask) => {
    if (!task.command) return;
    if (onCopyCommand) {
      try {
        await onCopyCommand(task.command);
        onNotify?.(t("ui-atoms.copied"), "ok");
        setCopiedId(task.id);
      } catch {
        onNotify?.(t("ui-atoms.copy_failed"), "error");
      }
      return;
    }
    const ok = await copyText(task.command);
    if (ok) setCopiedId(task.id);
  };

  return (
    <Collapse open={open} lazy>
      <div
        ref={inspectorRef}
        id={inspectorId}
        data-queue-wait-inspector={open ? "open" : "closing"}
        className={cx("space-y-2 border-t border-line bg-inset px-3 py-2", hasBelow && "border-b")}
      >
        <div className="flex flex-wrap items-center justify-between gap-2 text-submeta text-ink-3">
          <span>{t("chat-queuepanel.wait_inspector_count", { count: waitTasks.length })}</span>
          <div className="ml-auto flex shrink-0 items-center gap-1.5">
            {onStopWait && (
              <button
                type="button"
                data-queue-wait-stop
                disabled={stoppingWait}
                title={t("chat-queuepanel.wait_stop_tip")}
                onClick={() => void onStopWait()}
                className="touch-hit inline-flex h-6 items-center gap-1 rounded-full border border-line-strong bg-surface px-2.5 text-submeta leading-none font-medium whitespace-nowrap text-ink transition-colors enabled:hover:bg-hover-2 disabled:opacity-50"
              >
                {stoppingWait ? <Spinner size={11} /> : <Icon name="stop" size={10} />}
                <span>{t("chat-queuepanel.wait_stop")}</span>
              </button>
            )}
            <button
              type="button"
              data-queue-wait-hide
              onClick={closeAndRestoreFocus}
              className="touch-hit inline-flex h-6 items-center rounded-full px-2 text-submeta leading-none font-medium whitespace-nowrap text-ink-2 transition-colors hover:bg-hover hover:text-ink"
            >
              {t("chat-queuepanel.wait_hide")}
            </button>
          </div>
        </div>

        <div className="max-h-60 space-y-1.5 overflow-y-auto overscroll-contain">
          {waitTasks.map((task) => {
            const title = taskSummary(task) || t(task.kind === "monitor" ? "lib-tasks.wake_kind_monitor" : "lib-tasks.kind_shell");
            const started = validStartMs(task.started_at);
            const duration = started !== null ? workDuration(Math.max(0, now - started), TICKING_DURATION) : "";
            const canOpenOutput = Boolean(onOpenBackgroundTask && (task.output_file || task.kind === "shell" || task.kind === "monitor"));
            const commandLine = task.command?.trim() ?? "";

            return (
              <div key={task.id} data-wait-task={task.id} className="space-y-1.5 rounded-[10px] border border-line bg-surface px-2.5 py-2">
                <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5">
                  <div className="flex min-w-[11rem] flex-1 flex-wrap items-center gap-1.5">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <Icon name={task.kind === "monitor" ? "monitor" : "terminal"} size={12} className="shrink-0 text-ink-3" />
                      <span className="min-w-0 truncate text-label font-medium text-ink" title={title}>{title}</span>
                    </span>
                    <span
                      className={cx(
                        "inline-flex min-w-0 max-w-full items-center truncate rounded-full px-2 py-0.5 text-submeta leading-none font-medium",
                        stalled ? "bg-orange-tint text-orange" : "bg-green-tint text-green",
                      )}
                    >
                      {stalled ? stalledLabel : t("chat-queuepanel.wait_running")}
                    </span>
                  </div>
                  <div className="ml-auto flex shrink-0 items-center gap-1.5">
                    {duration && <span className="text-submeta tabular-nums text-ink-3">{duration}</span>}
                    {commandLine && (
                      <button
                        type="button"
                        data-wait-copy={task.id}
                        aria-label={t("chat-queuepanel.wait_copy_command")}
                        title={t("chat-queuepanel.wait_copy_command")}
                        onClick={() => void handleCopy(task)}
                        className="touch-hit flex size-6 shrink-0 items-center justify-center rounded-full border border-line bg-field text-ink-2 transition-colors hover:bg-hover-2 hover:text-ink"
                      >
                        <Icon name={copiedId === task.id ? "check" : "copy"} size={11} stroke={2.1} />
                      </button>
                    )}
                    {canOpenOutput && (
                      <button
                        type="button"
                        data-wait-output={task.id}
                        onClick={() => onOpenBackgroundTask?.(task)}
                        className="touch-hit inline-flex h-6 shrink-0 items-center gap-1 rounded-full border border-line bg-field px-2 text-submeta leading-none font-medium whitespace-nowrap text-ink-2 transition-colors hover:bg-hover-2 hover:text-ink"
                      >
                        <span>{t("chat-queuepanel.wait_view_output")}</span>
                        <Icon name="external" size={11} />
                      </button>
                    )}
                  </div>
                </div>
                {commandLine && (
                  <div
                    className="truncate rounded-[6px] border border-line bg-inset px-2 py-1 font-mono text-submeta text-ink-3"
                    title={commandLine}
                  >
                    {commandLine}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>
    </Collapse>
  );
}
