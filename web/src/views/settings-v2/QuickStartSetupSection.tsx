// Focused "Quick start & readiness" section for Settings › Assistant (A1 presets, A5 readiness matrix, A6 onboarding).
// Quietly hides when all opt-in routes are unavailable (404 / switches off), shows honest read-only on 403,
// and strictly isolates reads & writes per assistant + credential owner.
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { credentialOwner, errorText, isAbort, subscribeCredentialOwner } from "../../lib/api";
import { useShownManager } from "../../lib/manager-choice";
import { navigate } from "../../lib/router";
import { refreshAssistant } from "../../lib/store";
import { Button, cx, Loading, Pill, toast, type PillTone } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { Group, SettingsHint } from "../settings/SettingsParts";
import {
  applyOnboardPreset, captureSetupScope, classifySetupError, fetchCapabilityMatrix, fetchOnboarding,
  fetchOnboardPresets, isSetupScopeCurrent, makeOnboardingReceiptId, presetBooleanValue, previewOnboardPreset,
  settleOnboardingStep, startOnboarding, type CapabilityMatrix, type CapabilityMatrixAction,
  type CapabilityMatrixId, type CapabilityMatrixState, type OnboardingAction, type OnboardingState,
  type OnboardingStepId, type OnboardPreset, type OnboardPresetDiff, type OnboardPresetId,
  type OnboardPresetKey, type OnboardPresetPreview, type OnboardPresetRequest, type OnboardPresetValue, type SetupScope,
} from "./quick-start-api";

type Slice<T> = { status: "loading" | "disabled" | "unsupported" | "forbidden" } | { status: "ready"; data: T } | { status: "error"; message: string };
interface AppliedFeedback { presetId: OnboardPresetId; applied: boolean; undoRequest?: OnboardPresetRequest }
interface SetupViewState {
  presets: Slice<OnboardPreset[]>; matrix: Slice<CapabilityMatrix>; onboarding: Slice<OnboardingState>;
  refreshing: boolean; selectedPreset: OnboardPresetId | null; preview: OnboardPresetPreview | null;
  previewLoading: boolean; previewError: string; applying: boolean; applyError: string;
  applyReadOnly: boolean; applied: AppliedFeedback | null; onboardingBusy: string | null;
  onboardingError: string; onboardingNotice: string; onboardingReadOnly: boolean; resumed: boolean;
}

const initialState = (): SetupViewState => ({
  presets: { status: "loading" }, matrix: { status: "loading" }, onboarding: { status: "loading" },
  refreshing: false, selectedPreset: null, preview: null, previewLoading: false, previewError: "",
  applying: false, applyError: "", applyReadOnly: false, applied: null,
  onboardingBusy: null, onboardingError: "", onboardingNotice: "", onboardingReadOnly: false, resumed: false,
});

const PRESET_ICON: Record<OnboardPresetId, IconName> = { daily: "sun", development: "code", multi_machine: "monitor", read_only: "shield" };
const CAP_ICON: Record<CapabilityMatrixId, IconName> = { model: "layers", launcher: "terminal", hub: "hub", push: "bell", channel: "plug" };
const MATRIX_TONE: Record<CapabilityMatrixState, PillTone> = { ok: "green", degraded: "orange", blocked: "red" };
const PRESET_KEY_LABEL: Record<OnboardPresetKey, string> = {
  "assistant.readonly_mode": "settings-quickstart.key_readonly_mode",
  "assistant.task_workspace_preference": "settings-quickstart.key_workspace_preference",
  "assistant.auto_supervision_mode": "settings-quickstart.key_supervision_mode",
  "assistant.autopull_idle_directions": "settings-quickstart.key_autopull_idle",
};
const PRESET_TEXT_VALUES: Record<string, string> = {
  "assistant.readonly_mode:sandbox": "settings-quickstart.val_sandbox",
  "assistant.readonly_mode:prompt": "settings-quickstart.val_prompt",
  "assistant.task_workspace_preference:prefer-existing": "settings-quickstart.val_prefer_existing",
  "assistant.task_workspace_preference:prefer-new": "settings-quickstart.val_prefer_new",
  "assistant.auto_supervision_mode:all": "settings-quickstart.val_supervision_all",
  "assistant.auto_supervision_mode:outcomes": "settings-quickstart.val_supervision_outcomes",
  "assistant.auto_supervision_mode:off": "settings-quickstart.val_supervision_off",
};

function presetValueLabel(key: OnboardPresetKey, value: OnboardPresetValue | undefined): string {
  if (!value) return t("settings-quickstart.preview_unset");
  if (value.kind === "boolean") return t(presetBooleanValue(value) ? "settings-quickstart.val_on" : "settings-quickstart.val_off");
  const mapped = PRESET_TEXT_VALUES[`${key}:${value.text}`];
  return mapped ? t(mapped) : value.text;
}

const buildUndoRequest = (presetId: OnboardPresetId, changes: readonly OnboardPresetDiff[]): OnboardPresetRequest | undefined =>
  changes.length > 0 && changes.every((c) => Boolean(c.before))
    ? { preset: presetId, changes: changes.map((c) => ({ key: c.key, value: c.before! })) }
    : undefined;

function mapSliceError(err: unknown): Slice<never> {
  const kind = classifySetupError(err);
  return kind === "forbidden" ? { status: "forbidden" } : kind === "unsupported" ? { status: "unsupported" } : kind === "unavailable" ? { status: "disabled" } : { status: "error", message: errorText(err) };
}

export interface QuickStartSetupSectionProps { manager?: string; linkedManager?: string; onIntegrations: () => void }

export function QuickStartSetupSection({ manager, linkedManager, onIntegrations }: QuickStartSetupSectionProps) {
  const shown = useShownManager();
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const targetManager = linkedManager ?? (shown || manager || "");
  const [view, setView] = useState<SetupViewState>(initialState);
  const patch = useCallback((p: Partial<SetupViewState>) => setView((prev) => ({ ...prev, ...p })), []);

  const mountedRef = useRef(true);
  const genRef = useRef(0);
  const targetRef = useRef(targetManager);
  targetRef.current = targetManager;
  const readAbortRef = useRef<AbortController | null>(null);
  const previewAbortRef = useRef<AbortController | null>(null);
  const applyAbortRef = useRef<AbortController | null>(null);
  const onboardingAbortRef = useRef<AbortController | null>(null);
  const previewSeqRef = useRef(0);
  const pendingReceiptRef = useRef<{ key: string; id: string } | null>(null);

  const isAlive = useCallback(
    (scope: SetupScope, gen: number) => mountedRef.current && genRef.current === gen && isSetupScopeCurrent(scope, targetRef.current),
    [],
  );
  const abortAll = useCallback(() => {
    readAbortRef.current?.abort();
    previewAbortRef.current?.abort();
    applyAbortRef.current?.abort();
    onboardingAbortRef.current?.abort();
    readAbortRef.current = previewAbortRef.current = applyAbortRef.current = onboardingAbortRef.current = null;
  }, []);

  const loadAll = useCallback(async (silent = false) => {
    if (!targetManager) return;
    readAbortRef.current?.abort();
    const controller = new AbortController();
    readAbortRef.current = controller;
    const gen = genRef.current;
    const scope = captureSetupScope(targetManager);
    if (silent) patch({ refreshing: true });

    const [presetRes, matrixRes, onboardRes] = await Promise.allSettled([
      fetchOnboardPresets(scope, controller.signal),
      fetchCapabilityMatrix(scope, controller.signal),
      fetchOnboarding(scope, controller.signal),
    ]);
    if (!isAlive(scope, gen) || controller.signal.aborted) return;

    const next: Partial<SetupViewState> = { refreshing: false };
    if (presetRes.status === "fulfilled") next.presets = presetRes.value ? { status: "ready", data: presetRes.value.presets } : { status: "unsupported" };
    else if (!isAbort(presetRes.reason)) next.presets = mapSliceError(presetRes.reason);
    if (matrixRes.status === "fulfilled") next.matrix = matrixRes.value ? { status: "ready", data: matrixRes.value } : { status: "unsupported" };
    else if (!isAbort(matrixRes.reason)) next.matrix = mapSliceError(matrixRes.reason);
    if (onboardRes.status === "fulfilled") {
      const reply = onboardRes.value;
      if (!reply) next.onboarding = { status: "unsupported" };
      else if (!reply.state.enabled) next.onboarding = { status: "disabled" };
      else {
        next.onboarding = { status: "ready", data: reply.state };
        next.resumed = reply.state.status === "in_progress" && reply.state.receipts.length > 0;
      }
    } else if (!isAbort(onboardRes.reason)) next.onboarding = mapSliceError(onboardRes.reason);
    patch(next);
  }, [targetManager, isAlive, patch]);

  // Immediately abort, clear, and reload on assistant switch or credential change (ABA-safe via genRef).
  useEffect(() => {
    mountedRef.current = true;
    abortAll();
    genRef.current += 1;
    previewSeqRef.current += 1;
    pendingReceiptRef.current = null;
    setView(initialState());
    void loadAll();
    return () => { abortAll(); genRef.current += 1; previewSeqRef.current += 1; };
  }, [targetManager, owner, abortAll, loadAll]);

  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; abortAll(); };
  }, [abortAll]);

  const handleSelectPreset = async (presetId: OnboardPresetId) => {
    if (!targetManager || view.applying) return;
    previewAbortRef.current?.abort();
    const controller = new AbortController();
    previewAbortRef.current = controller;
    const gen = genRef.current;
    const seq = ++previewSeqRef.current;
    const scope = captureSetupScope(targetManager);
    patch({ selectedPreset: presetId, preview: null, previewError: "", applyError: "", previewLoading: true });
    try {
      const res = await previewOnboardPreset(scope, { preset: presetId }, controller.signal);
      if (!isAlive(scope, gen) || previewSeqRef.current !== seq || controller.signal.aborted) return;
      patch({ preview: res, previewLoading: false });
    } catch (err) {
      if (isAbort(err) || !isAlive(scope, gen) || previewSeqRef.current !== seq) return;
      patch({
        previewLoading: false, applyReadOnly: view.applyReadOnly || classifySetupError(err) === "forbidden",
        previewError: t("settings-quickstart.preview_error", { error: errorText(err) }),
      });
    }
  };

  const handleApplyPreset = async (req: OnboardPresetRequest, isUndo = false) => {
    if (!targetManager || view.applying) return;
    const gen = genRef.current;
    const scope = captureSetupScope(targetManager);
    if (!isAlive(scope, gen)) return;
    applyAbortRef.current?.abort();
    const controller = new AbortController();
    applyAbortRef.current = controller;
    patch({ applying: true, applyError: "" });
    try {
      const res = await applyOnboardPreset(scope, req, controller.signal);
      if (!isAlive(scope, gen) || controller.signal.aborted) return;
      if (isUndo) {
        patch({ applying: false, applied: null, selectedPreset: null, preview: null });
        toast(t("settings-quickstart.apply_undone"), "ok");
      } else {
        patch({
          applying: false, selectedPreset: res.applied ? null : req.preset, preview: res.applied ? null : res.preview,
          applied: { presetId: req.preset, applied: res.applied, undoRequest: res.applied ? buildUndoRequest(req.preset, res.preview.changes) : undefined },
        });
        toast(res.applied ? t("settings-quickstart.apply_done", { preset: t(`settings-quickstart.preset_${req.preset}_title`) }) : t("settings-quickstart.apply_unchanged"), "ok");
      }
      if (!linkedManager) void refreshAssistant().catch(() => {});
    } catch (err) {
      if (isAbort(err) || !isAlive(scope, gen)) return;
      const forbidden = classifySetupError(err) === "forbidden";
      patch({
        applying: false, applyReadOnly: view.applyReadOnly || forbidden,
        applyError: forbidden ? t("settings-quickstart.apply_read_only") : t("settings-quickstart.apply_error", { error: errorText(err) }),
      });
    }
  };

  const runOnboardingMutation = async (busyKey: string, action: OnboardingAction, stepId?: OnboardingStepId) => {
    if (!targetManager || view.onboardingBusy) return;
    const gen = genRef.current;
    const scope = captureSetupScope(targetManager);
    if (!isAlive(scope, gen)) return;
    onboardingAbortRef.current?.abort();
    const controller = new AbortController();
    onboardingAbortRef.current = controller;
    const receiptKey = `${targetManager}:${action}:${stepId ?? ""}`;
    const receiptId = pendingReceiptRef.current?.key === receiptKey
      ? pendingReceiptRef.current.id
      : (pendingReceiptRef.current = { key: receiptKey, id: makeOnboardingReceiptId(action, stepId) }).id;
    patch({ onboardingBusy: busyKey, onboardingError: "", onboardingNotice: "" });
    try {
      const reply = action === "start"
        ? await startOnboarding(scope, receiptId, controller.signal)
        : await settleOnboardingStep(scope, action, stepId!, receiptId, controller.signal);
      if (!isAlive(scope, gen) || controller.signal.aborted) return;
      pendingReceiptRef.current = null;
      patch({ onboardingBusy: null, resumed: false, onboarding: reply.state.enabled ? { status: "ready", data: reply.state } : { status: "disabled" } });
    } catch (err) {
      if (isAbort(err) || !isAlive(scope, gen)) return;
      const kind = classifySetupError(err);
      if (kind === "forbidden") {
        pendingReceiptRef.current = null;
        patch({ onboardingBusy: null, onboardingReadOnly: true, onboardingError: t("settings-quickstart.read_only_notice") });
      } else if (kind === "conflict") {
        pendingReceiptRef.current = null;
        try {
          const latest = await fetchOnboarding(scope);
          if (!isAlive(scope, gen)) return;
          if (!latest) throw new Error("invalid onboarding reply");
          patch({
            onboardingBusy: null,
            onboardingNotice: t("settings-quickstart.onboarding_conflict"),
            onboarding: latest.state.enabled ? { status: "ready", data: latest.state } : { status: "disabled" },
            resumed: latest.state.enabled && latest.state.status === "in_progress",
          });
        } catch (refreshError) {
          if (isAbort(refreshError) || !isAlive(scope, gen)) return;
          patch({ onboardingBusy: null, onboardingError: t("settings-quickstart.onboarding_error", { error: errorText(refreshError) }) });
        }
      } else {
        patch({ onboardingBusy: null, onboardingError: t("settings-quickstart.onboarding_error", { error: errorText(err) }) });
      }
    }
  };

  const handleCapabilityAction = (action: CapabilityMatrixAction) => {
    const suffix = linkedManager ? `&manager=${encodeURIComponent(linkedManager)}` : "";
    if (action === "configure_model") navigate(`/settings?tab=models${suffix}`);
    else if (action === "install_launcher") navigate("/machines");
    else if (action === "reconnect_hub") navigate("/settings?tab=hub");
    else if (action === "enable_push") navigate("/settings?tab=notifications");
    else onIntegrations();
  };

  const allLoading = view.presets.status === "loading" && view.matrix.status === "loading" && view.onboarding.status === "loading";
  const anyReady = view.presets.status === "ready" || view.matrix.status === "ready" || view.onboarding.status === "ready";
  const anyForbidden = view.presets.status === "forbidden" || view.matrix.status === "forbidden" || view.onboarding.status === "forbidden";
  const anyError = view.presets.status === "error" || view.matrix.status === "error" || view.onboarding.status === "error";
  if (allLoading || (!anyReady && !anyForbidden && !anyError)) return null;

  if (!anyReady && !anyError && anyForbidden) {
    return (
      <Group anchor="quick-start" title={t("settings-quickstart.title")} right={<Pill data-quickstart-readonly="true">{t("settings-quickstart.read_only_badge")}</Pill>}>
        <div className="flex items-start gap-2.5 px-4 py-3 text-meta text-ink-2" data-quickstart-section="readonly">
          <Icon name="shield" size={15} className="mt-0.5 shrink-0 text-ink-3" />
          <p className="min-w-0 flex-1 leading-relaxed">{t("settings-quickstart.read_only_notice")}</p>
        </div>
      </Group>
    );
  }

  const closePreview = () => {
    previewAbortRef.current?.abort();
    previewSeqRef.current += 1;
    patch({ selectedPreset: null, preview: null, previewLoading: false, previewError: "", applyError: "" });
  };

  return (
    <Group
      anchor="quick-start"
      title={t("settings-quickstart.title")}
      right={<Button size="sm" tone="quiet" icon="retry" busy={view.refreshing} testId="quickstart-refresh" onClick={() => void loadAll(true)}>{t("settings-quickstart.refresh")}</Button>}
    >
      <div className="divide-y divide-line" data-quickstart-section="active" data-quickstart-manager={targetManager}>
        {view.onboarding.status === "ready" && (
          <OnboardingBlock state={view.onboarding.data} view={view} onStart={() => void runOnboardingMutation("start", "start")} onComplete={(id) => void runOnboardingMutation(`complete:${id}`, "complete", id)} onSkip={(id) => void runOnboardingMutation(`skip:${id}`, "skip", id)} />
        )}
        {(view.matrix.status === "ready" || view.matrix.status === "error") && (
          <CapabilityMatrixBlock slice={view.matrix} onRetry={() => void loadAll(true)} onAction={handleCapabilityAction} />
        )}
        {(view.presets.status === "ready" || view.presets.status === "error") && (
          <PresetsBlock view={view} slice={view.presets} onRetry={() => void loadAll(true)} onSelect={(id) => void handleSelectPreset(id)} onClosePreview={closePreview} onApply={(id) => void handleApplyPreset({ preset: id }, false)} onUndo={(req) => void handleApplyPreset(req, true)} />
        )}
        {anyForbidden && <SettingsHint>{t("settings-quickstart.read_only_notice")}</SettingsHint>}
      </div>
    </Group>
  );
}

function RetryRow({ text, onRetry, alert, testAttr }: { text: string; onRetry: () => void; alert?: boolean; testAttr: string }) {
  return (
    <div className={cx("flex flex-wrap items-center justify-between gap-2", !alert && "rounded-control bg-inset px-3 py-2.5")} {...{ [testAttr]: "" }}>
      <p role={alert ? "alert" : undefined} className={cx("min-w-0 flex-1 text-submeta", alert ? "text-red" : "text-ink-2")}>{text}</p>
      <Button size="sm" tone="secondary" icon="retry" onClick={onRetry}>{t("settings-quickstart.retry")}</Button>
    </div>
  );
}

function OnboardingBlock({ state, view, onStart, onComplete, onSkip }: {
  state: OnboardingState; view: SetupViewState; onStart: () => void; onComplete: (id: OnboardingStepId) => void; onSkip: (id: OnboardingStepId) => void;
}) {
  const doneCount = state.steps.filter((s) => s.status !== "pending").length;
  const badge: { label: string; tone?: PillTone } = state.status === "complete"
    ? { label: t("settings-quickstart.onboarding_status_complete"), tone: "green" }
    : state.status === "in_progress"
      ? { label: t("settings-quickstart.onboarding_status_in_progress", { done: doneCount, total: state.steps.length }), tone: "accent" }
      : { label: t("settings-quickstart.onboarding_status_not_started") };

  return (
    <div className="space-y-3 px-4 py-3.5" data-quickstart-onboarding={state.status}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-meta font-semibold text-ink">{t("settings-quickstart.onboarding_title")}</span>
            <Pill tone={badge.tone} data-onboarding-status={state.status}>{badge.label}</Pill>
          </div>
          <p className="mt-0.5 text-submeta leading-snug text-ink-3">
            {state.status === "complete" ? t("settings-quickstart.onboarding_complete_note") : view.resumed ? t("settings-quickstart.onboarding_resumed_note") : t("settings-quickstart.onboarding_hint")}
          </p>
        </div>
        {state.status === "not_started" && !view.onboardingReadOnly && (
          <Button size="sm" tone="primary" busy={view.onboardingBusy === "start"} disabled={view.onboardingBusy !== null} testId="onboarding-start" onClick={onStart}>{t("settings-quickstart.onboarding_start")}</Button>
        )}
      </div>
      {view.onboardingNotice && <p role="status" className="text-submeta text-accent-ink" data-onboarding-notice="">{view.onboardingNotice}</p>}
      {view.onboardingError && <p role="alert" className="text-submeta text-red" data-onboarding-error="">{view.onboardingError}</p>}
      <ol className="space-y-1.5" aria-label={t("settings-quickstart.onboarding_title")}>
        {state.steps.map((step, index) => {
          const done = step.status === "completed";
          const skipped = step.status === "skipped";
          const isNext = state.status === "in_progress" && state.next_step_id === step.id;
          return (
            <li key={step.id} data-onboarding-step={step.id} data-step-status={step.status} aria-current={isNext ? "step" : undefined} className={cx("flex flex-col gap-2 rounded-control bg-inset px-3 py-2 sm:flex-row sm:items-center sm:justify-between", isNext && "ring-1 ring-accent")}>
              <div className="flex min-w-0 flex-1 items-start gap-2.5">
                <span aria-hidden="true" className={cx("mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full text-submeta font-medium tabular-nums", done ? "bg-green-tint text-green" : isNext ? "bg-accent-tint text-accent-ink" : "bg-field text-ink-3")}>
                  {done ? <Icon name="check" size={11} /> : skipped ? <Icon name="arrow-right" size={11} /> : index + 1}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className={cx("text-meta font-medium", done || skipped ? "text-ink-2" : "text-ink")}>{t(`settings-quickstart.onboarding_step_${step.id}_title`)}</span>
                    {isNext && <Pill tone="accent">{t("settings-quickstart.onboarding_step_next")}</Pill>}
                  </div>
                  <p className="text-submeta leading-snug text-ink-3">{t(`settings-quickstart.onboarding_step_${step.id}_hint`)}</p>
                </div>
              </div>
              <div className="flex shrink-0 flex-wrap items-center gap-1.5 pl-7 sm:pl-0">
                {done && <Pill tone="green">{t("settings-quickstart.onboarding_step_completed")}</Pill>}
                {skipped && <Pill>{t("settings-quickstart.onboarding_step_skipped")}</Pill>}
                {isNext && !view.onboardingReadOnly && (
                  <>
                    <Button size="sm" tone="quiet" busy={view.onboardingBusy === `skip:${step.id}`} disabled={view.onboardingBusy !== null} testId={`onboarding-skip-${step.id}`} onClick={() => onSkip(step.id)}>{t("settings-quickstart.onboarding_skip")}</Button>
                    <Button size="sm" tone="primary" busy={view.onboardingBusy === `complete:${step.id}`} disabled={view.onboardingBusy !== null} testId={`onboarding-complete-${step.id}`} onClick={() => onComplete(step.id)}>{t("settings-quickstart.onboarding_mark_done")}</Button>
                  </>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

function CapabilityMatrixBlock({ slice, onRetry, onAction }: {
  slice: Extract<Slice<CapabilityMatrix>, { status: "ready" | "error" }>; onRetry: () => void; onAction: (action: CapabilityMatrixAction) => void;
}) {
  const overall = slice.status === "ready" ? slice.data.state : "unknown";
  return (
    <div className="space-y-3 px-4 py-3.5" data-quickstart-matrix={overall}>
      <div>
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-meta font-semibold text-ink">{t("settings-quickstart.matrix_title")}</span>
          <Pill tone={slice.status === "ready" ? MATRIX_TONE[slice.data.state] : undefined} data-matrix-overall={overall}>
            {slice.status === "ready" ? t(`settings-quickstart.matrix_state_${slice.data.state}`) : t("settings-quickstart.matrix_state_unknown")}
          </Pill>
        </div>
        <p className="mt-0.5 text-submeta leading-snug text-ink-3">{t("settings-quickstart.matrix_hint")}</p>
      </div>
      {slice.status === "error" ? (
        <RetryRow text={t("settings-quickstart.matrix_error")} onRetry={onRetry} testAttr="data-matrix-error" />
      ) : (
        <div className="space-y-1.5" role="list" aria-label={t("settings-quickstart.matrix_title")}>
          {slice.data.capabilities.map((entry) => (
            <div key={entry.id} role="listitem" data-capability-row={entry.id} data-capability-state={entry.state} className="flex flex-col gap-2 rounded-control bg-inset px-3 py-2 sm:flex-row sm:items-center sm:justify-between">
              <div className="flex min-w-0 flex-1 items-start gap-2.5">
                <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-control bg-surface text-ink-2 shadow-hairline"><Icon name={CAP_ICON[entry.id]} size={13} /></span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-meta font-medium text-ink">{t(`settings-quickstart.cap_${entry.id}`)}</span>
                    <Pill tone={MATRIX_TONE[entry.state]}>{t(`settings-quickstart.matrix_row_${entry.state}`)}</Pill>
                    {entry.queued && <Pill tone="orange" data-capability-queued="true">{t("settings-quickstart.matrix_queued")}</Pill>}
                  </div>
                  <p className="mt-0.5 text-submeta leading-snug text-ink-3">{entry.state === "ok" || !entry.code ? t("settings-quickstart.cap_ready") : t(`settings-quickstart.reason_${entry.code}`)}</p>
                </div>
              </div>
              {entry.state !== "ok" && entry.next && (
                <div className="flex shrink-0 pl-8 sm:pl-0">
                  <Button size="sm" tone="quiet" testId={`capability-action-${entry.id}`} onClick={() => onAction(entry.next!)}>
                    <span>{t(`settings-quickstart.action_${entry.next}`)}</span>
                    <Icon name="chevronRight" size={12} />
                  </Button>
                </div>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function PresetsBlock({ view, slice, onRetry, onSelect, onClosePreview, onApply, onUndo }: {
  view: SetupViewState; slice: Extract<Slice<OnboardPreset[]>, { status: "ready" | "error" }>;
  onRetry: () => void; onSelect: (id: OnboardPresetId) => void; onClosePreview: () => void;
  onApply: (id: OnboardPresetId) => void; onUndo: (req: OnboardPresetRequest) => void;
}) {
  return (
    <div className="space-y-3 px-4 py-3.5" data-quickstart-presets="">
      <div>
        <div className="text-meta font-semibold text-ink">{t("settings-quickstart.presets_title")}</div>
        <p className="mt-0.5 text-submeta leading-snug text-ink-3">{t("settings-quickstart.presets_hint")}</p>
      </div>
      {slice.status === "error" ? (
        <RetryRow text={t("settings-quickstart.presets_error")} onRetry={onRetry} testAttr="data-presets-error" />
      ) : (
        <>
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2" data-preset-grid="">
            {slice.data.map((preset) => {
              const selected = view.selectedPreset === preset.id;
              return (
                <button key={preset.id} type="button" aria-pressed={selected} disabled={view.applying} data-preset-card={preset.id} onClick={() => onSelect(preset.id)} className={cx("flex min-w-0 items-start gap-2.5 rounded-control px-3 py-2.5 text-left transition-colors hover:bg-hover disabled:opacity-50", selected ? "bg-accent-tint/40 ring-1 ring-accent" : "bg-inset shadow-hairline")}>
                  <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-control bg-surface text-ink-2 shadow-hairline"><Icon name={PRESET_ICON[preset.id]} size={13} /></span>
                  <span className="min-w-0 flex-1">
                    <span className="block text-meta font-medium text-ink">{t(`settings-quickstart.preset_${preset.id}_title`)}</span>
                    <span className="mt-0.5 block text-submeta leading-snug text-ink-3">{t(`settings-quickstart.preset_${preset.id}_hint`)}</span>
                  </span>
                </button>
              );
            })}
          </div>
          {view.applied && (
            <div role="status" data-preset-applied={view.applied.presetId} className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-green-tint px-3 py-2 text-submeta text-green">
              <span className="flex min-w-0 flex-1 items-center gap-1.5">
                <Icon name="check" size={13} className="shrink-0" />
                <span className="min-w-0 break-words">{view.applied.applied ? t("settings-quickstart.apply_done", { preset: t(`settings-quickstart.preset_${view.applied.presetId}_title`) }) : t("settings-quickstart.apply_unchanged")}</span>
              </span>
              {view.applied.undoRequest && !view.applyReadOnly && (
                <Button size="sm" tone="secondary" icon="undo" busy={view.applying} testId="preset-undo" onClick={() => onUndo(view.applied!.undoRequest!)}>{t("settings-quickstart.apply_undo")}</Button>
              )}
            </div>
          )}
          {view.applied && view.applyError && (
            <p role="alert" className="text-submeta text-red" data-preset-apply-error="">{view.applyError}</p>
          )}
          {view.selectedPreset && (
            <div className="space-y-2.5 rounded-control bg-inset p-3 shadow-hairline" data-preset-preview={view.selectedPreset}>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <span className="text-meta font-semibold text-ink">{t("settings-quickstart.preview_title", { preset: t(`settings-quickstart.preset_${view.selectedPreset}_title`) })}</span>
                  {view.preview && !view.previewLoading && (
                    <Pill tone={view.preview.changes.length > 0 ? "accent" : "green"} data-preview-count={String(view.preview.changes.length)}>
                      {view.preview.changes.length > 0 ? t("settings-quickstart.preview_changes", { count: view.preview.changes.length }) : t("settings-quickstart.preview_no_changes")}
                    </Pill>
                  )}
                </div>
                <Button size="sm" tone="quiet" disabled={view.applying} onClick={onClosePreview}>{t("common.close")}</Button>
              </div>
              {view.previewLoading && <Loading label={t("settings-quickstart.preview_loading")} />}
              {view.previewError && <RetryRow text={view.previewError} onRetry={() => onSelect(view.selectedPreset!)} alert testAttr="data-preview-error" />}
              {view.preview && !view.previewLoading && (
                <>
                  {view.preview.changes.length === 0 ? (
                    <p className="text-submeta text-ink-2">{t("settings-quickstart.preview_already_matches")}</p>
                  ) : (
                    <ul className="space-y-1.5" data-preview-diff-list="">
                      {view.preview.changes.map((diff) => (
                        <li key={diff.key} data-preview-diff={diff.key} className="flex flex-col gap-1 rounded-control bg-surface px-2.5 py-2 text-submeta sm:flex-row sm:items-center sm:justify-between">
                          <span className="font-medium text-ink">{t(PRESET_KEY_LABEL[diff.key])}</span>
                          <span className="flex flex-wrap items-center gap-1.5 text-ink-2">
                            <span className="text-ink-3">{presetValueLabel(diff.key, diff.before)}</span>
                            <Icon name="arrow-right" size={11} className="shrink-0 text-ink-3" />
                            <span className="font-medium text-ink">{presetValueLabel(diff.key, diff.after)}</span>
                          </span>
                        </li>
                      ))}
                    </ul>
                  )}
                  {view.applyError && <p role="alert" className="text-submeta text-red" data-preset-apply-error="">{view.applyError}</p>}
                  {view.preview.changes.length > 0 && (
                    <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
                      {view.applyReadOnly ? (
                        <p className="min-w-0 flex-1 text-submeta text-ink-3" data-preset-apply-readonly="true">{t("settings-quickstart.apply_read_only")}</p>
                      ) : (
                        <>
                          <Button size="sm" tone="quiet" disabled={view.applying} onClick={onClosePreview}>{t("common.cancel")}</Button>
                          <Button size="sm" tone="primary" busy={view.applying} testId="preset-apply-confirm" onClick={() => onApply(view.selectedPreset!)}>{t("settings-quickstart.apply_confirm")}</Button>
                        </>
                      )}
                    </div>
                  )}
                </>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
}
