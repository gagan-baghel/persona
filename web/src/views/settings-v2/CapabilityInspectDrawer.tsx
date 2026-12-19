// On-demand read-only full content & byte-breakdown inspection drawer for Persona tools,
// Persona shared skills, and active CLI skills (#28749).
// Lives inside the lazy Settings v2 chunk and loads Markdown via MarkdownOnDemand so FIRST_SCREEN_BUDGET is untouched.
import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { errorText, isAbort } from "../../lib/api";
import { bytes } from "../../lib/format";
import { Button, Collapse, copyText, Dialog, Loading } from "../../ui/atoms";
import { ErrorNotice } from "../../ui/ErrorNotice";
import { Icon } from "../../ui/icons";
import { MarkdownOnDemand } from "../../ui/MarkdownOnDemand";
import { onSegmentKey, SegmentedTrack } from "../../ui/Segmented";
import { Pill } from "../settings/SettingsParts";
import { sceneLabel } from "./CapabilitiesBudgetBar";
import {
  computeToolByteBreakdown,
  inspectSkillCapability,
  inspectToolCapability,
  isInspectToolNotFoundError,
  isUnsupportedCapabilityInspectError,
  type CapabilityLoadingState,
  type CapabilityScene,
  type CapabilitySkillInspection,
  type CapabilityToolInspection,
  type SkillInspectSource,
  type SkillInspectStatus,
  type ToolByteBreakdownSegment,
} from "./capabilities-api";
import { defaultStateLabel } from "./PersonaToolsMcpSection";

export type CapabilityInspectTarget =
  | {
      kind: "tool";
      name: string;
      scene: CapabilityScene;
    }
  | {
      kind: "skill";
      name: string;
      scope: "shared";
      machineId?: string;
    }
  | {
      kind: "skill";
      name: string;
      scope: "cli";
      machineId: string;
      launcher: string;
      launcherLabel?: string;
    };

export interface CapabilityInspectDrawerProps {
  manager: string;
  target: CapabilityInspectTarget | null;
  onClose: () => void;
}

type SkillViewMode = "rendered" | "source";
const SKILL_VIEW_MODES: readonly SkillViewMode[] = ["rendered", "source"];

function toolSourceLabel(source: string): string {
  switch (source) {
    case "persona":
      return t("settings-v2.cap_source_persona");
    case "extension":
      return t("settings-v2.cap_source_extension");
    case "phone":
      return t("settings-v2.cap_source_phone");
    default:
      return source || t("settings-v2.cap_source_unknown");
  }
}

function skillSourceLabel(source?: SkillInspectSource): string | null {
  switch (source) {
    case "builtin":
      return t("settings-v2.cap_inspect_skill_source_builtin");
    case "extension":
      return t("settings-v2.cap_inspect_skill_source_extension");
    case "user":
      return t("settings-v2.cap_inspect_skill_source_user");
    case "cli":
      return t("settings-v2.cap_inspect_skill_source_cli");
    default:
      return null;
  }
}

function skillStatusFallback(status: SkillInspectStatus): string {
  switch (status) {
    case "offline":
      return t("settings-v2.cap_inspect_skill_status_offline");
    case "not_found":
      return t("settings-v2.cap_inspect_skill_status_not_found");
    case "unavailable":
    default:
      return t("settings-v2.cap_inspect_skill_status_unavailable");
  }
}

function skillStatusBadge(status: SkillInspectStatus): string {
  switch (status) {
    case "offline":
      return t("settings-v2.cap_inspect_status_offline");
    case "not_found":
      return t("settings-v2.cap_inspect_status_not_found");
    case "unavailable":
    default:
      return t("settings-v2.cap_inspect_status_unavailable");
  }
}

function stateShortLabel(state: CapabilityLoadingState): string {
  switch (state) {
    case "eager":
      return t("settings-v2.cap_state_eager");
    case "folded":
      return t("settings-v2.cap_state_folded");
    case "aggregate":
      return t("settings-v2.cap_state_aggregate");
    case "excluded":
    default:
      return t("settings-v2.cap_state_excluded");
  }
}

function breakdownLabel(key: ToolByteBreakdownSegment["key"]): string {
  switch (key) {
    case "description":
      return t("settings-v2.cap_inspect_seg_description");
    case "schema_description":
      return t("settings-v2.cap_inspect_seg_schema_description");
    case "schema_structure":
      return t("settings-v2.cap_inspect_seg_schema_structure");
    case "declaration_overhead":
      return t("settings-v2.cap_inspect_seg_overhead");
  }
}

function targetKey(target: CapabilityInspectTarget | null): string {
  if (!target) return "";
  if (target.kind === "tool") return `tool:${target.name}:${target.scene}`;
  if (target.scope === "cli") return `skill:cli:${target.machineId}:${target.launcher}:${target.name}`;
  return `skill:shared:${target.machineId ?? ""}:${target.name}`;
}

export function CapabilityInspectDrawer({ manager, target, onClose }: CapabilityInspectDrawerProps) {
  const [toolData, setToolData] = useState<CapabilityToolInspection | null>(null);
  const [skillData, setSkillData] = useState<CapabilitySkillInspection | null>(null);
  const [loading, setLoading] = useState(false);
  const [fileLoading, setFileLoading] = useState(false);
  const [unsupported, setUnsupported] = useState(false);
  const [error, setError] = useState("");
  const [errorRetryable, setErrorRetryable] = useState(true);
  const [selectedFile, setSelectedFile] = useState<string | undefined>(undefined);
  const [viewMode, setViewMode] = useState<SkillViewMode>("rendered");
  const [schemaOpen, setSchemaOpen] = useState(false);
  const [reloadTick, setReloadTick] = useState(0);

  const abortRef = useRef<AbortController | null>(null);
  const seqRef = useRef(0);
  const currentTargetKey = targetKey(target);
  const prevTargetKeyRef = useRef(currentTargetKey);

  // Reset per-target view state immediately when opening a different capability.
  if (prevTargetKeyRef.current !== currentTargetKey) {
    prevTargetKeyRef.current = currentTargetKey;
    setToolData(null);
    setSkillData(null);
    setUnsupported(false);
    setError("");
    setErrorRetryable(true);
    setSelectedFile(undefined);
    setViewMode("rendered");
    setSchemaOpen(false);
    setFileLoading(false);
  }

  useEffect(() => {
    abortRef.current?.abort();
    if (!target) {
      setLoading(false);
      setFileLoading(false);
      return;
    }

    const ac = new AbortController();
    abortRef.current = ac;
    const seq = ++seqRef.current;

    const isSkillFileSwitch = target.kind === "skill" && selectedFile !== undefined;
    if (isSkillFileSwitch) {
      setFileLoading(true);
    } else {
      setLoading(true);
      setFileLoading(false);
    }
    setUnsupported(false);
    setError("");
    setErrorRetryable(true);

    const run = async () => {
      try {
        if (target.kind === "tool") {
          const res = await inspectToolCapability(manager, { name: target.name, scene: target.scene }, ac.signal);
          if (ac.signal.aborted || seq !== seqRef.current) return;
          setToolData(res);
          setSkillData(null);
        } else if (target.scope === "cli") {
          const res = await inspectSkillCapability(
            manager,
            {
              name: target.name,
              scope: "cli",
              machineId: target.machineId,
              launcher: target.launcher,
              file: selectedFile,
            },
            ac.signal,
          );
          if (ac.signal.aborted || seq !== seqRef.current) return;
          setSkillData(res);
          setToolData(null);
        } else {
          const res = await inspectSkillCapability(
            manager,
            {
              name: target.name,
              scope: "shared",
              machineId: target.machineId,
              file: selectedFile,
            },
            ac.signal,
          );
          if (ac.signal.aborted || seq !== seqRef.current) return;
          setSkillData(res);
          setToolData(null);
        }
      } catch (err) {
        if (ac.signal.aborted || isAbort(err) || seq !== seqRef.current) return;
        if (isUnsupportedCapabilityInspectError(err)) {
          setUnsupported(true);
          setError("");
        } else if (isInspectToolNotFoundError(err)) {
          setError(t("settings-v2.cap_inspect_tool_not_found"));
          setErrorRetryable(false);
        } else {
          setError(errorText(err));
          setErrorRetryable(true);
        }
      } finally {
        if (!ac.signal.aborted && seq === seqRef.current) {
          setLoading(false);
          setFileLoading(false);
        }
      }
    };

    void run();

    return () => {
      ac.abort();
    };
  }, [manager, target, selectedFile, reloadTick]);

  const handleSelectFile = useCallback((path: string) => {
    setSelectedFile((cur) => {
      if (cur === path) {
        setReloadTick((n) => n + 1);
        return cur;
      }
      return path;
    });
  }, []);

  const handleRetry = useCallback(() => {
    setReloadTick((n) => n + 1);
  }, []);

  const title = target ? (
    <span className="sv2-inspect-dialog-title">
      <Icon name={target.kind === "tool" ? "tool" : "spark"} size={14} className="shrink-0 text-ink-3" />
      <span className="font-mono truncate">{target.name}</span>
      <Pill>{t(target.kind === "tool" ? "settings-v2.cap_inspect_kind_tool" : "settings-v2.cap_inspect_kind_skill")}</Pill>
    </span>
  ) : undefined;

  return (
    <Dialog
      open={target !== null}
      onClose={onClose}
      title={title}
      width={720}
      closeOnBack
      footer={
        <Button tone="secondary" size="sm" testId="cap-inspect-close" onClick={onClose}>
          {t("settings-skills.close")}
        </Button>
      }
    >
      <div className="sv2-inspect-body" data-cap-inspect-drawer={target?.kind ?? ""}>
        {loading ? (
          <div className="sv2-inspect-loading" data-cap-inspect-loading="">
            <Loading label={t("settings-v2.cap_inspect_loading")} />
          </div>
        ) : unsupported ? (
          <div className="sv2-inspect-notice" data-inspect-unsupported="" role="status">
            <Icon name="info" size={15} className="mt-0.5 shrink-0 text-ink-3" />
            <div className="min-w-0 flex-1">
              <p className="sv2-inspect-notice-title">{t("settings-v2.cap_inspect_unsupported_title")}</p>
              <p className="sv2-inspect-notice-text">{t("settings-v2.cap_inspect_unsupported")}</p>
            </div>
          </div>
        ) : error && !skillData && !toolData ? (
          <div className="flex flex-col gap-3" data-inspect-error="">
            <ErrorNotice role="alert" message={error} />
            {errorRetryable && (
              <div className="flex justify-end">
                <Button tone="secondary" size="sm" icon="retry" testId="cap-inspect-retry" onClick={handleRetry}>
                  {t("settings-skills.retry")}
                </Button>
              </div>
            )}
          </div>
        ) : target?.kind === "tool" && toolData ? (
          <ToolInspectionView data={toolData} schemaOpen={schemaOpen} onToggleSchema={() => setSchemaOpen((v) => !v)} />
        ) : target?.kind === "skill" && skillData ? (
          <SkillInspectionView
            target={target}
            data={skillData}
            fileLoading={fileLoading}
            fileError={error}
            viewMode={viewMode}
            onViewModeChange={setViewMode}
            onSelectFile={handleSelectFile}
            onRetry={handleRetry}
          />
        ) : null}
      </div>
    </Dialog>
  );
}

function ToolInspectionView({
  data,
  schemaOpen,
  onToggleSchema,
}: {
  data: CapabilityToolInspection;
  schemaOpen: boolean;
  onToggleSchema: () => void;
}) {
  const schemaPanelId = useId();
  const segments = useMemo(() => computeToolByteBreakdown(data.breakdown), [data.breakdown]);
  const maxPropBytes = useMemo(
    () => data.properties.reduce((max, p) => Math.max(max, p.bytes), 0),
    [data.properties],
  );

  const stateBadgeText = data.loading_reason
    ? stateShortLabel(data.effective_state)
    : data.pin_override === "default"
      ? defaultStateLabel(data.default_state)
      : data.pin_override === "pinned"
        ? t("settings-v2.cap_manual_pinned")
        : t("settings-v2.cap_manual_folded");
  const overhead = data.breakdown.declaration_overhead_bytes;
  const totalSize = overhead
    ? t("settings-v2.cap_weighted_tool_size", { bytes: data.breakdown.total_bytes })
    : bytes(data.breakdown.total_bytes);

  return (
    <div className="sv2-inspect-stack" data-inspect-tool={data.name}>
      {/* Meta badges */}
      <div className="sv2-inspect-meta-bar" data-inspect-tool-meta="">
        <Pill>{toolSourceLabel(data.source)}</Pill>
        <Pill tone="outline">{sceneLabel(data.loading_scene)}</Pill>
        <Pill tone={data.effective_state === "eager" ? "accent" : undefined} data-inspect-effective-state={data.effective_state}>
          {stateBadgeText}
        </Pill>
        {data.pin_override !== "default" && (
          <Pill tone="outline" data-inspect-default-state={data.default_state}>
            {t("settings-v2.cap_system_default_ref", { state: stateShortLabel(data.default_state) })}
          </Pill>
        )}
        {data.sensitive_locked && (
          <Pill tone="orange" data-inspect-sensitive-locked="">
            <span className="inline-flex items-center gap-1">
              <Icon name="lock" size={10} stroke={2.2} className="shrink-0" />
              <span>{t("settings-v2.cap_inspect_sensitive_badge")}</span>
            </span>
          </Pill>
        )}
        <Pill className="ml-auto tabular-nums" data-inspect-total-bytes="">
          {t("settings-v2.cap_inspect_total_size", { size: totalSize })}
        </Pill>
      </div>

      {data.loading_reason && (
        <section className="sv2-inspect-card" data-inspect-loading-policy="">
          <dl className="sv2-skill-meta">
            <dt>{t("settings-v2.cap_detail_requested")}</dt>
            <dd>{t(`settings-v2.cap_requested_${data.pin_override}`)}</dd>
            <dt>{t("settings-v2.cap_detail_loading_reason")}</dt>
            <dd>{t(`settings-v2.cap_reason_${data.loading_reason}`)}</dd>
          </dl>
        </section>
      )}

      {/* Byte breakdown composition bar */}
      <section className="sv2-inspect-card" data-inspect-breakdown="">
        <div className="sv2-inspect-section-head">
          <h3 className="sv2-inspect-section-title">{t("settings-v2.cap_inspect_breakdown_title")}</h3>
          <span className="sv2-inspect-section-meta tabular-nums">{totalSize}</span>
        </div>

        <div
          className="sv2-inspect-bar"
          role="img"
          aria-label={t(overhead ? "settings-v2.cap_inspect_weighted_breakdown_aria" : "settings-v2.cap_inspect_breakdown_aria", {
            total: totalSize,
            overhead: bytes(overhead),
            desc: bytes(data.breakdown.description_bytes),
            schemaDesc: bytes(data.breakdown.schema_description_bytes),
            schemaStruct: bytes(data.breakdown.schema_structure_bytes),
          })}
        >
          {segments.map((seg) =>
            seg.widthPercent > 0 ? (
              <div
                key={seg.key}
                className="sv2-inspect-bar-seg"
                data-inspect-seg={seg.key}
                style={{ width: `${seg.widthPercent}%` }}
                title={`${breakdownLabel(seg.key)}: ${bytes(seg.bytes)} (${seg.percent}%)`}
              />
            ) : null,
          )}
        </div>

        <div className="sv2-inspect-legend">
          {segments.map((seg) => (
            <div key={seg.key} className="sv2-inspect-legend-item" data-inspect-legend={seg.key}>
              <span className="sv2-inspect-legend-dot" data-inspect-seg={seg.key} aria-hidden="true" />
              <span className="sv2-inspect-legend-name">{breakdownLabel(seg.key)}</span>
              <span className="sv2-inspect-legend-val tabular-nums">
                {bytes(seg.bytes)} ({seg.percent}%)
              </span>
            </div>
          ))}
        </div>
      </section>

      {/* Full description */}
      <section className="sv2-inspect-card" data-inspect-tool-description="">
        <div className="sv2-inspect-section-head">
          <h3 className="sv2-inspect-section-title">{t("settings-v2.cap_inspect_description_title")}</h3>
          {data.description && (
            <Button
              tone="quiet"
              size="sm"
              icon="copy"
              testId="cap-inspect-copy-desc"
              onClick={() => void copyText(data.description)}
            >
              {t("settings-v2.cap_inspect_copy")}
            </Button>
          )}
        </div>
        {data.description ? (
          <p className="sv2-inspect-description-text">{data.description}</p>
        ) : (
          <p className="sv2-inspect-empty">{t("settings-v2.cap_no_description")}</p>
        )}
      </section>

      {/* Parameter field table (sorted by bytes descending) */}
      <section className="sv2-inspect-card" data-inspect-tool-properties="">
        <div className="sv2-inspect-section-head">
          <h3 className="sv2-inspect-section-title">
            {t("settings-v2.cap_inspect_params_title")}
            <span className="ml-1.5 font-normal text-ink-3 tabular-nums">({data.properties.length})</span>
          </h3>
          {data.properties.length > 0 && (
            <span className="sv2-inspect-section-meta">{t("settings-v2.cap_inspect_params_sorted")}</span>
          )}
        </div>
        {data.properties.length === 0 ? (
          <p className="sv2-inspect-empty">{t("settings-v2.cap_inspect_params_empty")}</p>
        ) : (
          <div className="sv2-inspect-prop-list">
            {data.properties.map((prop) => {
              const barPct = maxPropBytes > 0 ? Math.max(4, Math.round((prop.bytes / maxPropBytes) * 100)) : 0;
              return (
                <div key={prop.name} className="sv2-inspect-prop-row" data-inspect-prop={prop.name}>
                  <div className="sv2-inspect-prop-head">
                    <div className="sv2-inspect-prop-name-line">
                      <span className="sv2-inspect-prop-name font-mono">{prop.name}</span>
                      {prop.type && <Pill tone="outline" className="font-mono">{prop.type}</Pill>}
                      {prop.required && <Pill tone="accent">{t("settings-v2.cap_inspect_param_required")}</Pill>}
                    </div>
                    <div className="sv2-inspect-prop-size tabular-nums">
                      <span>{bytes(prop.bytes)}</span>
                      <span className="sv2-inspect-prop-meter" aria-hidden="true">
                        <span className="sv2-inspect-prop-meter-fill" style={{ width: `${barPct}%` }} />
                      </span>
                    </div>
                  </div>
                  {prop.description ? (
                    <p className="sv2-inspect-prop-desc">{prop.description}</p>
                  ) : (
                    <p className="sv2-inspect-empty">{t("settings-v2.cap_inspect_param_no_desc")}</p>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Collapsible raw input schema JSON */}
      <section className="sv2-inspect-card" data-inspect-tool-schema="">
        <div className="sv2-inspect-section-head">
          <button
            type="button"
            className="sv2-inspect-collapse-btn"
            aria-expanded={schemaOpen}
            aria-controls={schemaPanelId}
            data-testid="cap-inspect-schema-toggle"
            onClick={onToggleSchema}
          >
            <Icon
              name="chevron"
              size={11}
              stroke={2.2}
              className="sv2-skill-chevron"
              style={{ transform: schemaOpen ? "rotate(180deg)" : "none" }}
            />
            <span className="sv2-inspect-section-title">{t("settings-v2.cap_inspect_schema_title")}</span>
            <span className="sv2-inspect-section-meta tabular-nums">{bytes(data.breakdown.schema_bytes)}</span>
          </button>
          {data.input_schema && (
            <Button
              tone="quiet"
              size="sm"
              icon="copy"
              testId="cap-inspect-copy-schema"
              onClick={() => void copyText(data.input_schema)}
            >
              {t("settings-v2.cap_inspect_copy_json")}
            </Button>
          )}
        </div>
        <div id={schemaPanelId}>
          <Collapse open={schemaOpen} lazy>
            <pre className="sv2-inspect-code" data-inspect-schema-code="">
              <code>{data.input_schema || "{}"}</code>
            </pre>
          </Collapse>
        </div>
      </section>
    </div>
  );
}

function SkillInspectionView({
  target,
  data,
  fileLoading,
  fileError,
  viewMode,
  onViewModeChange,
  onSelectFile,
  onRetry,
}: {
  target: Extract<CapabilityInspectTarget, { kind: "skill" }>;
  data: CapabilitySkillInspection;
  fileLoading: boolean;
  fileError: string;
  viewMode: SkillViewMode;
  onViewModeChange: (next: SkillViewMode) => void;
  onSelectFile: (path: string) => void;
  onRetry: () => void;
}) {
  const sourceText = skillSourceLabel(data.source);
  const canRetryStatus = data.status === "offline" || data.status === "unavailable";

  return (
    <div className="sv2-inspect-stack" data-inspect-skill={data.name}>
      {/* Meta bar */}
      <div className="sv2-inspect-meta-bar" data-inspect-skill-meta="">
        <Pill tone={target.scope === "shared" ? "accent" : undefined}>
          {target.scope === "cli"
            ? target.launcherLabel
              ? t("settings-v2.cap_inspect_scope_cli_engine", { engine: target.launcherLabel })
              : t("settings-v2.cap_inspect_scope_cli")
            : t("settings-v2.cap_inspect_scope_shared")}
        </Pill>
        {sourceText && <Pill>{sourceText}</Pill>}
        {data.status === "ready" && (
          <Pill className="ml-auto tabular-nums" data-inspect-skill-totals="">
            {t("settings-v2.cap_inspect_files_total", {
              count: data.files.length,
              size: bytes(data.total_bytes),
            })}
          </Pill>
        )}
      </div>

      {/* Non-ready status notice (offline / unavailable / not_found) */}
      {data.status !== "ready" ? (
        <div className="sv2-inspect-notice" data-inspect-skill-status={data.status} role="status">
          <Icon name="warning" size={15} className="mt-0.5 shrink-0 text-orange" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <Pill tone={data.status === "not_found" ? undefined : "orange"}>{skillStatusBadge(data.status)}</Pill>
            </div>
            <p className="sv2-inspect-notice-text mt-1.5">{data.status_text || skillStatusFallback(data.status)}</p>
          </div>
          {canRetryStatus && (
            <Button tone="secondary" size="sm" icon="retry" testId="cap-inspect-retry" onClick={onRetry}>
              {t("settings-skills.retry")}
            </Button>
          )}
        </div>
      ) : (
        <>
          {/* File switcher bar */}
          {data.files.length > 0 && (
            <div className="sv2-inspect-files" data-inspect-skill-files="" role="group" aria-label={t("settings-v2.cap_inspect_files_label")}>
              {data.files.map((file) => {
                const active = file.path === data.active_file;
                return (
                  <button
                    key={file.path}
                    type="button"
                    aria-pressed={active}
                    data-inspect-file={file.path}
                    data-selected={active ? "true" : undefined}
                    disabled={fileLoading && active}
                    onClick={() => onSelectFile(file.path)}
                    className="sv2-inspect-file-chip"
                  >
                    <Icon name="file" size={12} className="shrink-0 text-ink-3" />
                    <span className="font-mono truncate">{file.path}</span>
                    <span className="sv2-inspect-file-size tabular-nums">{bytes(file.size_bytes)}</span>
                  </button>
                );
              })}
            </div>
          )}

          {/* Content card */}
          <section className="sv2-inspect-card" data-inspect-skill-content="">
            <div className="sv2-inspect-content-toolbar">
              <div className="sv2-inspect-content-file">
                <span className="font-mono truncate text-label font-medium text-ink" data-inspect-active-file="">
                  {data.active_file}
                </span>
                <span className="text-submeta text-ink-3 tabular-nums">{bytes(data.content_bytes)}</span>
              </div>

              <div className="sv2-inspect-content-actions">
                <SegmentedTrack
                  role="radiogroup"
                  label={t("settings-v2.cap_inspect_view_mode_label")}
                  className="sv2-cap-seg"
                  thumbClassName="sv2-cap-seg-thumb"
                >
                  {SKILL_VIEW_MODES.map((mode, idx) => {
                    const selected = viewMode === mode;
                    return (
                      <button
                        key={mode}
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        data-selected={selected ? "true" : undefined}
                        data-inspect-view={mode}
                        tabIndex={selected ? 0 : -1}
                        onClick={() => onViewModeChange(mode)}
                        onKeyDown={(e) =>
                          onSegmentKey(e, idx, SKILL_VIEW_MODES.length, (j) => onViewModeChange(SKILL_VIEW_MODES[j]))
                        }
                        className="sv2-cap-seg-btn"
                      >
                        {mode === "rendered"
                          ? t("settings-v2.cap_inspect_view_rendered")
                          : t("settings-v2.cap_inspect_view_source")}
                      </button>
                    );
                  })}
                </SegmentedTrack>

                <Button
                  tone="quiet"
                  size="sm"
                  icon="copy"
                  disabled={fileLoading || !data.content}
                  testId="cap-inspect-copy-skill"
                  onClick={() => void copyText(data.content)}
                >
                  {t("settings-v2.cap_inspect_copy")}
                </Button>
              </div>
            </div>

            {data.truncated && (
              <div className="sv2-inspect-truncated" data-inspect-truncated-notice="" role="status">
                <Icon name="info" size={14} className="mt-0.5 shrink-0 text-orange" />
                <span>
                  {t("settings-v2.cap_inspect_truncated_notice", {
                    size: bytes(data.content_bytes),
                  })}
                </span>
              </div>
            )}

            {fileError && (
              <div className="mb-2">
                <ErrorNotice role="alert" message={fileError} />
              </div>
            )}

            {fileLoading ? (
              <div className="sv2-inspect-loading" data-cap-inspect-file-loading="">
                <Loading label={t("settings-v2.cap_inspect_loading")} />
              </div>
            ) : !data.content ? (
              <p className="sv2-inspect-empty">{t("settings-v2.cap_inspect_file_empty")}</p>
            ) : viewMode === "rendered" ? (
              <div className="sv2-inspect-markdown" data-inspect-markdown="">
                <MarkdownOnDemand text={data.content} small readOnly />
              </div>
            ) : (
              <pre className="sv2-inspect-code sv2-inspect-code-wrap" data-inspect-source="">
                <code>{data.content}</code>
              </pre>
            )}
          </section>
        </>
      )}
    </div>
  );
}
