// Shared declarative L1-L4 detail primitives for unified Integrations & Extensions (integrations_v2, #18077).
// Kept strictly inside the lazy integrations chunk with existing design-system tokens so first-screen cost stays 0 B.
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { t } from "../../../i18n";
import { Button, Collapse, cx, Pill, Spinner } from "../../../ui/atoms";
import { Icon, type IconName } from "../../../ui/icons";
import { OwnerMark } from "../OwnerMark";
import { Group } from "../SettingsParts";

export const INSET_BANNER_CLASS = "flex flex-wrap items-center rounded-card bg-inset px-4 py-2.5 shadow-hairline";

export type DisclosureTone = "default" | "caution" | "danger" | "positive";

const DISCLOSURE_ICON_TONE: Record<DisclosureTone, string> = {
  default: "bg-inset text-ink-2",
  caution: "bg-orange-tint text-orange",
  danger: "bg-red-tint text-red",
  positive: "bg-green-tint text-green",
};

const DISCLOSURE_SUMMARY_TONE: Record<DisclosureTone, string> = {
  default: "text-ink-3",
  caution: "text-orange",
  danger: "text-red",
  positive: "text-green",
};

const HERO_ACTION_TONE: Record<"neutral" | "caution" | "danger", string> = {
  neutral: "bg-inset",
  caution: "bg-orange-tint",
  danger: "bg-red-tint",
};

export interface IntegrationHeroProps {
  mark?: ReactNode;
  title?: string;
  badge?: string;
  /** Concise single-line health, account, sync, or no-setup status summary. */
  status?: ReactNode;
  loading?: boolean;
  /** Primary top-right control (for example, the extension master enable switch). */
  control?: ReactNode;
  /** Compact icon actions (refresh, split-pane close) placed at the trailing edge of the hero header. */
  actions?: ReactNode;
  /** Optional descriptive body rendered beneath the identity row. */
  body?: ReactNode;
  /** Conditional action or status strip (missing setup, sign-in CTA, disabled note, or error). */
  actionStrip?: ReactNode;
  actionTone?: "neutral" | "caution" | "danger";
}

/** L1 identity, live health summary, primary top-right control, and conditional action strip. */
export function IntegrationHero({
  mark,
  title,
  badge,
  status,
  loading = false,
  control,
  actions,
  body,
  actionStrip,
  actionTone = "neutral",
}: IntegrationHeroProps) {
  return (
    <div data-integration-hero>
      <Group>
        <div className="flex items-center gap-3 px-4 py-3.5">
          {mark}
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-center gap-2">
              {title && <h1 className="truncate text-card-title font-semibold text-ink">{title}</h1>}
              {badge && <Pill>{badge}</Pill>}
            </div>
            {status && (
              <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-label text-ink-3">
                {status}
              </div>
            )}
          </div>
          {(loading || control || actions) && (
            <div className="flex shrink-0 items-center gap-1.5">
              {loading && <Spinner />}
              {control && <div data-integration-hero-control>{control}</div>}
              {actions && <div data-integration-hero-header-actions className="flex shrink-0 items-center gap-1">{actions}</div>}
            </div>
          )}
        </div>
        {body && (
          <div className="flex flex-col gap-1.5 px-4 py-3">
            {body}
          </div>
        )}
        {actionStrip && (
          <div
            data-integration-hero-actions
            className={cx("flex flex-col gap-2 px-4 py-2.5", HERO_ACTION_TONE[actionTone])}
          >
            {actionStrip}
          </div>
        )}
      </Group>
    </div>
  );
}

/** Unified L2/L3/L4 section heading with clear visual separation above Group sub-titles. */
export function SectionHeading({
  title,
  right,
  className,
}: {
  title: string;
  right?: ReactNode;
  className?: string;
}) {
  return (
    <div className={cx("mb-2.5 flex items-center gap-2 px-1", className)}>
      <h2 className="min-w-0 flex-1 text-meta font-semibold text-ink">{title}</h2>
      {right}
    </div>
  );
}

export interface DisclosureRowProps {
  icon?: IconName;
  title: ReactNode;
  summary?: ReactNode;
  badge?: ReactNode;
  tone?: DisclosureTone;
  open?: boolean;
  defaultOpen?: boolean;
  /** Automatically expands once when transitioning to true (e.g. sandbox block, available update, conflict). */
  autoOpen?: boolean;
  onToggle?: (next: boolean) => void;
  /** Unmount body while folded. Defaults to false so live summaries and deep links keep working. */
  lazy?: boolean;
  anchor?: string;
  testId?: string;
  children: ReactNode;
}

/** Compact expandable row designed to sit directly inside a grouped maintenance or settings card. */
export function DisclosureRow({
  icon,
  title,
  summary,
  badge,
  tone = "default",
  open: controlledOpen,
  defaultOpen = false,
  autoOpen = false,
  onToggle,
  lazy = false,
  anchor,
  testId,
  children,
}: DisclosureRowProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen || autoOpen);
  const prevAutoOpen = useRef(autoOpen);
  const controlled = controlledOpen !== undefined;
  const isOpen = controlled ? controlledOpen : uncontrolledOpen;
  const contentId = useId();

  useEffect(() => {
    if (autoOpen && !prevAutoOpen.current) {
      if (controlled) onToggle?.(true);
      else setUncontrolledOpen(true);
    }
    prevAutoOpen.current = autoOpen;
  }, [autoOpen, controlled, onToggle]);

  const toggle = () => {
    const next = !isOpen;
    if (!controlled) setUncontrolledOpen(next);
    onToggle?.(next);
  };

  return (
    <div data-disclosure-row={anchor} data-testid={testId}>
      <button
        type="button"
        aria-expanded={isOpen}
        aria-controls={contentId}
        onClick={toggle}
        className="flex w-full items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-hover pointer-coarse:min-h-11"
      >
        {icon && (
          <span
            className={cx(
              "flex size-7 shrink-0 items-center justify-center rounded-control shadow-hairline",
              DISCLOSURE_ICON_TONE[tone],
            )}
          >
            <Icon name={icon} size={14} />
          </span>
        )}
        <span className="min-w-0 flex-1">
          <span className="block truncate text-meta text-ink">{title}</span>
          {summary && (
            <span className={cx("mt-0.5 block truncate text-submeta", DISCLOSURE_SUMMARY_TONE[tone])}>
              {summary}
            </span>
          )}
        </span>
        {badge && <span className="shrink-0">{badge}</span>}
        <Icon
          name="chevron"
          size={12}
          stroke={2}
          className="shrink-0 text-ink-3 transition-transform duration-150"
          style={{ transform: isOpen ? "none" : "rotate(-90deg)" }}
        />
      </button>
      <Collapse open={isOpen} lazy={lazy}>
        <div id={contentId} data-disclosure-content={anchor} className="border-t border-line bg-inset">
          {children}
        </div>
      </Collapse>
    </div>
  );
}

/** Bottom-aligned destructive actions zone, visually isolated from daily toggles. */
export function DangerZone({
  title,
  footer,
  children,
}: {
  title?: string;
  footer?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section data-integration-danger>
      <div className="mb-1.5 flex items-end gap-2 px-1">
        <h3 className="flex-1 text-label font-medium text-red">{title ?? t("settings-extensions.danger_title")}</h3>
      </div>
      <Group footer={footer}>{children}</Group>
    </section>
  );
}

/** Cross-assistant context strip placed directly above L1 Hero when viewing another assistant's integration. */
export function CrossAssistantBanner({
  manager,
  ownerName,
  onSwitchAssistant,
  switchTestId = "integration-detail-switch-assistant",
}: {
  manager: string;
  ownerName: string;
  onSwitchAssistant?: () => void;
  switchTestId?: string;
}) {
  return (
    <div
      data-integration-cross-assistant={manager}
      className={cx("mb-3 justify-between gap-2", INSET_BANNER_CLASS)}
    >
      <OwnerMark manager={manager} />
      {onSwitchAssistant && ownerName && (
        <Button
          tone="secondary"
          size="sm"
          className="touch-hit shrink-0 whitespace-nowrap"
          testId={switchTestId}
          onClick={onSwitchAssistant}
        >
          {t("settings-integrations.switch_assistant_integrations", { name: ownerName })}
        </Button>
      )}
    </div>
  );
}

/** Single quiet read-only explanation strip placed once beneath L1 Hero instead of repeating empty read-only cards. */
export function ReadOnlyBanner({
  reason,
  action,
}: {
  reason: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div
      data-integration-readonly-banner
      className={cx("mb-6 gap-2.5", INSET_BANNER_CLASS)}
    >
      <Icon name="info" size={14} className="shrink-0 text-ink-3" />
      <div className="min-w-0 flex-1 text-label leading-relaxed text-ink-2">{reason}</div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
  );
}
