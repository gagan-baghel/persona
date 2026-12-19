import { useId, useMemo, useState } from "react";
import { t } from "../../i18n";
import {
  buildWebBundleReviewPrompt,
  formatByteSize,
  highestFindingSeverity,
  partitionWebBundleActions,
  summarizeBundleFiles,
  webBundlePublisherLabel,
  type StaticScanSeverity,
  type WebBundleFileDiffKind,
  type WebBundlePageStatus,
} from "../../lib/extension-web-bundle";
import { openNewAgent } from "../../lib/new-agent";
import { Button, Collapse, cx, Pill } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { nameBesideTitle, navIcon } from "./ExtensionSlots";
import { NavPageIcon } from "./NavPageIcon";

export interface ExtensionWebRiskCardProps {
  status: WebBundlePageStatus;
  authorizing?: boolean;
  revoking?: boolean;
  error?: string | null;
  manager?: string;
  onAuthorize: () => void | Promise<void>;
  onSwitchToFallback?: () => void;
}

const SEVERITY_TONE: Record<StaticScanSeverity, "red" | "orange" | undefined> = {
  critical: "red",
  high: "red",
  warning: "orange",
  info: undefined,
};

const SEVERITY_KEY: Record<StaticScanSeverity, string> = {
  critical: "extensions-webbundle.severity_critical",
  high: "extensions-webbundle.severity_high",
  warning: "extensions-webbundle.severity_warning",
  info: "extensions-webbundle.severity_info",
};

const DIFF_TONE: Record<Exclude<WebBundleFileDiffKind, "unchanged">, "green" | "orange" | "red"> = {
  added: "green",
  modified: "orange",
  removed: "red",
};

const DIFF_KEY: Record<Exclude<WebBundleFileDiffKind, "unchanged">, string> = {
  added: "extensions-webbundle.diff_added",
  modified: "extensions-webbundle.diff_modified",
  removed: "extensions-webbundle.diff_removed",
};

function codeCheckBadge(count: number, maxSeverity: StaticScanSeverity | null): { label: string; tone?: "green" | "orange" | "red" } {
  if (count === 0) return { label: t("extensions-webbundle.static_scan_clean"), tone: "green" };
  if (maxSeverity === "critical" || maxSeverity === "high") {
    return { label: t("extensions-webbundle.code_checks_warning", { count }), tone: "red" };
  }
  if (maxSeverity === "warning") {
    return { label: t("extensions-webbundle.code_checks_notice", { count }), tone: "orange" };
  }
  return { label: t("extensions-webbundle.code_checks_routine", { count }) };
}

export function ExtensionWebRiskCard({
  status,
  authorizing = false,
  revoking = false,
  error = null,
  manager,
  onAuthorize,
  onSwitchToFallback,
}: ExtensionWebRiskCardProps) {
  const fileSummary = useMemo(() => summarizeBundleFiles(status.files), [status.files]);
  const maxSeverity = useMemo(() => highestFindingSeverity(status.static_findings), [status.static_findings]);
  const actionGroups = useMemo(() => partitionWebBundleActions(status), [status]);
  const hasHighRiskFindings = maxSeverity === "critical" || maxSeverity === "high";

  const [techOpen, setTechOpen] = useState(() => hasHighRiskFindings);
  const techPanelId = useId();

  const subtitle = nameBesideTitle(status.extension_name, status.page_title);
  const publisherLabel = webBundlePublisherLabel(status);
  const isOfficial = status.provenance === "official_signed";
  const isThirdParty = status.provenance === "third_party_signed";
  const publisherPillTone = isOfficial ? "green" : isThirdParty ? "outline" : status.publisher.verified ? "green" : "orange";
  const publisherIcon = isOfficial ? "check" : isThirdParty ? "shield" : status.publisher.verified ? "check" : "warning";
  const checkSummary = codeCheckBadge(status.static_findings.length, maxSeverity);

  const handleReviewWithAgent = () => {
    openNewAgent({
      prompt: buildWebBundleReviewPrompt(status),
      ...(status.package_dir ? { cwd: status.package_dir } : {}),
    });
  };

  return (
    <section
      className="mx-auto w-full max-w-[680px] overflow-hidden rounded-card bg-surface shadow-card"
      data-extension-web-risk-card=""
      data-risk-state={status.state}
      data-extension-id={status.extension_id}
      data-page-id={status.page_id}
    >
      {/* Native identity header */}
      <div className="flex flex-wrap items-center gap-3 border-b border-line px-4 py-4 sm:px-5">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-control bg-field text-ink-2">
          <NavPageIcon
            icon={navIcon(status.icon)}
            navIconUrl={status.nav_icon_url}
            manager={manager}
            size={16}
            templateSize={17}
          />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
            <h2 className="min-w-0 truncate text-card-title font-semibold text-ink">{status.page_title}</h2>
            {subtitle && <span className="truncate text-label text-ink-3">{subtitle}</span>}
            {status.extension_version && (
              <span className="text-submeta text-ink-3 tabular-nums" data-extension-version={status.extension_version}>
                v{status.extension_version}
              </span>
            )}
          </div>
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
            <Pill tone={publisherPillTone} wrap>
              <span className="inline-flex items-center gap-1" data-publisher-verified={status.publisher.verified ? "true" : "false"}>
                <Icon name={publisherIcon} size={11} stroke={2.2} className="shrink-0" />
                <span>{publisherLabel}</span>
              </span>
            </Pill>
            <Pill wrap>
              <span className="inline-flex items-center gap-1">
                <Icon name="lock" size={10.5} stroke={2.1} className="shrink-0" />
                <span>{t(status.tier === "static" ? "extensions-webbundle.sandbox_badge" : "extensions-webbundle.sandbox_badge_privileged")}</span>
              </span>
            </Pill>
          </div>
        </div>
        {status.revoked && <Pill tone="orange">{t("extensions-webbundle.state_disabled")}</Pill>}
      </div>

      <div className="flex flex-col gap-4 px-4 py-4 sm:px-5 sm:py-5">
        {/* Plain-language context explaining why confirmation is requested */}
        {status.upgraded && !status.revoked ? (
          <div className="rounded-control border border-line bg-orange-tint px-3.5 py-3 text-tree-row leading-relaxed text-ink" data-upgrade-banner="">
            <div className="flex items-center gap-1.5 font-medium text-orange">
              <Icon name="warning" size={14} stroke={2.1} className="shrink-0" />
              <span>{t("extensions-webbundle.upgrade_suspended_title")}</span>
            </div>
            <p className="mt-1 text-label text-ink-2">{t("extensions-webbundle.upgrade_suspended_body")}</p>
          </div>
        ) : (
          <p
            className="text-meta leading-relaxed text-ink-2"
            data-risk-intro={status.revoked ? "revoked" : "first_open"}
          >
            {t(status.revoked ? "extensions-webbundle.intro_revoked" : "extensions-webbundle.intro_first_open")}
          </p>
        )}

        {/* User-oriented capability & risk hierarchy (deduplicated) */}
        <div className="flex flex-col gap-2" data-risk-summary="">
          <h3 className="text-label font-semibold text-ink-2">
            {t("extensions-webbundle.capabilities_heading")}
          </h3>
          <ul className="divide-y divide-line rounded-control bg-inset shadow-hairline">
            {actionGroups.destructive.length > 0 && (
              <li className="flex items-start gap-3 px-3.5 py-3" data-risk-tier="destructive">
                <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-control bg-danger-wash text-red">
                  <Icon name="warning" size={13} stroke={2.1} />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-tree-row font-medium text-ink">{t("extensions-webbundle.risk_destructive_title")}</p>
                  <p className="mt-0.5 text-label leading-relaxed text-ink-2">{t("extensions-webbundle.risk_destructive_body")}</p>
                  <p className="mt-1 wrap-anywhere font-mono text-submeta text-ink-3" data-risk-destructive="">
                    {actionGroups.destructive.join(", ")}
                  </p>
                </div>
              </li>
            )}

            {actionGroups.sensitive.length > 0 && (
              <li className="flex items-start gap-3 px-3.5 py-3" data-risk-tier="sensitive">
                <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-control bg-orange-tint text-orange">
                  <Icon name="lock" size={13} stroke={2.1} />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-tree-row font-medium text-ink">{t("extensions-webbundle.risk_sensitive_title")}</p>
                  <p className="mt-0.5 text-label leading-relaxed text-ink-2">{t("extensions-webbundle.risk_sensitive_body")}</p>
                  <p className="mt-1 wrap-anywhere font-mono text-submeta text-ink-3" data-risk-sensitive="">
                    {actionGroups.sensitive.join(", ")}
                  </p>
                </div>
              </li>
            )}

            {actionGroups.otherConfirm.length > 0 && (
              <li className="flex items-start gap-3 px-3.5 py-3" data-risk-tier="confirm">
                <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-control bg-surface text-ink-2 shadow-hairline">
                  <Icon name="shield" size={13} stroke={2.1} />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-tree-row font-medium text-ink">{t("extensions-webbundle.risk_confirm_title")}</p>
                  <p className="mt-0.5 text-label leading-relaxed text-ink-2">{t("extensions-webbundle.risk_confirm_body")}</p>
                  <p className="mt-1 wrap-anywhere font-mono text-submeta text-ink-3" data-risk-confirm="">
                    {actionGroups.otherConfirm.join(", ")}
                  </p>
                </div>
              </li>
            )}

            <li className="flex items-start gap-3 px-3.5 py-3" data-risk-tier="routine">
              <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-control bg-surface text-ink-2 shadow-hairline">
                <Icon name="shield-check" size={13} stroke={2.1} />
              </span>
              <div className="min-w-0 flex-1">
                <p className="text-tree-row font-medium text-ink">
                  {t(status.tier === "privileged" ? "extensions-webbundle.risk_routine_privileged_title" : "extensions-webbundle.risk_routine_static_title")}
                </p>
                <p className="mt-0.5 text-label leading-relaxed text-ink-2">
                  {t(status.tier === "privileged" ? "extensions-webbundle.risk_routine_privileged_body" : "extensions-webbundle.risk_routine_static_body")}
                </p>
              </div>
            </li>
          </ul>
        </div>

        {/* Restrained anti-phishing reminder */}
        <div
          className="flex items-start gap-2 rounded-control bg-inset px-3 py-2.5 text-label leading-relaxed text-ink-2 shadow-hairline"
          role="note"
          data-anti-phishing-notice=""
        >
          <Icon name="shieldAlert" size={13.5} stroke={2} className="mt-0.5 shrink-0 text-ink-3" />
          <p className="min-w-0 flex-1">{t("extensions-webbundle.anti_phishing_notice")}</p>
        </div>

        {/* Primary / secondary / quiet action bar */}
        <div className="flex flex-wrap items-center gap-2">
          <Button
            tone="primary"
            icon="check"
            className="min-h-11"
            busy={authorizing || revoking}
            disabled={status.state !== "reviewed_pending_owner" || authorizing || revoking}
            testId="ext-web-authorize-btn"
            onClick={onAuthorize}
          >
            {revoking ? t("extensions-webbundle.revoking") : authorizing ? t("extensions-webbundle.authorizing_cta")
              : t(status.revoked ? "extensions-webbundle.reenable_cta" : "extensions-webbundle.authorize_cta")}
          </Button>
          <Button
            tone="secondary"
            icon="agent"
            className="min-h-11"
            testId="ext-web-review-agent-btn"
            onClick={handleReviewWithAgent}
          >
            {t("extensions-webbundle.review_agent_cta")}
          </Button>
          {status.fallback_ui && onSwitchToFallback && (
            <Button tone="quiet" icon="arrowRight" testId="ext-web-fallback-btn" onClick={onSwitchToFallback} className="min-h-11 sm:ml-auto">
              {t("extensions-webbundle.open_standard_view")}
            </Button>
          )}
        </div>

        {error && (
          <p className="rounded-control bg-red-tint px-3 py-2 text-label text-red shadow-hairline" role="alert">
            {error}
          </p>
        )}

        {/* Collapsible Technical Details (auto-expands only on high/critical code warnings) */}
        <div className="rounded-control border border-line">
          <button
            type="button"
            aria-expanded={techOpen}
            aria-controls={techPanelId}
            data-testid="ext-web-tech-toggle"
            onClick={() => setTechOpen((open) => !open)}
            className="flex min-h-11 w-full flex-wrap items-center gap-2 px-3.5 py-2.5 text-left text-tree-row font-medium text-ink transition-colors hover:bg-hover"
          >
            <Icon
              name="chevron"
              size={13}
              stroke={2.1}
              className={cx("shrink-0 text-ink-3 transition-transform duration-150", !techOpen && "-rotate-90")}
            />
            <span className="flex-auto">{t("extensions-webbundle.tech_details_title")}</span>
            <Pill tone={checkSummary.tone}>{checkSummary.label}</Pill>
            {fileSummary.added > 0 && <Pill tone="green">{t("extensions-webbundle.diff_summary_added", { count: fileSummary.added })}</Pill>}
            {fileSummary.modified > 0 && <Pill tone="orange">{t("extensions-webbundle.diff_summary_modified", { count: fileSummary.modified })}</Pill>}
            {fileSummary.removed > 0 && <Pill tone="red">{t("extensions-webbundle.diff_summary_removed", { count: fileSummary.removed })}</Pill>}
            <span className="text-submeta font-normal text-ink-3 tabular-nums">
              {t("extensions-webbundle.files_summary", { count: fileSummary.totalFiles, size: formatByteSize(fileSummary.totalBytes) })}
            </span>
          </button>

          <Collapse open={techOpen}>
            <div id={techPanelId} className="flex flex-col gap-4 border-t border-line px-3.5 py-3.5" data-tech-details-panel="">
              {/* Metadata & full action/query allowlist */}
              <dl className="grid grid-cols-1 gap-3 rounded-control bg-inset px-3 py-2.5 text-label shadow-hairline sm:grid-cols-2">
                <div className="min-w-0">
                  <dt className="text-submeta text-ink-3">{t("extensions-webbundle.tier_label")}</dt>
                  <dd className="mt-0.5 font-medium text-ink" data-bundle-tier={status.tier}>
                    {t(status.tier === "privileged" ? "extensions-webbundle.tier_privileged" : "extensions-webbundle.tier_static")}
                  </dd>
                </div>
                <div className="min-w-0">
                  <dt className="text-submeta text-ink-3">{t("extensions-webbundle.tech_extension_label")}</dt>
                  <dd className="mt-0.5 wrap-anywhere font-mono text-submeta text-ink-2 select-text">
                    {status.extension_id}/{status.page_id}
                    {status.extension_version ? ` · v${status.extension_version}` : ""}
                  </dd>
                </div>
                {status.package_dir && (
                  <div className="min-w-0 sm:col-span-2">
                    <dt className="text-submeta text-ink-3">{t("extensions-webbundle.tech_dir_label")}</dt>
                    <dd className="mt-0.5 wrap-anywhere font-mono text-submeta text-ink-2 select-text" data-package-dir="">
                      {status.package_dir}
                    </dd>
                  </div>
                )}
                <div className="min-w-0 sm:col-span-2">
                  <dt className="text-submeta text-ink-3">{t("extensions-webbundle.allowed_actions_label")}</dt>
                  <dd className="mt-0.5 wrap-anywhere font-mono text-submeta text-ink-2 select-text" data-allowed-actions="">
                    {status.allowed_actions.join(", ") || t("extensions-webbundle.allowed_actions_none")}
                  </dd>
                </div>
                {actionGroups.queries.length > 0 && (
                  <div className="min-w-0 sm:col-span-2">
                    <dt className="text-submeta text-ink-3">{t("extensions-webbundle.allowed_queries_label")}</dt>
                    <dd className="mt-0.5 wrap-anywhere font-mono text-submeta text-ink-2 select-text" data-allowed-queries="">
                      {actionGroups.queries.join(", ")}
                    </dd>
                  </div>
                )}
              </dl>

              {/* Neutralized code characteristic checks */}
              <div className="flex flex-col gap-2" data-static-scan-panel="">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h4 className="text-label font-medium text-ink">{t("extensions-webbundle.static_scan_title")}</h4>
                  <Pill tone={checkSummary.tone}>{checkSummary.label}</Pill>
                </div>
                {status.static_findings.length === 0 ? (
                  <p className="text-label text-ink-3">{t("extensions-webbundle.static_scan_empty")}</p>
                ) : (
                  <ul className="flex flex-col gap-1.5">
                    {status.static_findings.map((finding) => (
                      <li
                        key={finding.id}
                        className="flex flex-col gap-1 rounded-control bg-inset px-3 py-2 text-label shadow-hairline"
                        data-scan-finding={finding.code}
                      >
                        {(finding.severity || finding.code || finding.path) && (
                          <div className="flex flex-wrap items-center gap-1.5">
                            {finding.severity && <Pill tone={SEVERITY_TONE[finding.severity]}>{t(SEVERITY_KEY[finding.severity])}</Pill>}
                            {finding.code && <code className="font-mono text-submeta text-ink-2">{finding.code}</code>}
                            {finding.path && (
                              <span className="min-w-0 truncate font-mono text-submeta text-ink-3">
                                {finding.path}{finding.line ? `:${finding.line}` : ""}
                              </span>
                            )}
                          </div>
                        )}
                        <p className="leading-relaxed text-ink-2">{finding.summary}</p>
                      </li>
                    ))}
                  </ul>
                )}
              </div>

              {/* Verified file manifest & SHA-256 */}
              <div className="flex flex-col gap-2" data-bundle-files-panel="">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h4 className="text-label font-medium text-ink">{t("extensions-webbundle.files_title")}</h4>
                  <span className="text-submeta text-ink-3 tabular-nums">
                    {t("extensions-webbundle.files_summary", { count: fileSummary.totalFiles, size: formatByteSize(fileSummary.totalBytes) })}
                  </span>
                </div>
                {status.files.length === 0 ? (
                  <p className="text-label text-ink-3">{t("extensions-webbundle.files_empty")}</p>
                ) : (
                  <ul className="flex flex-col gap-1.5">
                    {status.files.map((file) => {
                      const diffKind = file.diff && file.diff !== "unchanged" ? file.diff : null;
                      return (
                        <li
                          key={`${file.path}:${file.diff ?? "unchanged"}`}
                          className="flex flex-col gap-0.5 rounded-control bg-inset px-3 py-2 text-submeta shadow-hairline"
                          data-file-entry={file.path}
                          data-file-diff={file.diff ?? "unchanged"}
                        >
                          <div className="flex flex-wrap items-center gap-1.5">
                            <code className={cx("min-w-0 flex-1 truncate font-mono text-label text-ink", diffKind === "removed" && "line-through text-ink-3")}>
                              {file.path}
                            </code>
                            {diffKind && <Pill tone={DIFF_TONE[diffKind]}>{t(DIFF_KEY[diffKind])}</Pill>}
                            <span className="text-ink-3 tabular-nums">{formatByteSize(file.bytes)}</span>
                          </div>
                          <div className="font-mono text-submeta break-all text-ink-3 select-text">
                            {file.sha256}
                          </div>
                          {file.previous_sha256 && (
                            <div className="font-mono text-submeta break-all text-ink-3 select-text">
                              {t("extensions-webbundle.previous_sha", { sha: file.previous_sha256 })}
                            </div>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
            </div>
          </Collapse>
        </div>
      </div>
    </section>
  );
}
