import { useCallback, useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, ApiError, credentialOwner, errorText, getToken, isAbort } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import {
  countEnabledMemoryQualityControls,
  DEFAULT_MEMORY_QUALITY_SETTINGS,
  formatMemoryBytes,
  formatMemoryRate,
  isMemoryQualityReportResponse,
  isMemoryQualitySettings,
  MEMORY_QUALITY_REPORT_PATH,
  MEMORY_QUALITY_SETTINGS_PATH,
  PRIMARY_MEMORY_QUALITY_KEYS,
  sameMemoryQualitySettings,
  SECONDARY_MEMORY_QUALITY_KEYS,
  type MemoryQualityReport,
  type MemoryQualitySettingKey,
  type MemoryQualitySettings,
} from "../../lib/memory-quality";
import { Button, cx, Loading, toast } from "../../ui/atoms";
import { CompactRowHints, Disclosure, Group, Pill, Row, RowFailed, SettingsHint, Switch } from "./SettingsParts";

type LoadStatus = "loading" | "unsupported" | "forbidden" | "error" | "ready";

type ReportState =
  | { kind: "idle" }
  | { kind: "loading" }
  | { kind: "unsupported" }
  | { kind: "forbidden" }
  | { kind: "error" }
  | { kind: "disabled" }
  | { kind: "ready"; report: MemoryQualityReport };

function word(key: string) {
  return t(`settings-memory-quality.${key}`);
}

export interface MemoryQualityControlsProps {
  manager: string;
  owner: string;
  readOnly: boolean;
  onSettingsChanged?: (settings: MemoryQualitySettings) => void;
}

export function MemoryQualityControls({
  manager,
  owner,
  readOnly,
  onSettingsChanged,
}: MemoryQualityControlsProps) {
  const [status, setStatus] = useState<LoadStatus>("loading");
  const [settings, setSettings] = useState<MemoryQualitySettings | null>(null);
  const [writeForbidden, setWriteForbidden] = useState(false);
  const [saving, setSaving] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const [reportState, setReportState] = useState<ReportState>({ kind: "idle" });

  const mountedRef = useRef(true);
  const generationRef = useRef(0);
  const readAbortRef = useRef<AbortController | null>(null);
  const writeAbortRef = useRef<AbortController | null>(null);
  const reportAbortRef = useRef<AbortController | null>(null);
  const savingRef = useRef(false);
  const onSettingsChangedRef = useRef(onSettingsChanged);
  onSettingsChangedRef.current = onSettingsChanged;

  const makeScope = useCallback(
    (signal: AbortSignal, generation: number) => {
      const token = getToken();
      return {
        headers: { [MANAGER_HEADER]: manager },
        signal,
        token,
        tokenOwner: owner,
        isAuthContextCurrent: () =>
          !signal.aborted &&
          mountedRef.current &&
          generationRef.current === generation &&
          owner === credentialOwner() &&
          token === getToken(),
      };
    },
    [manager, owner],
  );

  const abortReport = useCallback(() => {
    reportAbortRef.current?.abort();
    reportAbortRef.current = null;
  }, []);

  const loadReport = useCallback(async () => {
    abortReport();
    const generation = generationRef.current;
    const controller = new AbortController();
    const request = makeScope(controller.signal, generation);
    if (!request.isAuthContextCurrent()) return;
    reportAbortRef.current = controller;
    setReportState({ kind: "loading" });
    try {
      const next = await api<unknown>(MEMORY_QUALITY_REPORT_PATH, request);
      if (!request.isAuthContextCurrent()) return;
      if (!isMemoryQualityReportResponse(next)) {
        setReportState({ kind: "unsupported" });
        return;
      }
      if (!next.enabled || !next.report) {
        setReportState({ kind: "disabled" });
        return;
      }
      setReportState({ kind: "ready", report: next.report });
    } catch (cause) {
      if (!request.isAuthContextCurrent() || isAbort(cause)) return;
      if (cause instanceof ApiError && cause.status === 404) {
        setReportState({ kind: "unsupported" });
      } else if (cause instanceof ApiError && cause.status === 403) {
        setReportState({ kind: "forbidden" });
      } else {
        setReportState({ kind: "error" });
      }
    } finally {
      if (reportAbortRef.current === controller) reportAbortRef.current = null;
    }
  }, [abortReport, makeScope]);

  const loadSettings = useCallback(async () => {
    readAbortRef.current?.abort();
    const generation = generationRef.current;
    const controller = new AbortController();
    const request = makeScope(controller.signal, generation);
    if (!request.isAuthContextCurrent()) return;
    readAbortRef.current = controller;
    setStatus((prev) => (prev === "ready" ? prev : "loading"));
    try {
      const next = await api<unknown>(MEMORY_QUALITY_SETTINGS_PATH, request);
      if (!request.isAuthContextCurrent()) return;
      if (!isMemoryQualitySettings(next)) {
        setSettings(null);
        setStatus("unsupported");
        return;
      }
      setSettings(next);
      setWriteForbidden(false);
      setStatus("ready");
    } catch (cause) {
      if (!request.isAuthContextCurrent() || isAbort(cause)) return;
      if (cause instanceof ApiError && cause.status === 404) {
        setSettings(null);
        setStatus("unsupported");
      } else if (cause instanceof ApiError && cause.status === 403) {
        setSettings(null);
        setWriteForbidden(true);
        setStatus("forbidden");
      } else {
        setStatus("error");
      }
    } finally {
      if (readAbortRef.current === controller) readAbortRef.current = null;
    }
  }, [makeScope]);

  useEffect(() => {
    mountedRef.current = true;
    generationRef.current += 1;
    readAbortRef.current?.abort();
    writeAbortRef.current?.abort();
    abortReport();
    savingRef.current = false;
    setSettings(null);
    setWriteForbidden(false);
    setSaving(false);
    setMoreOpen(false);
    setReportState({ kind: "idle" });
    setStatus("loading");
    void loadSettings();
    return () => {
      mountedRef.current = false;
      generationRef.current += 1;
      savingRef.current = false;
      readAbortRef.current?.abort();
      writeAbortRef.current?.abort();
      abortReport();
    };
  }, [manager, owner, loadSettings, abortReport]);

  const reportEnabled = status === "ready" && settings?.quality_report === true;

  useEffect(() => {
    if (!reportEnabled) {
      abortReport();
      setReportState({ kind: "idle" });
      return;
    }
    if (savingRef.current) return;
    void loadReport();
  }, [reportEnabled, loadReport, abortReport]);

  const updateSettings = async (next: MemoryQualitySettings) => {
    if (!settings || savingRef.current || readOnly || writeForbidden) return;
    const previous = settings;
    const generation = generationRef.current;
    const controller = new AbortController();
    const request = makeScope(controller.signal, generation);
    if (!request.isAuthContextCurrent()) return;

    savingRef.current = true;
    writeAbortRef.current = controller;
    setSaving(true);
    setSettings(next);
    try {
      const saved = await api<unknown>(MEMORY_QUALITY_SETTINGS_PATH, {
        ...request,
        method: "PUT",
        json: next,
      });
      if (!request.isAuthContextCurrent()) return;
      if (!isMemoryQualitySettings(saved) || !sameMemoryQualitySettings(saved, next)) {
        throw new Error(word("unconfirmed"));
      }
      setSettings(saved);
      onSettingsChangedRef.current?.(saved);
      if (saved.quality_report && !previous.quality_report) void loadReport();
    } catch (cause) {
      if (!request.isAuthContextCurrent() || isAbort(cause)) return;
      setSettings(previous);
      if (cause instanceof ApiError && cause.status === 403) {
        setWriteForbidden(true);
        toast(word("read_only_notice"), "error");
      } else {
        toast(t("settings-memory-quality.save_failed", { error: errorText(cause) }), "error");
      }
    } finally {
      if (writeAbortRef.current === controller) writeAbortRef.current = null;
      if (generationRef.current === generation) {
        savingRef.current = false;
        if (mountedRef.current) setSaving(false);
      }
    }
  };

  if (status === "loading" || status === "unsupported") return null;

  if (status === "forbidden") {
    return (
      <Group
        anchor="memory-quality"
        title={word("title")}
        right={<Pill>{word("badge_read_only")}</Pill>}
      >
        <div data-testid="memory-quality-readonly" role="status">
          <SettingsHint>{word("read_only_unavailable")}</SettingsHint>
        </div>
      </Group>
    );
  }

  if (status === "error" || !settings) {
    return (
      <Group anchor="memory-quality" title={word("title")}>
        <RowFailed
          text={word("load_failed")}
          retry={word("retry")}
          onRetry={() => void loadSettings()}
        />
      </Group>
    );
  }

  const effectiveReadOnly = readOnly || writeForbidden;
  const enabledCount = countEnabledMemoryQualityControls(settings);
  const secondaryEnabledCount = countEnabledMemoryQualityControls(settings, SECONDARY_MEMORY_QUALITY_KEYS);

  const renderSwitchRow = (key: MemoryQualitySettingKey) => {
    const label = t(`settings-memory-quality.${key}`);
    const hint = t(`settings-memory-quality.${key}_hint`);
    return (
      <Row
        key={key}
        anchor={`memory-quality-${key.replaceAll("_", "-")}`}
        label={label}
        hint={hint}
        wrapHint
        wrapLabel
      >
        <Switch
          on={settings[key]}
          disabled={saving || effectiveReadOnly}
          onChange={(on) => void updateSettings({ ...settings, [key]: on })}
          label={label}
        />
      </Row>
    );
  };

  return (
    <CompactRowHints.Provider value={false}>
      <Group
        anchor="memory-quality"
        title={word("title")}
        right={
          effectiveReadOnly ? (
            <Pill>{word("badge_read_only")}</Pill>
          ) : (
            <Pill tone={enabledCount > 0 ? "accent" : undefined}>
              {enabledCount > 0
                ? t("settings-memory-quality.badge_enabled", { count: enabledCount })
                : word("badge_default")}
            </Pill>
          )
        }
      >
        {effectiveReadOnly ? (
          <div data-testid="memory-quality-readonly-notice" role="status">
            <SettingsHint caution>{word("read_only_notice")}</SettingsHint>
          </div>
        ) : (
          <SettingsHint>{word("intro")}</SettingsHint>
        )}

        {PRIMARY_MEMORY_QUALITY_KEYS.map(renderSwitchRow)}

        <div className="px-4 py-2.5">
          <Disclosure
            title={word("more_options")}
            badge={
              secondaryEnabledCount > 0
                ? t("settings-memory-quality.badge_enabled", { count: secondaryEnabledCount })
                : undefined
            }
            open={moreOpen}
            onToggle={() => setMoreOpen((open) => !open)}
          >
            <div className="divide-y divide-line">
              {SECONDARY_MEMORY_QUALITY_KEYS.map(renderSwitchRow)}
            </div>
          </Disclosure>
        </div>

        {settings.quality_report && reportState.kind !== "unsupported" && (
          <MemoryQualityReportPanel
            state={reportState}
            recordingEnabled={settings.task_outcome_evidence}
            onRefresh={() => void loadReport()}
          />
        )}

        {enabledCount > 0 && !effectiveReadOnly && (
          <div className="flex flex-wrap items-center justify-end gap-2 px-4 py-2.5">
            <Button
              tone="quiet"
              size="sm"
              disabled={saving}
              onClick={() => void updateSettings({ ...DEFAULT_MEMORY_QUALITY_SETTINGS })}
            >
              {word("restore_defaults")}
            </Button>
          </div>
        )}
      </Group>
    </CompactRowHints.Provider>
  );
}

function MemoryQualityReportPanel({
  state,
  recordingEnabled,
  onRefresh,
}: {
  state: ReportState;
  recordingEnabled: boolean;
  onRefresh: () => void;
}) {
  const busy = state.kind === "loading";
  return (
    <div data-testid="memory-quality-report" className="space-y-2.5 px-4 py-3">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-meta font-medium text-ink">{word("report_title")}</h3>
        <Button
          tone="quiet"
          size="sm"
          icon="retry"
          busy={busy}
          disabled={busy}
          onClick={onRefresh}
        >
          {word("report_refresh")}
        </Button>
      </div>

      {(state.kind === "idle" || state.kind === "loading") && <Loading />}

      {state.kind === "forbidden" && (
        <p role="status" className="text-meta text-ink-3">
          {word("report_read_only")}
        </p>
      )}

      {state.kind === "error" && (
        <div className="-mx-4">
          <RowFailed
            text={word("report_load_failed")}
            retry={word("retry")}
            onRetry={onRefresh}
          />
        </div>
      )}

      {state.kind === "disabled" && (
        <p className="text-meta text-ink-3">{word("report_disabled")}</p>
      )}

      {state.kind === "ready" && (
        <MemoryQualityReportMetrics report={state.report} recordingEnabled={recordingEnabled} />
      )}

      <p className="text-submeta leading-snug text-ink-3">{word("report_privacy_note")}</p>
    </div>
  );
}

function MemoryQualityReportMetrics({
  report,
  recordingEnabled,
}: {
  report: MemoryQualityReport;
  recordingEnabled: boolean;
}) {
  if (report.total_injections === 0 && report.outcome_tasks === 0) {
    return (
      <p className="text-meta text-ink-3">
        {word(recordingEnabled ? "report_empty" : "report_empty_recording_off")}
      </p>
    );
  }
  const issues = report.wrong + report.contradictory;
  const hasLabeledRecalls = report.labeled_injections > 0;
  const metrics = [
    {
      label: word("metric_useful_rate"),
      value: hasLabeledRecalls ? formatMemoryRate(report.hit_rate) : "—",
      tone: "normal" as const,
    },
    {
      label: word("metric_unused_rate"),
      value: hasLabeledRecalls ? formatMemoryRate(report.unused_rate) : "—",
      tone: "normal" as const,
    },
    {
      label: word("metric_pollution_rate"),
      value: hasLabeledRecalls ? formatMemoryRate(report.pollution_rate) : "—",
      tone: hasLabeledRecalls && report.pollution_rate > 0 ? ("danger" as const) : ("normal" as const),
    },
    {
      label: word("metric_outcome_rate"),
      value: report.outcome_tasks > 0 ? formatMemoryRate(report.outcome_proxy) : "—",
      tone: "normal" as const,
    },
  ];
  return (
    <div className="space-y-2">
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {metrics.map((metric) => (
          <div key={metric.label} className="min-w-0 rounded-control bg-field px-2.5 py-2">
            <div className="text-submeta leading-snug text-ink-3">{metric.label}</div>
            <div
              className={cx(
                "mt-0.5 text-body font-medium tabular-nums",
                metric.tone === "danger" ? "text-red" : "text-ink",
              )}
            >
              {metric.value}
            </div>
          </div>
        ))}
      </div>
      <div className="space-y-1 text-submeta leading-snug text-ink-3 tabular-nums">
        <p>
          {t("settings-memory-quality.metric_recalled_detail", {
            useful: report.useful,
            unused: report.unused,
            issues,
            total: report.total_injections,
            coverage: formatMemoryRate(report.label_coverage),
          })}
        </p>
        <p>
          {t("settings-memory-quality.metric_outcome_detail", {
            successful: report.outcome_successful,
            total: report.outcome_tasks,
            size: report.useful > 0 ? formatMemoryBytes(report.bytes_per_useful) : "—",
          })}
        </p>
      </div>
    </div>
  );
}
