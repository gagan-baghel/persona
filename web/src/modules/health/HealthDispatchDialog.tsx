// Space-level default model configuration for the built-in Health space (PUT /api/v1/assistant/tracks/health).
// Loaded lazily from HealthHome only when track.dispatch_editable === true so older hubs incur zero extra cost
// and never send 403-triggering writes.
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import { runsAssistant, type AssistantLauncher } from "../../lib/assistant-chat";
import { canonicalLauncher } from "../../lib/assistant-models";
import {
  LAUNCHER_DEFAULT_MODEL_ID,
  launcherModels,
  machineLaunchers,
  modelName,
  type LauncherDefault,
  type LauncherModels,
} from "../../lib/launcher-models";
import { defaultKnown, defaultManager } from "../../lib/manager-choice";
import { providerTitle } from "../../lib/provider-names";
import { effortTitle } from "../../lib/session-actions";
import { currentModelRow, defaultRunsName, modelLabel } from "../../lib/session-models";
import {
  changeTrack,
  hasTrackDispatch,
  HEALTH_TRACK,
  isExternalLauncher,
  listTracks,
  noteTrack,
  type Track,
  type TrackDispatchDefaults,
} from "../../lib/tracks";
import { Button, Dialog, Loading, toast } from "../../ui/atoms";

interface DraftDispatch {
  launcher: string;
  runtime: string;
  channel: string;
  model: string;
  effort: string;
}

function toDraft(dispatch?: TrackDispatchDefaults | null): DraftDispatch {
  return {
    launcher: dispatch?.launcher?.trim() ?? "",
    runtime: dispatch?.runtime?.trim() ?? "",
    channel: dispatch?.channel?.trim() ?? "",
    model: dispatch?.model?.trim() ?? "",
    effort: dispatch?.effort?.trim() ?? "",
  };
}

/** Builds the strict conversation-execution dispatch subset accepted by PUT /api/v1/assistant/tracks/health. */
export function buildHealthDispatchPayload(draft: DraftDispatch): TrackDispatchDefaults | null {
  const launcher = draft.launcher.trim();
  const runtime = launcher ? "" : draft.runtime.trim();
  const channel = launcher ? "" : draft.channel.trim();
  const model = draft.model.trim();
  const effort = draft.effort.trim();
  const out: TrackDispatchDefaults = {};
  if (launcher) out.launcher = launcher;
  if (runtime) out.runtime = runtime;
  if (channel) out.channel = channel;
  if (model) out.model = model;
  if (effort) out.effort = effort;
  return Object.keys(out).length ? out : null;
}

function describeDispatch(
  dispatch: TrackDispatchDefaults | null | undefined,
  launchers: readonly AssistantLauncher[],
): string {
  if (!dispatch) return "";
  const launcherName = dispatch.launcher?.trim() || "";
  const matched = launcherName
    ? launchers.find((l) => l.name === launcherName || canonicalLauncher(l.name) === canonicalLauncher(launcherName))
    : undefined;
  const source = matched
    ? providerTitle(matched)
    : launcherName
      ? providerTitle({ name: canonicalLauncher(launcherName) })
      : [dispatch.channel?.trim(), dispatch.runtime?.trim()].filter(Boolean).join(" · ");
  const model = dispatch.model?.trim() ? modelLabel(dispatch.model.trim()) : "";
  const effort = dispatch.effort?.trim() ? effortTitle(dispatch.effort.trim()) : "";
  return [source, model, effort].filter(Boolean).join(" · ");
}

function describeGlobalDefault(def: LauncherDefault | null | undefined, launchers: readonly AssistantLauncher[]): string {
  if (!def) return "";
  const provider = def.provider?.trim() || "";
  const matched = provider
    ? launchers.find((l) => l.name === provider || canonicalLauncher(l.name) === canonicalLauncher(provider))
    : undefined;
  const source = matched ? providerTitle(matched) : provider ? providerTitle({ name: canonicalLauncher(provider) }) : "";
  const model = def.model?.trim() ? modelLabel(def.model.trim()) : "";
  const effort = def.effort?.trim() ? effortTitle(def.effort.trim()) : "";
  return [source, model, effort].filter(Boolean).join(" · ");
}

export function HealthDispatchDialog({
  open,
  track,
  mid,
  onTrackChange,
  onClose,
}: {
  open: boolean;
  track: Track;
  mid?: string;
  onTrackChange?: (track: Track) => void;
  onClose: () => void;
}) {
  const providerFieldId = useId();
  const modelFieldId = useId();
  const effortFieldId = useId();

  const [savedDispatch, setSavedDispatch] = useState<TrackDispatchDefaults | null>(() => track.config?.dispatch ?? null);
  const [draft, setDraft] = useState<DraftDispatch>(() => toDraft(track.config?.dispatch));
  const [launchers, setLaunchers] = useState<AssistantLauncher[]>([]);
  const [globalDef, setGlobalDef] = useState<LauncherDefault | null>(null);
  const [loadingLaunchers, setLoadingLaunchers] = useState(false);
  const [catalogError, setCatalogError] = useState("");
  const [modelsState, setModelsState] = useState<{ launcher: string; list: LauncherModels | null; loading: boolean; error: string }>({
    launcher: "",
    list: null,
    loading: false,
    error: "",
  });
  const [busy, setBusy] = useState<"save" | "reset" | null>(null);
  const [note, setNote] = useState<{ tone: "stale" | "failed"; text: string } | null>(null);

  const baseRevision = useRef(track.revision);
  const mounted = useRef(true);
  const launcherSeq = useRef(0);
  const modelSeq = useRef(0);
  const submitSeq = useRef(0);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      launcherSeq.current++;
      modelSeq.current++;
      submitSeq.current++;
    };
  }, []);

  // Re-initialize from the latest track whenever the dialog opens fresh.
  useEffect(() => {
    if (!open) {
      launcherSeq.current++;
      modelSeq.current++;
      submitSeq.current++;
      setBusy(null);
      return;
    }
    baseRevision.current = track.revision;
    const current = track.config?.dispatch ?? null;
    setSavedDispatch(current);
    setDraft(toDraft(current));
    setNote(null);
    setCatalogError("");
    // eslint-disable-next-line react-hooks/exhaustive-deps -- capture the track revision & dispatch at dialog open
  }, [open]);

  // Load allowed assistant launchers on the default manager's machine.
  useEffect(() => {
    if (!open || !mid) {
      setLaunchers([]);
      setGlobalDef(null);
      setLoadingLaunchers(false);
      return;
    }
    const seq = ++launcherSeq.current;
    setLoadingLaunchers(true);
    setCatalogError("");
    const manager = defaultKnown() ? defaultManager() : undefined;
    void machineLaunchers(mid, { purpose: "assistant", manager })
      .then((res) => {
        if (!mounted.current || seq !== launcherSeq.current) return;
        const allowed = (res.launchers ?? []).filter(
          (l) => runsAssistant(l) && !isExternalLauncher(l.name, l.source),
        );
        setLaunchers(allowed);
        setGlobalDef(res.default ?? null);
        // When following global default, preselect a valid launcher in the form for convenience without saving it yet.
        setDraft((prev) => {
          if (prev.launcher || prev.runtime || prev.channel) return prev;
          const defProvider = res.default?.provider?.trim() || "";
          const defMatch = allowed.find(
            (l) => l.name === defProvider || canonicalLauncher(l.name) === canonicalLauncher(defProvider),
          );
          const pick = defMatch?.name ?? allowed[0]?.name ?? "";
          return pick ? { ...prev, launcher: pick } : prev;
        });
      })
      .catch((e) => {
        if (!mounted.current || seq !== launcherSeq.current) return;
        setCatalogError(errorText(e));
      })
      .finally(() => {
        if (!mounted.current || seq !== launcherSeq.current) return;
        setLoadingLaunchers(false);
      });
  }, [open, mid]);

  // Load models for the selected launcher.
  const activeLauncher = draft.launcher.trim();
  useEffect(() => {
    if (!open || !mid || !activeLauncher || isExternalLauncher(activeLauncher)) {
      setModelsState({ launcher: activeLauncher, list: null, loading: false, error: "" });
      return;
    }
    const seq = ++modelSeq.current;
    setModelsState((prev) => ({
      launcher: activeLauncher,
      list: prev.launcher === activeLauncher ? prev.list : null,
      loading: true,
      error: "",
    }));
    const manager = defaultKnown() ? defaultManager() : undefined;
    void launcherModels(mid, activeLauncher, { purpose: "assistant", manager })
      .then((list) => {
        if (!mounted.current || seq !== modelSeq.current) return;
        setModelsState({ launcher: activeLauncher, list, loading: false, error: "" });
      })
      .catch((e) => {
        if (!mounted.current || seq !== modelSeq.current) return;
        setModelsState({ launcher: activeLauncher, list: null, loading: false, error: errorText(e) });
      });
  }, [open, mid, activeLauncher]);

  const modelListForActive = modelsState.launcher === activeLauncher ? modelsState.list : null;
  const selectableModels = useMemo(
    () => (modelListForActive?.models ?? []).filter((m) => m.id !== LAUNCHER_DEFAULT_MODEL_ID),
    [modelListForActive],
  );
  const selectedModelRow = useMemo(() => {
    if (!modelListForActive) return undefined;
    return currentModelRow(modelListForActive.models, draft.model || undefined);
  }, [modelListForActive, draft.model]);

  const supportedEfforts = useMemo(() => selectedModelRow?.efforts ?? [], [selectedModelRow]);
  const defaultModelRuns = useMemo(() => {
    const matched = launchers.find((l) => l.name === activeLauncher);
    return defaultRunsName(modelListForActive, matched?.model);
  }, [launchers, activeLauncher, modelListForActive]);

  const hasSavedOverride = hasTrackDispatch(savedDispatch);
  const savedSummary = describeDispatch(savedDispatch, launchers);
  const globalSummary = describeGlobalDefault(globalDef, launchers);

  const handleLauncherChange = (nextLauncher: string) => {
    setNote(null);
    // Changing launcher clears model, effort and legacy route so stale values never leak across providers.
    setDraft({ launcher: nextLauncher, runtime: "", channel: "", model: "", effort: "" });
  };

  const handleModelChange = (nextModel: string) => {
    setNote(null);
    setDraft((prev) => {
      const nextRow = modelListForActive ? currentModelRow(modelListForActive.models, nextModel || undefined) : undefined;
      const nextEfforts = nextRow?.efforts ?? [];
      const keepEffort = prev.effort && (nextEfforts.length === 0 || nextEfforts.includes(prev.effort));
      return { ...prev, model: nextModel, effort: keepEffort ? prev.effort : "" };
    });
  };

  const handleEffortChange = (nextEffort: string) => {
    setNote(null);
    setDraft((prev) => ({ ...prev, effort: nextEffort }));
  };

  const handleConflictRefresh = async (seq: number) => {
    try {
      const freshList = await listTracks();
      if (!mounted.current || seq !== submitSeq.current) return;
      const fresh = freshList.find((x) => x.slug === HEALTH_TRACK);
      if (fresh) {
        noteTrack(fresh);
        onTrackChange?.(fresh);
        baseRevision.current = fresh.revision;
        const freshDispatch = fresh.config?.dispatch ?? null;
        setSavedDispatch(freshDispatch);
        setDraft(toDraft(freshDispatch));
      }
    } catch {
      // Even if refresh fails, keep the stale notice so the user knows to retry.
    }
    if (!mounted.current || seq !== submitSeq.current) return;
    setNote({ tone: "stale", text: t("health.dispatch_stale") });
  };

  const submit = async (mode: "save" | "reset") => {
    if (busy) return;
    const payload = mode === "reset" ? null : buildHealthDispatchPayload(draft);
    if (payload?.launcher && isExternalLauncher(payload.launcher)) {
      setNote({ tone: "failed", text: t("health.dispatch_external_disallowed") });
      return;
    }
    const seq = ++submitSeq.current;
    setBusy(mode);
    setNote(null);
    try {
      const updated = await changeTrack(HEALTH_TRACK, {
        revision: baseRevision.current,
        config_override: { dispatch: payload },
      });
      if (!mounted.current || seq !== submitSeq.current) return;
      noteTrack(updated);
      onTrackChange?.(updated);
      baseRevision.current = updated.revision;
      setSavedDispatch(updated.config?.dispatch ?? null);
      toast(t(mode === "reset" || payload === null ? "health.dispatch_reset_ok" : "health.dispatch_saved"), "ok");
      onClose();
    } catch (e) {
      if (!mounted.current || seq !== submitSeq.current) return;
      if (e instanceof ApiError && e.status === 409) {
        await handleConflictRefresh(seq);
      } else {
        setNote({ tone: "failed", text: t("health.dispatch_save_failed", { error: errorText(e) }) });
      }
    } finally {
      if (mounted.current && seq === submitSeq.current) setBusy(null);
    }
  };

  const launcherListed = Boolean(activeLauncher) && launchers.some((l) => l.name === activeLauncher);
  const modelListed = !draft.model || selectableModels.some((m) => m.id === draft.model);
  const effortListed = !draft.effort || supportedEfforts.includes(draft.effort);
  const showEffortField = supportedEfforts.length > 0 || Boolean(draft.effort);
  const canSave = !busy && Boolean(buildHealthDispatchPayload(draft));

  return (
    <Dialog
      open={open}
      onClose={() => { if (!busy) onClose(); }}
      title={t("health.dispatch_title")}
      footer={(
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div>
            {hasSavedOverride && (
              <Button
                tone="quiet"
                busy={busy === "reset"}
                disabled={busy !== null}
                onClick={() => void submit("reset")}
                testId="health-dispatch-reset"
              >
                {t("health.dispatch_reset")}
              </Button>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button tone="quiet" disabled={busy !== null} onClick={onClose}>
              {t("health.dispatch_cancel")}
            </Button>
            <Button
              tone="primary"
              busy={busy === "save"}
              disabled={!canSave}
              onClick={() => void submit("save")}
              testId="health-dispatch-save"
            >
              {t("health.dispatch_save")}
            </Button>
          </div>
        </div>
      )}
    >
      <p className="text-meta leading-relaxed text-ink-2">{t("health.dispatch_intro")}</p>

      <div className="mt-3 rounded-card bg-inset px-3.5 py-2.5" data-testid="health-dispatch-status">
        <p className="text-label font-medium text-ink-3">{t("health.dispatch_current_label")}</p>
        <p className="mt-0.5 text-meta font-medium text-ink">
          {hasSavedOverride
            ? (savedSummary || t("health.dispatch_custom_active"))
            : t("health.dispatch_following_global")}
        </p>
        {!hasSavedOverride && globalSummary && (
          <p className="mt-0.5 text-label text-ink-3">{globalSummary}</p>
        )}
      </div>

      {loadingLaunchers ? (
        <div className="flex justify-center py-6"><Loading /></div>
      ) : (
        <div className="mt-4 space-y-3">
          {catalogError && (
            <p role="alert" className="text-meta break-words text-red">
              {t("health.dispatch_load_failed", { error: catalogError })}
            </p>
          )}

          <div>
            <label htmlFor={providerFieldId} className="block text-label font-medium text-ink-2">
              {t("health.dispatch_provider_label")}
            </label>
            <select
              id={providerFieldId}
              data-testid="health-dispatch-provider"
              value={activeLauncher}
              disabled={busy !== null || (!launchers.length && !activeLauncher)}
              onChange={(e) => handleLauncherChange(e.target.value)}
              className="mt-1.5 w-full rounded-control border border-line bg-surface px-3 py-2 text-meta text-ink outline-none focus:border-line-strong disabled:opacity-60"
            >
              {!activeLauncher && (
                <option value="">{t("health.dispatch_provider_placeholder")}</option>
              )}
              {activeLauncher && !launcherListed && !isExternalLauncher(activeLauncher) && (
                <option value={activeLauncher}>
                  {providerTitle({ name: canonicalLauncher(activeLauncher) })}
                </option>
              )}
              {launchers.map((l) => (
                <option key={l.name} value={l.name}>
                  {providerTitle(l)}
                </option>
              ))}
            </select>
          </div>

          <div>
            <label htmlFor={modelFieldId} className="block text-label font-medium text-ink-2">
              {t("health.dispatch_model_label")}
            </label>
            <select
              id={modelFieldId}
              data-testid="health-dispatch-model"
              value={draft.model}
              disabled={busy !== null || !activeLauncher || Boolean(modelListForActive?.locked)}
              onChange={(e) => handleModelChange(e.target.value)}
              className="mt-1.5 w-full rounded-control border border-line bg-surface px-3 py-2 text-meta text-ink outline-none focus:border-line-strong disabled:opacity-60"
            >
              <option value="">
                {defaultModelRuns
                  ? t("health.dispatch_model_default_runs", { model: defaultModelRuns })
                  : t("health.dispatch_model_default")}
              </option>
              {draft.model && !modelListed && (
                <option value={draft.model}>{modelLabel(draft.model)}</option>
              )}
              {selectableModels.map((m) => (
                <option key={m.id} value={m.id}>
                  {modelName(m)}
                </option>
              ))}
            </select>
            {modelsState.loading && activeLauncher && (
              <p className="mt-1 text-label text-ink-3">{t("health.dispatch_models_loading")}</p>
            )}
            {modelListForActive?.locked && (
              <p className="mt-1 text-label text-ink-3">{modelListForActive.locked}</p>
            )}
            {modelsState.error && !modelsState.loading && (
              <p className="mt-1 text-label break-words text-ink-3">{modelsState.error}</p>
            )}
          </div>

          {showEffortField && (
            <div>
              <label htmlFor={effortFieldId} className="block text-label font-medium text-ink-2">
                {t("health.dispatch_effort_label")}
              </label>
              <select
                id={effortFieldId}
                data-testid="health-dispatch-effort"
                value={draft.effort}
                disabled={busy !== null || !activeLauncher}
                onChange={(e) => handleEffortChange(e.target.value)}
                className="mt-1.5 w-full rounded-control border border-line bg-surface px-3 py-2 text-meta text-ink outline-none focus:border-line-strong disabled:opacity-60"
              >
                <option value="">{t("health.dispatch_effort_default")}</option>
                {draft.effort && !effortListed && (
                  <option value={draft.effort}>{effortTitle(draft.effort)}</option>
                )}
                {supportedEfforts.map((effort) => (
                  <option key={effort} value={effort}>
                    {effortTitle(effort)}
                  </option>
                ))}
              </select>
            </div>
          )}
        </div>
      )}

      {note && (
        <p
          role={note.tone === "failed" ? "alert" : "status"}
          data-testid={`health-dispatch-note-${note.tone}`}
          className={
            note.tone === "failed"
              ? "mt-3 text-meta break-words text-red"
              : "mt-3 rounded-control bg-inset px-3 py-2 text-meta text-ink-2"
          }
        >
          {note.text}
        </p>
      )}
    </Dialog>
  );
}
