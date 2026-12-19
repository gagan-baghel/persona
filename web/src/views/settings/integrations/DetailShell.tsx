// Unified capability-composed Integration Detail shell (integrations_v2, #17762 / Refs #14802).
// Shared framing (top navigation bar, owning assistant context, header card, read issues)
// and canonical capability mounting slots consumed by built-in services, extensions, standalone
// channels/connectors, and standalone push/subscription sources.
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { t } from "../../../i18n";
import { settingsTarget, type ChannelDetail } from "../../../lib/channels";
import { connectorBrand, type ConnectorTone } from "../../../lib/connectors";
import { ago } from "../../../lib/format";
import type { DecodedCapabilityOrigin } from "../../../lib/capabilities-catalog";
import type { IntegrationSectionKind } from "../../../lib/integrations-projection-wire";
import { useShownManager } from "../../../lib/manager-choice";
import { managerOf, useRoster } from "../../../lib/managers";
import { navigate } from "../../../lib/router";
import { ownedAssistant } from "../../../lib/scoped-assistant-api";
import { subscriptionsHref, type SubscriptionCounts, type SubscriptionsScope } from "../../../lib/subscriptions";
import { Button, cx, IconButton } from "../../../ui/atoms";
import { BrandMark } from "../../../ui/BrandMark";
import { ChannelMark } from "../../../ui/ChannelMark";
import { Icon } from "../../../ui/icons";
import { countsText } from "../../subscriptions/SubscriptionsEntry";
import { settingsHref } from "../../../lib/settings-href";
import { Group, Row, SettingsHint } from "../SettingsParts";
import type { IntegrationSectionId } from "./model";
import { CrossAssistantBanner, IntegrationHero, ReadOnlyBanner, SectionHeading } from "./primitives";
import { IntegrationReadProblem, type IntegrationDetailModel } from "./detailModel";
import {
  BrowserDisplayRow, FeatureContributionsRow, ModuleLifecycleManagementRow, ModuleRestartStrip,
  resolveWebModuleDescriptor, useDetailModuleLifecycle,
} from "./ModuleLifecycleControls";
import { builtinModuleIcon } from "./projectedCatalog";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";

const CONN_DOT: Record<ConnectorTone, string> = {
  green: "bg-green",
  orange: "bg-orange",
  red: "bg-red",
  idle: "bg-line-strong",
};

export interface IntegrationDetailSlots {
  connection?: ReactNode;
  channel?: ReactNode;
  inbox?: ReactNode;
  externalSources?: ReactNode;
  extensionSettings?: ReactNode;
  informationAccess?: ReactNode;
  lifecycle?: ReactNode;
  danger?: ReactNode;
}

export type IntegrationOrderedSlot = "connection" | "channel" | "inbox" | "externalSources" | "extensionSettings";

const DEFAULT_SLOT_ORDER: readonly IntegrationOrderedSlot[] = [
  "connection",
  "channel",
  "inbox",
  "externalSources",
  "extensionSettings",
];

const IntegrationDetailCloseContext = createContext<(() => void) | undefined>(undefined);
const IntegrationDetailBackLabelContext = createContext<string | undefined>(undefined);

/** Reads the inherited detail Back button label supplied by an outer Integrations host. */
export function useIntegrationDetailBackLabel(): string | undefined {
  return useContext(IntegrationDetailBackLabelContext);
}

/** Supplies a split-pane close handler and optional Back label to any nested IntegrationDetailShell without threading props through built-in details. */
export function IntegrationDetailCloseProvider({
  onClose,
  backLabel,
  children,
}: {
  onClose?: () => void;
  backLabel?: string;
  children: ReactNode;
}) {
  const inheritedClose = useContext(IntegrationDetailCloseContext);
  const inheritedBackLabel = useContext(IntegrationDetailBackLabelContext);
  const closeValue = onClose ?? inheritedClose;
  const backLabelValue = backLabel ?? inheritedBackLabel;
  return (
    <IntegrationDetailCloseContext.Provider value={closeValue}>
      <IntegrationDetailBackLabelContext.Provider value={backLabelValue}>
        {children}
      </IntegrationDetailBackLabelContext.Provider>
    </IntegrationDetailCloseContext.Provider>
  );
}

export interface IntegrationDetailShellProps {
  id: string;
  kind: "builtin" | "extension" | "source";
  resourceKey: string;
  manager: string;
  onBack?: () => void;
  backLabel?: string;
  /** Optional desktop split-pane close action (renders an explicit ✕ button in the detail bar). */
  onClose?: () => void;
  onSwitchAssistant?: () => void;
  onRefresh?: () => void;
  refreshDisabled?: boolean;
  mark?: ReactNode;
  title?: string;
  badge?: string;
  status?: ReactNode;
  headerLoading?: boolean;
  headerBody?: ReactNode;
  heroControl?: ReactNode;
  heroActionStrip?: ReactNode;
  heroActionTone?: "neutral" | "caution" | "danger";
  readOnlyNotice?: ReactNode;
  readOnlyAction?: ReactNode;
  hideHeaderCard?: boolean;
  model?: IntegrationDetailModel;
  /** When true, the caller already renders module lifecycle & restart controls inside L1 Hero. */
  moduleLifecycleInHero?: boolean;
  /** When true, expand Feature Contributions by default (used on compact standalone module details). */
  contributionsDefaultOpen?: boolean;
  banner?: ReactNode;
  slots: IntegrationDetailSlots;
  /** Optional custom slot ordering for dynamic priority (e.g. GitHub connected vs disconnected). */
  slotOrder?: readonly IntegrationOrderedSlot[];
  /** Optional per-section heading overrides; pass `""` for `management` to omit the outer heading above a standalone DangerZone. */
  sectionTitles?: Partial<Record<IntegrationSectionId, string>>;
  footer?: ReactNode;
  dialogs?: ReactNode;
}

/** Derives a consistent origin pill label from server projection origin or legacy item metadata. */
export function originBadgeLabel(
  origin: DecodedCapabilityOrigin | undefined,
  kind: "builtin" | "extension" | "source",
  options?: { builtinExtension?: boolean; subscription?: boolean },
): string | undefined {
  if (origin) {
    switch (origin) {
      case "builtin_module":
      case "builtin_service":
      case "builtin_extension":
        return t("settings-integrations.builtin_badge");
      case "installed_extension":
      case "configured_extension":
        return t("settings-integrations.extension_badge");
      case "standalone_channel":
        return t("settings-integrations.cap_channels");
      case "standalone_connector":
        return t("settings-integrations.cap_data");
      case "standalone_push_source":
        return t("settings-integrations.push_source_badge");
      case "standalone_subscription":
        return t("subscriptions.row");
    }
  }
  if (kind === "extension") {
    return t(options?.builtinExtension ? "settings-integrations.builtin_badge" : "settings-integrations.extension_badge");
  }
  if (kind === "source") {
    return t(options?.subscription ? "subscriptions.row" : "settings-integrations.push_source_badge");
  }
  return t("settings-integrations.builtin_badge");
}

function SectionBlock({
  id,
  slot,
  title,
  children,
}: {
  id: IntegrationSectionId;
  slot: IntegrationSectionKind;
  title: string;
  children: ReactNode;
}) {
  return (
    <section data-integration-section={id} data-integration-slot={slot} aria-label={title} className="mb-6">
      <SectionHeading title={title} />
      {children}
    </section>
  );
}

/**
 * Capability-composed detail container shell.
 * Enforces L1-L4 attention hierarchy, one consistent header, cross-assistant/read-only framing,
 * and canonical capability slot order:
 *   1. connection
 *   2. conversation_and_push (channel)
 *   3. inbox_and_sync (inbox)
 *   4. external_sources (ConnectorExternalSourceSettings — always after Inbox & Sync)
 *   5. extension_configuration (extension-settings)
 *   6. information_access (ExtensionInfoAccess — folded into L4 maintenance card)
 *   7. lifecycle & danger (L4 maintenance card + bottom DangerZone)
 */
export function IntegrationDetailShell({
  id,
  kind,
  resourceKey,
  manager,
  onBack,
  backLabel,
  onClose,
  onSwitchAssistant,
  onRefresh,
  refreshDisabled = false,
  mark,
  title,
  badge,
  status,
  headerLoading = false,
  headerBody,
  heroControl,
  heroActionStrip,
  heroActionTone,
  readOnlyNotice,
  readOnlyAction,
  hideHeaderCard = false,
  model,
  moduleLifecycleInHero = false,
  contributionsDefaultOpen = false,
  banner,
  slots,
  slotOrder = DEFAULT_SLOT_ORDER,
  sectionTitles,
  footer,
  dialogs,
}: IntegrationDetailShellProps) {
  const roster = useRoster();
  const shown = useShownManager();
  const contextClose = useContext(IntegrationDetailCloseContext);
  const contextBackLabel = useContext(IntegrationDetailBackLabelContext);
  const closeHandler = onClose ?? contextClose;
  const resolvedBackLabel = backLabel ?? contextBackLabel ?? t("settings-integrations.back");
  const crossAssistant = manager !== shown;
  const ownerName = managerOf(roster, manager)?.name ?? manager;
  const headerActions = (onRefresh || closeHandler) ? (
    <>
      {onRefresh && (
        <IconButton
          icon="retry"
          label={t("settings-integrations.refresh")}
          onClick={onRefresh}
          disabled={refreshDisabled}
        />
      )}
      {closeHandler && (
        <span data-integration-detail-close className="inline-flex">
          <IconButton
            icon="x"
            label={t("settings-integrations.close_detail")}
            onClick={closeHandler}
          />
        </span>
      )}
    </>
  ) : undefined;
  // Fold refresh and split-pane close into the Hero header; only render the top bar for single-column Back or headerless panes.
  const showTopBar = Boolean(onBack || (hideHeaderCard && headerActions));
  const lifecycleCtl = useDetailModuleLifecycle(manager, model);
  const webModuleDescriptor = resolveWebModuleDescriptor(model);
  const showShellModuleLifecycle = Boolean(!moduleLifecycleInHero && lifecycleCtl.lifecycle);
  const showShellContributions = Boolean(model?.contributions?.length);
  const showBrowserDisplay = Boolean(webModuleDescriptor);
  const hasManagementCard = Boolean(
    slots.informationAccess ||
    slots.lifecycle ||
    showShellModuleLifecycle ||
    showShellContributions ||
    showBrowserDisplay,
  );
  const hasManagement = Boolean(hasManagementCard || slots.danger);
  const defaultManagementTitle = kind === "extension"
    ? t("settings-integrations.section_management")
    : t("settings-integrations.section_capability_management");
  const managementTitle = sectionTitles?.management !== undefined
    ? (sectionTitles.management === "" && (showShellModuleLifecycle || showShellContributions || showBrowserDisplay)
        ? defaultManagementTitle
        : sectionTitles.management)
    : kind === "builtin" && !hasManagementCard
      ? ""
      : defaultManagementTitle;

  const renderOrderedSlot = (slotKey: IntegrationOrderedSlot) => {
    switch (slotKey) {
      case "connection":
        return slots.connection ? (
          <SectionBlock
            key="connection"
            id="connection"
            slot="connection"
            title={sectionTitles?.connection ?? t("settings-integrations.section_connection")}
          >
            {slots.connection}
          </SectionBlock>
        ) : null;
      case "channel":
        return slots.channel ? (
          <SectionBlock
            key="channel"
            id="channel"
            slot="conversation_and_push"
            title={sectionTitles?.channel ?? t("settings-integrations.section_channel")}
          >
            {slots.channel}
          </SectionBlock>
        ) : null;
      case "inbox":
        return slots.inbox ? (
          <SectionBlock
            key="inbox"
            id="inbox"
            slot="inbox_and_sync"
            title={sectionTitles?.inbox ?? t("settings-integrations.section_inbox")}
          >
            {slots.inbox}
          </SectionBlock>
        ) : null;
      case "externalSources":
        return slots.externalSources ? (
          <div key="externalSources" data-integration-slot="external_sources">
            {slots.externalSources}
          </div>
        ) : null;
      case "extensionSettings":
        return slots.extensionSettings ? (
          <SectionBlock
            key="extensionSettings"
            id="extension-settings"
            slot="extension_configuration"
            title={sectionTitles?.["extension-settings"] ?? t("settings-integrations.section_extension_settings")}
          >
            {slots.extensionSettings}
          </SectionBlock>
        ) : null;
    }
  };

  return (
    <div
      data-integration-detail={id}
      data-integration-kind={kind}
      data-integration-resource={resourceKey}
    >
      {showTopBar && (
        <div data-integration-detail-bar className="mb-3 flex flex-wrap items-center gap-2">
          {onBack && (
            <Button tone="quiet" icon="chevronLeft" onClick={onBack} className="touch-hit -ml-2 whitespace-nowrap">
              {resolvedBackLabel}
            </Button>
          )}
          {hideHeaderCard && headerActions && (
            <>
              <span className="flex-1" />
              {headerActions}
            </>
          )}
        </div>
      )}

      {crossAssistant && manager && (
        <CrossAssistantBanner
          manager={manager}
          ownerName={ownerName}
          onSwitchAssistant={onSwitchAssistant}
        />
      )}

      {!hideHeaderCard && (
        <IntegrationHero
          mark={mark}
          title={title}
          badge={badge}
          status={status}
          loading={headerLoading}
          control={heroControl}
          actions={headerActions}
          body={headerBody}
          actionStrip={heroActionStrip}
          actionTone={heroActionTone}
        />
      )}

      {!moduleLifecycleInHero && <ModuleRestartStrip ctl={lifecycleCtl} standalone />}

      {readOnlyNotice && <ReadOnlyBanner reason={readOnlyNotice} action={readOnlyAction} />}

      {model?.issue && <IntegrationReadProblem {...model.issue} retry={model.refresh} busy={model.loading} />}
      {banner}

      {slotOrder.map(renderOrderedSlot)}

      {hasManagement && (
        <section
          data-integration-section="management"
          aria-label={managementTitle || defaultManagementTitle}
          className="mb-6"
        >
          {managementTitle && <SectionHeading title={managementTitle} />}
          {hasManagementCard && (
            <div data-integration-maintenance>
              <Group>
                {slots.informationAccess && (
                  <div data-integration-slot="information_access" className="divide-y divide-line empty:hidden">
                    {slots.informationAccess}
                  </div>
                )}
                {showShellModuleLifecycle && (
                  <div data-integration-slot="module_lifecycle" className="divide-y divide-line empty:hidden">
                    <ModuleLifecycleManagementRow ctl={lifecycleCtl} />
                  </div>
                )}
                {showShellContributions && (
                  <div data-integration-slot="contributions" className="divide-y divide-line empty:hidden">
                    <FeatureContributionsRow
                      contributions={model?.contributions}
                      inactive={Boolean(model?.moduleOff || (lifecycleCtl.lifecycle && !lifecycleCtl.lifecycle.loaded))}
                      defaultOpen={contributionsDefaultOpen}
                    />
                  </div>
                )}
                {slots.lifecycle && (
                  <div data-integration-slot="lifecycle" className="divide-y divide-line empty:hidden">
                    {slots.lifecycle}
                  </div>
                )}
                {showBrowserDisplay && webModuleDescriptor && (
                  <div data-integration-slot="browser_display" className="divide-y divide-line empty:hidden">
                    <BrowserDisplayRow descriptor={webModuleDescriptor} />
                  </div>
                )}
              </Group>
            </div>
          )}
          {slots.danger}
        </section>
      )}

      {footer}
      {dialogs}
    </div>
  );
}

export function LastChannelEvent({ detail }: { detail: ChannelDetail | null }) {
  return detail?.last_event_at
    ? <span className="shrink-0">{t("settings-channels.last_event", { when: ago(detail.last_event_at) })}</span>
    : null;
}

export function IntegrationStatus({ status, channel }: { status: IntegrationDetailModel["status"]; channel?: ChannelDetail | null }) {
  if (!status) return null;
  return (
    <>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", CONN_DOT[status.tone])} />
      <span className="truncate">{status.text}</span>
      <LastChannelEvent detail={channel ?? null} />
    </>
  );
}

export function ConnectorReadError({ error, onRetry, loading = false }: { error: string; onRetry?: () => void; loading?: boolean }) {
  return (
    <Group>
      <SettingsHint alert>{t("settings-integrations.connector_unavailable", { error })}</SettingsHint>
      {onRetry && (
        <div className="px-4 py-2.5">
          <Button tone="secondary" icon="retry" className="touch-hit" onClick={onRetry} busy={loading}>
            {t("settings-hubconnector.recheck")}
          </Button>
        </div>
      )}
    </Group>
  );
}

export function BuiltinMark({ id, channel, moduleId, muted = false }: { id: string; channel?: ChannelDetail | null; moduleId?: string; muted?: boolean }) {
  if (channel) return <ChannelMark c={channel} size={44} />;
  const brand = connectorBrand(id === "feishu-bot" ? "lark" : id);
  if (brand) {
    return (
      <span className={cx("flex size-11 shrink-0 items-center justify-center rounded-card bg-surface shadow-hairline", muted && "opacity-60")}>
        <BrandMark brand={brand} size={44} fit="tile" />
      </span>
    );
  }
  const icon = moduleId
    ? builtinModuleIcon(moduleId)
    : id === "mail" ? "mail" : id === "imessage" || id === "lark" ? "chat" : id === "feishu-bot" ? "send" : "link";
  return (
    <span
      className={cx(
        "flex size-11 shrink-0 items-center justify-center rounded-card",
        muted ? "bg-inset text-ink-3 shadow-hairline" : "bg-accent-tint text-accent-ink",
      )}
    >
      <Icon name={icon} size={20} />
    </span>
  );
}

// Use the same summary for the row and its section so a subscription-only section needs one read.
export function IntegrationSubscriptionsRow({ counts, scope, onOpen }: {
  counts: SubscriptionCounts;
  scope: NonNullable<SubscriptionsScope>;
  onOpen?: (state: string) => void;
}) {
  return (
    <Row
      icon="loop"
      label={t("subscriptions.row")}
      hint={countsText(counts)}
      onClick={() => (onOpen ? onOpen(JSON.stringify(scope)) : navigate(subscriptionsHref(scope)))}
    />
  );
}

export function IntegrationSubscriptions(props: {
  counts: SubscriptionCounts;
  scope: NonNullable<SubscriptionsScope>;
  onOpen?: (state: string) => void;
}) {
  return (
    <Group>
      <IntegrationSubscriptionsRow {...props} />
    </Group>
  );
}

export function openSettingsTarget(
  url: string,
  manager: string,
  onSettings?: (url: string, manager?: string) => void,
) {
  if (onSettings) {
    onSettings(url, manager);
    return;
  }
  if (url.startsWith("/settings?")) return navigate(url);
  const parsed = settingsTarget(url);
  if (!parsed) return;
  navigate(settingsHref(parsed.tab, parsed.sub, false, manager) + (parsed.anchor ? `#${parsed.anchor}` : ""));
}

export function isGitHubIntegration(id: string, connectorIds: readonly string[] = [], repoProviders?: readonly string[]): boolean {
  return id === "github" || connectorIds.includes("github") || (repoProviders?.includes("github") ?? false);
}

export function SavedRepositoriesRow({ manager, onSettings }: { manager: string; onSettings?: (url: string, manager?: string) => void }) {
  const { client } = useScopedAssistant(ownedAssistant(manager), "assistant-settings", "repositories");
  const [count, setCount] = useState<number | null>(null);
  useEffect(() => {
    let alive = true;
    client.read<{ repositories?: unknown[] }>("/assistant/repositories")
      .then((res) => {
        if (alive && Array.isArray(res?.repositories)) setCount(res.repositories.length);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client]);

  return (
    <Row
      anchor="saved-repositories-shortcut"
      icon="git"
      label={t("settings-integrations.saved_repositories_title")}
      hint={t("settings-integrations.saved_repositories_hint")}
      wrapHint
      onClick={() => openSettingsTarget("settings/persona#repositories", manager, onSettings)}
    >
      {count !== null ? (
        <span className="tabular-nums">
          {count === 0
            ? t("settings-integrations.saved_repositories_empty")
            : t("settings-integrations.saved_repositories_count", { count })}
        </span>
      ) : undefined}
    </Row>
  );
}

export function SavedRepositoriesShortcut(props: Parameters<typeof SavedRepositoriesRow>[0]) {
  return (
    <Group anchor="integration-saved-repositories">
      <SavedRepositoriesRow {...props} />
    </Group>
  );
}

export function KnowledgeScopeRow({ manager, onSettings }: { manager: string; onSettings?: (url: string, manager?: string) => void }) {
  return (
    <Row
      anchor="knowledge-scope-shortcut"
      icon="filter"
      label={t("settings-integrations.knowledge_scope_title")}
      hint={t("settings-integrations.knowledge_scope_hint")}
      wrapHint
      onClick={() => openSettingsTarget("settings/knowledge#knowledge-items", manager, onSettings)}
    />
  );
}

export function KnowledgeScopeShortcut(props: Parameters<typeof KnowledgeScopeRow>[0]) {
  return (
    <Group anchor="integration-knowledge-scope">
      <KnowledgeScopeRow {...props} />
    </Group>
  );
}
