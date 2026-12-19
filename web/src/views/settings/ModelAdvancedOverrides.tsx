import { useEffect, useId, useRef, useState } from "react";
import { formatNumber, t } from "../../i18n";
import { providerName, usageTokens, type ModelProvider, type ModelPurpose } from "../../lib/model-config";
import {
  agentsOverride, executionForm, formatResetResolved, hasChildOverride, inheritanceParentName,
  overridden, primaryInheritanceStatus, purposeDescription, purposeLaunch, purposeResetScope,
  resolvedPurposeRowSummary, rootResetScope,
  type InheritanceViewModel, type ResetImpactSummary,
} from "../../lib/model-config-execution";
import type { ModelOverrideResetResult, ModelOverrideScope } from "../../lib/model-inheritance-wire";
import { FAILURE_TONE_CLASS, failureRateText, failureTone, hidesUnverified, liveHealth } from "../../lib/model-purpose-health";
import { effortTitle } from "../../lib/session-actions";
import { useStore } from "../../lib/store";
import { formatTokens } from "../../lib/tokens";
import { Button, IconButton } from "../../ui/atoms";
import { DisclosureBody, DisclosureHeader } from "../../ui/DisclosureSection";
import { LastFailure, UNVERIFIED_STATUS, agentsOverrideStatus, categoryStatus } from "./ModelPurposeEditor";
import { Group, Pill, Row } from "./SettingsParts";

export interface ResetFeedbackBanner {
  result: ModelOverrideResetResult;
  hasUndo: boolean;
}

function formatImpactSummary(impact: ResetImpactSummary): string {
  if (impact.restorable > 0 && impact.kept > 0) {
    return t("settings-modelconfiguration.reset_impact_mixed", {
      restorable: formatNumber(impact.restorable),
      kept: formatNumber(impact.kept),
    });
  }
  if (impact.restorable > 0) {
    return t("settings-modelconfiguration.reset_impact_all", {
      restorable: formatNumber(impact.restorable),
    });
  }
  if (impact.kept > 0) {
    return t("settings-modelconfiguration.reset_impact_kept_only", {
      kept: formatNumber(impact.kept),
    });
  }
  return "";
}

/** A sibling help button keeps the editing row a single, unnested button.
 *  Details expand inside the card so they stay reachable on narrow screens and at larger text sizes. */
export function PurposeRow({
  purpose: p,
  purposes = [],
  providers,
  sourceName,
  category,
  inheritanceMode = false,
  nested = false,
  onOpen,
  onResetPinned,
  resetting,
  resetDisabled,
  followLabel,
  followTitle,
  descriptionOverride,
}: {
  purpose: ModelPurpose;
  purposes?: ModelPurpose[];
  providers: ModelProvider[];
  sourceName: (id?: string) => string | undefined;
  category?: ModelPurpose;
  inheritanceMode?: boolean;
  nested?: boolean;
  onOpen: () => void;
  onResetPinned?: (purpose: ModelPurpose) => void;
  resetting?: boolean;
  resetDisabled?: boolean;
  followLabel?: string;
  followTitle?: string;
  descriptionOverride?: string;
}) {
  const machines = useStore((s) => s.machines);
  const form = executionForm(p, providers, machines);
  const status = p.status === UNVERIFIED_STATUS && hidesUnverified(p, providers.find((v) => v.id === p.effective.provider)) ? "" : p.status;
  const incompatibleStatus = Boolean(p.provider_incompatible && status && status !== UNVERIFIED_STATUS);
  const circuit = p.circuit;
  const live = liveHealth(circuit);
  const statusTone = incompatibleStatus || circuit?.state === "open" ? "text-red" : circuit?.state === "half_open" ? "text-orange" : undefined;
  const [help, setHelp] = useState(false);
  const [pinned, setPinned] = useState(false);
  const row = useRef<HTMLDivElement>(null);
  const helpID = useId();
  useEffect(() => {
    if (!help) return;
    const close = (event: PointerEvent) => {
      if (!row.current?.contains(event.target as Node)) { setHelp(false); setPinned(false); }
    };
    document.addEventListener("pointerdown", close);
    return () => document.removeEventListener("pointerdown", close);
  }, [help]);

  const legacyInheritance = !inheritanceMode
    ? (agentsOverride(p)
      ? (overridden(p.override) ? agentsOverrideStatus(p.override) : t("settings-modelconfiguration.lark_headless_inheritance"))
      : p.id === "lark.agent" && p.parent === "assistant"
        ? (overridden(p.override) ? t("settings-modelconfiguration.separately_configured") : t("settings-modelconfiguration.follows_conversation_defaults"))
        : category ? categoryStatus(p.override, category)
        : p.inherited_from ? t("settings-modelconfiguration.follows", { name: sourceName(p.inherited_from) ?? "" })
        : !p.status ? t("settings-modelconfiguration.custom") : "")
    : "";

  const primaryStatus = inheritanceMode ? primaryInheritanceStatus(p, purposes) : undefined;
  const resetInfo = inheritanceMode ? p.inheritance?.reset : undefined;
  const isOverriddenInNew = Boolean(inheritanceMode && (p.inheritance?.overridden_fields.length ?? 0) > 0);
  const showResetReason = Boolean(isOverriddenInNew && resetInfo?.reason && resetInfo.compatible !== true);
  const showResetNote = Boolean(isOverriddenInNew && resetInfo?.reason && resetInfo.compatible === true);

  const description = descriptionOverride ?? purposeDescription(p);
  const usage = p.usage?.calls ? p.usage : undefined;
  const usageDetail = usage ? t("settings-modelconfiguration.usage_detail", {
    input: formatTokens(usage.input_tokens),
    output: formatTokens(usage.output_tokens),
    cache_write: formatTokens(usage.cache_creation_input_tokens),
    cache_read: formatTokens(usage.cache_read_input_tokens),
    failures: formatNumber(usage.failures),
  }) : "";
  const isPinnedChild = !inheritanceMode && hasChildOverride(p);
  const showInlineReset = Boolean(onResetPinned && (inheritanceMode ? isOverriddenInNew : isPinnedChild));
  const inlineResetDisabled = Boolean(resetDisabled || resetting || (inheritanceMode && resetInfo && resetInfo.compatible !== true));

  const parentLabel = inheritanceMode ? inheritanceParentName(p, purposes) : undefined;
  const inlineFollowLabel = followLabel ?? (
    inheritanceMode
      ? (p.kind === "plugin"
        ? t("settings-modelconfiguration.reset_plugin_default")
        : parentLabel
          ? t("settings-modelconfiguration.follow_target", { target: parentLabel })
          : t("settings-modelconfiguration.follow_default"))
      : t("settings-modelconfiguration.follow_scheme")
  );
  const resolvedPreview = resetInfo ? formatResetResolved(resetInfo.effective_resolved, providers, effortTitle) : "";
  const inlineFollowTitle = followTitle ?? (
    resolvedPreview ? t("settings-modelconfiguration.follow_target_preview", { summary: resolvedPreview }) : undefined
  );

  const statusTextClass = primaryStatus?.tone === "accent"
    ? "font-medium text-accent-ink"
    : primaryStatus?.tone === "muted"
      ? "text-ink-3"
      : "text-ink-2";

  return (
    <div
      ref={row}
      data-model-purpose={p.id}
      data-nested-child={nested ? "true" : undefined}
      onMouseLeave={() => { if (!pinned) setHelp(false); }}
      onKeyDown={(event) => { if (event.key === "Escape") { setHelp(false); setPinned(false); event.stopPropagation(); } }}
    >
      <div className={nested ? "border-l-2 border-line pl-2" : undefined}>
        <div className="flex flex-col pr-1 sm:flex-row sm:items-center">
          <div className="flex min-w-0 flex-1 items-center">
            <div className="min-w-0 flex-1">
              <Row
                label={p.id === "agent.new" && !inheritanceMode ? t("newagent.title") : p.name}
                onClick={onOpen}
                wrapHint
                hint={
                  <>
                    {description && <div data-testid="purpose-description" className="mb-1 whitespace-normal">{description}</div>}
                    <div className="truncate">{resolvedPurposeRowSummary(p, providers, effortTitle)}</div>
                    <div className="mt-1 flex flex-wrap items-center gap-1.5">
                      <Pill wrap>{form.label} · {form.backend}</Pill>
                      {inheritanceMode && primaryStatus ? (
                        <span data-testid="purpose-status-label" className={`whitespace-normal ${statusTextClass}`}>
                          {primaryStatus.text}
                        </span>
                      ) : (
                        <>
                          {isPinnedChild && (
                            <span data-testid="purpose-pinned-badge" className="font-medium text-accent-ink">
                              {t("settings-modelconfiguration.pinned_badge")}
                            </span>
                          )}
                          {legacyInheritance && <span className="whitespace-normal">{legacyInheritance}</span>}
                          {p.effective_resolved?.origin_label && p.effective_resolved.origin_label !== p.inherited_from && (
                            <span data-testid="purpose-origin" className="whitespace-normal">{p.effective_resolved.origin_label}</span>
                          )}
                        </>
                      )}
                      {status && <span className={incompatibleStatus ? "whitespace-normal text-red" : statusTone}>{status}</span>}
                      {live === "failing" && circuit && (
                        <span data-testid="purpose-recent-health" className={FAILURE_TONE_CLASS[failureTone(circuit.window_failures, circuit.window_calls)]}>
                          {t("settings-modelconfiguration.recent_failures", { failures: formatNumber(circuit.window_failures), calls: formatNumber(circuit.window_calls) })}
                        </span>
                      )}
                    </div>
                    {showResetReason && resetInfo?.reason && (
                      <div
                        data-testid="purpose-reset-reason"
                        className={`mt-1 whitespace-normal ${resetInfo.compatible === false ? "text-orange" : "text-ink-3"}`}
                      >
                        {resetInfo.reason}
                      </div>
                    )}
                    {showResetNote && resetInfo?.reason && (
                      <div data-testid="purpose-reset-note" className="mt-1 whitespace-normal text-ink-3">
                        {resetInfo.reason}
                      </div>
                    )}
                    {p.effective_resolved?.warning && (
                      <div data-testid="purpose-warning" className="mt-1 whitespace-normal text-red">{p.effective_resolved.warning}</div>
                    )}
                    {usage && (
                      <div data-testid="purpose-usage" className="mt-1 truncate" title={usageDetail}>
                        {t("settings-modelconfiguration.usage", { count: usage.calls, calls: formatNumber(usage.calls), tokens: formatTokens(usageTokens(usage)) })}
                        {usage.failures > 0 && (
                          <span data-testid="purpose-usage-failures" className={live === "clean" ? undefined : FAILURE_TONE_CLASS[failureTone(usage.failures, usage.calls)]}>
                            {" · "}{t("settings-modelconfiguration.usage_failure_rate", { rate: failureRateText(usage.failures, usage.calls), failures: formatNumber(usage.failures) })}
                            {live === "clean" && circuit && (
                              <span data-testid="purpose-usage-recent-clean">
                                {" · "}{t("settings-modelconfiguration.usage_recent_clean", { count: circuit.window_calls, calls: formatNumber(circuit.window_calls) })}
                              </span>
                            )}
                          </span>
                        )}
                      </div>
                    )}
                  </>
                }
              />
            </div>
            <button
              type="button"
              className="flex size-11 shrink-0 items-center justify-center rounded-control text-ink-3 hover:bg-hover focus-visible:outline-accent"
              aria-label={t("settings-modelconfiguration.execution_help", { name: p.name })}
              aria-expanded={help}
              aria-controls={helpID}
              onMouseEnter={() => setHelp(true)}
              onFocus={() => setHelp(true)}
              onBlur={(event) => { if (!pinned && !row.current?.contains(event.relatedTarget as Node)) setHelp(false); }}
              onClick={() => { setPinned(!pinned); setHelp(!pinned); }}
            >
              <span aria-hidden className="flex size-5 items-center justify-center rounded-full bg-inset text-submeta shadow-hairline">?</span>
            </button>
          </div>
          {showInlineReset && onResetPinned && (
            <div className="flex shrink-0 justify-end px-3 pb-2.5 sm:p-0">
              <Button
                tone="quiet"
                size="sm"
                testId={`purpose-reset-pinned-${p.id}`}
                title={inlineFollowTitle}
                busy={resetting}
                disabled={inlineResetDisabled}
                onClick={() => onResetPinned(p)}
              >
                {inlineFollowLabel}
              </Button>
            </div>
          )}
        </div>
      </div>
      {help && (
        <div
          id={helpID}
          role="region"
          aria-label={t("settings-modelconfiguration.execution_help", { name: p.name })}
          className="border-t border-line bg-inset px-4 py-3 text-submeta leading-relaxed text-ink-2"
        >
          <p>{t(`settings-modelconfiguration.execution_${purposeLaunch(p) || p.kind}`)}</p>
          <p className="mt-2 font-medium">
            {t("settings-modelconfiguration.execution_current", {
              backend: form.backend,
              provider: providerName(p.effective?.provider, providers) ?? t("settings-modelconfiguration.not_configured"),
            })}
          </p>
          {inheritanceMode && p.effective_resolved?.origin_label && (
            <p className="mt-1.5 text-ink-3">
              {t("settings-modelconfiguration.origin")}: {p.effective_resolved.origin_label}
            </p>
          )}
          {p.kind === "launcher" && <p className="mt-2 text-ink-3">{t("settings-modelconfiguration.execution_unverified")}</p>}
          {usage && <p className="mt-2">{usageDetail}</p>}
          <LastFailure circuit={circuit} effort={p.effective_resolved?.effort || p.effective?.effort} className="mt-2" />
        </div>
      )}
    </div>
  );
}

export function ModelAdvancedOverrides({
  open,
  onToggle,
  query,
  purposes,
  providers,
  inheritanceView,
  overrideWrites,
  legacyGroups,
  rolesOwnDispatch,
  sourceName,
  categoryOf,
  followMeta,
  busyResetKey,
  resetFeedback,
  resetError,
  resetConflict,
  onRefresh,
  onDismissFeedback,
  onUndoReset,
  onResetScope,
  onLegacyResetPinned,
  onOpen,
}: {
  open: boolean;
  onToggle: () => void;
  query: string;
  purposes: ModelPurpose[];
  providers: ModelProvider[];
  inheritanceView: InheritanceViewModel | null;
  overrideWrites: boolean;
  legacyGroups: [string, ModelPurpose[]][];
  rolesOwnDispatch: boolean;
  sourceName: (id?: string) => string | undefined;
  categoryOf: (p: ModelPurpose) => ModelPurpose | undefined;
  followMeta: (p: ModelPurpose) => { label: string; title?: string };
  busyResetKey: string | null;
  resetFeedback: ResetFeedbackBanner | null;
  resetError: string;
  resetConflict: boolean;
  onRefresh: () => void;
  onDismissFeedback: () => void;
  onUndoReset: () => void;
  onResetScope: (scope: ModelOverrideScope, key: string, targetPurpose?: ModelPurpose) => void;
  onLegacyResetPinned: (p: ModelPurpose) => void;
  onOpen: (id: string) => void;
}) {
  const anyBusy = busyResetKey !== null;

  if (!inheritanceView) {
    if (legacyGroups.length === 0) return null;
    const legacyPurposes = legacyGroups.flatMap(([, list]) => list);
    const configuredCount = legacyPurposes.filter((p) => overridden(p.override)).length;
    return (
      <div data-testid="model-config-advanced-overrides" className="mb-5 rounded-card bg-surface px-3.5 py-2.5 shadow-card">
        <DisclosureHeader
          open={open}
          onToggle={onToggle}
          className="flex w-full min-w-0 select-none items-center gap-2 text-label font-medium text-ink-2 pointer-coarse:min-h-11"
        >
          <span className="min-w-0 flex-1">{t("settings-modelconfiguration.advanced_overrides")}</span>
          <span data-testid="advanced-configured-count" className="shrink-0 text-submeta font-normal text-ink-3">
            {configuredCount > 0
              ? t("settings-modelconfiguration.advanced_configured", { count: configuredCount })
              : t("settings-modelconfiguration.advanced_not_configured")}
          </span>
        </DisclosureHeader>
        <DisclosureBody open={open}>
          <p className="mb-3 text-submeta leading-relaxed text-ink-3">{t("settings-modelconfiguration.advanced_overrides_hint")}</p>
          <div>
            {legacyGroups.map(([group, list]) => (
              <Group key={group} title={group} toc={open} footer={list.some((p) => p.id === "assistant") ? t("settings-modelconfiguration.schedule_default") : undefined}>
                {list.map((p) => (
                  <PurposeRow
                    key={p.id}
                    purpose={p}
                    providers={providers}
                    sourceName={sourceName}
                    category={categoryOf(p)}
                    onOpen={() => onOpen(p.id)}
                    resetting={busyResetKey === `purpose:${p.id}`}
                    resetDisabled={anyBusy}
                    followLabel={followMeta(p).label}
                    followTitle={followMeta(p).title}
                    descriptionOverride={rolesOwnDispatch && p.id === "agent.new" ? t("settings-modelconfiguration.manual_agent_description") : undefined}
                    onResetPinned={hasChildOverride(p) ? onLegacyResetPinned : undefined}
                  />
                ))}
              </Group>
            ))}
          </div>
        </DisclosureBody>
      </div>
    );
  }

  const allImpactText = formatImpactSummary(inheritanceView.allImpact);
  const pluginImpactText = formatImpactSummary(inheritanceView.pluginImpact);
  const visibleRoots = inheritanceView.roots.filter((group) =>
    !query.trim() || group.children.length > 0 || group.readOnlyUses.length > 0,
  );
  const showPlugins = inheritanceView.allPlugins.length > 0 && (!query.trim() || inheritanceView.plugins.length > 0);
  const purposeNameById = (id: string) => purposes.find((p) => p.id === id)?.name || id;

  return (
    <div data-testid="model-config-advanced-overrides" className="mb-5 rounded-card bg-surface px-3.5 py-2.5 shadow-card">
      <DisclosureHeader
        open={open}
        onToggle={onToggle}
        className="flex w-full min-w-0 select-none items-center gap-2 text-label font-medium text-ink-2 pointer-coarse:min-h-11"
      >
        <span className="min-w-0 flex-1">{t("settings-modelconfiguration.advanced_overrides")}</span>
        <span data-testid="advanced-configured-count" className="shrink-0 text-submeta font-normal text-ink-3">
          {inheritanceView.totalOverrides > 0
            ? t("settings-modelconfiguration.advanced_configured", { count: inheritanceView.totalOverrides })
            : t("settings-modelconfiguration.advanced_all_following")}
        </span>
      </DisclosureHeader>
      <DisclosureBody open={open}>
        <div className="mt-2 flex flex-col gap-3">
          <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
            <p className="min-w-0 flex-1 text-submeta leading-relaxed text-ink-3">
              {t("settings-modelconfiguration.advanced_overrides_hint")}
            </p>
            {overrideWrites && inheritanceView.totalOverrides > 0 && (
              <div data-testid="reset-all-bar" className="flex flex-wrap items-center justify-end gap-2">
                {allImpactText && (
                  <span data-testid="reset-all-impact" className="text-submeta text-ink-3">
                    {allImpactText}
                  </span>
                )}
                <Button
                  tone="secondary"
                  size="sm"
                  testId="reset-all-overrides"
                  busy={busyResetKey === "all"}
                  disabled={anyBusy || inheritanceView.allImpact.restorable === 0}
                  onClick={() => onResetScope({ kind: "all" }, "all")}
                >
                  {t("settings-modelconfiguration.reset_all_to_defaults")}
                </Button>
              </div>
            )}
          </div>

          {resetError && (
            <div
              role="alert"
              data-testid="override-reset-error"
              className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-inset px-3 py-2.5 text-submeta text-red"
            >
              <span className="min-w-0 flex-1 leading-relaxed">{resetError}</span>
              {resetConflict && (
                <Button tone="secondary" size="sm" testId="override-conflict-refresh" disabled={anyBusy} onClick={onRefresh}>
                  {t("settings-modelconfiguration.conflict_refresh")}
                </Button>
              )}
            </div>
          )}

          {resetFeedback && (
            <div
              role="status"
              data-testid="override-reset-feedback"
              className="flex flex-col gap-2 rounded-control bg-inset px-3 py-2.5 text-submeta text-ink-2"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="min-w-0 flex-1 font-medium text-ink">
                  {resetFeedback.result.applied.length > 0 && resetFeedback.result.skipped.length > 0
                    ? t("settings-modelconfiguration.reset_result_mixed", {
                        applied: formatNumber(resetFeedback.result.applied.length),
                        kept: formatNumber(resetFeedback.result.skipped.length),
                      })
                    : resetFeedback.result.applied.length > 0
                      ? t("settings-modelconfiguration.reset_result_applied", {
                          applied: formatNumber(resetFeedback.result.applied.length),
                        })
                      : t("settings-modelconfiguration.reset_result_kept_only", {
                          kept: formatNumber(resetFeedback.result.skipped.length),
                        })}
                </span>
                <div className="flex shrink-0 items-center gap-1.5">
                  {resetFeedback.hasUndo && (
                    <Button
                      tone="secondary"
                      size="sm"
                      testId="override-reset-undo"
                      busy={busyResetKey === "undo"}
                      disabled={anyBusy}
                      onClick={onUndoReset}
                    >
                      {t("settings-modelconfiguration.undo")}
                    </Button>
                  )}
                  <IconButton
                    icon="x"
                    label={t("common.close")}
                    size={24}
                    iconSize={12}
                    onClick={onDismissFeedback}
                  />
                </div>
              </div>
              {resetFeedback.result.skipped.length > 0 && (
                <ul data-testid="override-reset-skipped-list" className="flex flex-col gap-1 text-submeta text-ink-2">
                  {resetFeedback.result.skipped.map((item) => (
                    <li key={item.id} className="leading-snug">
                      <span className="font-medium text-ink">{purposeNameById(item.id)}</span>
                      {" · "}
                      <span>{item.reason}</span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}

          <div>
            {visibleRoots.map((group) => {
              const groupImpactText = formatImpactSummary(group.impact);
              const readOnlyList = group.readOnlyUses.map((u) => u.name);
              const footer = readOnlyList.length > 0
                ? t("settings-modelconfiguration.applies_to", { items: readOnlyList.join(t("settings-modelconfiguration.list_separator")) })
                : undefined;
              const groupRight = (
                <span data-testid={`root-count-${group.rootId}`} className="shrink-0 whitespace-nowrap text-submeta text-ink-3">
                  {group.overrideCount > 0
                    ? t("settings-modelconfiguration.advanced_configured", { count: group.overrideCount })
                    : t("settings-modelconfiguration.group_all_following")}
                </span>
              );

              return (
                <div key={group.rootId} data-inheritance-root-group={group.rootId}>
                  <Group title={group.title} toc={open} right={groupRight} footer={footer}>
                    {overrideWrites && group.overrideCount > 0 && (
                      <div className="flex flex-wrap items-center justify-between gap-2 bg-inset px-4 py-2">
                        {groupImpactText && (
                          <span data-testid={`root-impact-${group.rootId}`} className="text-submeta text-ink-3">
                            {groupImpactText}
                          </span>
                        )}
                        <Button
                          tone="quiet"
                          size="sm"
                          testId={`reset-root-${group.rootId}`}
                          busy={busyResetKey === `root:${group.rootId}`}
                          disabled={anyBusy || group.impact.restorable === 0}
                          onClick={() => onResetScope(rootResetScope(group.rootId), `root:${group.rootId}`)}
                        >
                          {t("settings-modelconfiguration.reset_group")}
                        </Button>
                      </div>
                    )}
                    {group.children.length > 0 ? (
                      group.children.map((p) => (
                        <PurposeRow
                          key={p.id}
                          purpose={p}
                          purposes={purposes}
                          providers={providers}
                          sourceName={sourceName}
                          inheritanceMode
                          nested={Boolean(p.inheritance?.parent_id && p.inheritance.parent_id !== group.rootId)}
                          onOpen={() => onOpen(p.id)}
                          resetting={busyResetKey === `purpose:${p.id}`}
                          resetDisabled={anyBusy}
                          onResetPinned={overrideWrites
                            ? (target) => onResetScope(purposeResetScope(target.id), `purpose:${target.id}`, target)
                            : undefined}
                        />
                      ))
                    ) : (
                      <div className="px-4 py-2.5 text-submeta text-ink-3">
                        {t("settings-modelconfiguration.group_no_overrides")}
                      </div>
                    )}
                  </Group>
                </div>
              );
            })}

            {showPlugins && (
              <div data-testid="model-config-plugins">
                <Group
                  title={t("settings-modelconfiguration.plugins_section_title")}
                  toc={open}
                  right={
                    <span data-testid="plugins-configured-count" className="shrink-0 whitespace-nowrap text-submeta text-ink-3">
                      {inheritanceView.pluginOverrides > 0
                        ? t("settings-modelconfiguration.advanced_configured", { count: inheritanceView.pluginOverrides })
                        : t("settings-modelconfiguration.plugins_all_default")}
                    </span>
                  }
                >
                  {overrideWrites && inheritanceView.pluginOverrides > 0 && (
                    <div className="flex flex-wrap items-center justify-between gap-2 bg-inset px-4 py-2">
                      {pluginImpactText && (
                        <span data-testid="plugins-reset-impact" className="text-submeta text-ink-3">
                          {pluginImpactText}
                        </span>
                      )}
                      <Button
                        tone="quiet"
                        size="sm"
                        testId="reset-plugins-overrides"
                        busy={busyResetKey === "plugins"}
                        disabled={anyBusy || inheritanceView.pluginImpact.restorable === 0}
                        onClick={() => onResetScope({ kind: "plugins" }, "plugins")}
                      >
                        {t("settings-modelconfiguration.reset_plugin_default")}
                      </Button>
                    </div>
                  )}
                  {inheritanceView.plugins.map((p) => (
                    <PurposeRow
                      key={p.id}
                      purpose={p}
                      purposes={purposes}
                      providers={providers}
                      sourceName={sourceName}
                      inheritanceMode
                      onOpen={() => onOpen(p.id)}
                      resetting={busyResetKey === `purpose:${p.id}`}
                      resetDisabled={anyBusy}
                      onResetPinned={overrideWrites
                        ? (target) => onResetScope(purposeResetScope(target.id), `purpose:${target.id}`, target)
                        : undefined}
                    />
                  ))}
                </Group>
              </div>
            )}
          </div>
        </div>
      </DisclosureBody>
    </div>
  );
}
