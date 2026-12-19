// Dedicated L1-L4 built-in service detail compositions for integrations_v2 (Phase 3 PR 4, #18077 / Refs #14802):
//   - PersonaAppDetail: Persona (`kind === "app"`) system built-in channel
//   - GitHubBuiltinDetail: GitHub connector with dynamic connected/disconnected L2 priority + bottom DangerZone
//   - MailBuiltinDetail: Mail accounts with Hero CTA, compact Inbox & Sync card, and L3 ConnectedWorkGroup
//   - LarkGatewayDetail: Lark gateway without duplicate status/refresh, L2 accounts/display/policy, L3 work, L4 folded USES
//   - LarkCLIIntegratedBanner: Gentle deep-link notice when opening standalone `connector:larkcli` alongside `feishu-bot`
import { useCallback, useEffect, useMemo, useState } from "react";
import { ModuleSettingsPage } from "../../../core/ModuleSettingsPage";
import { ConnectedWorkGroup, useExternalBindingSummary } from "../../../features/external-sources/ConnectedWorkGroup";
import { PolicySummaryGroup, PolicySummaryRow } from "../../../features/external-sources/PolicySummaryRow";
import { isExternalSourcesUnsupported } from "../../../features/external-sources/api";
import type { ChannelChoice } from "../../../features/external-sources/ChannelDefaultsDialog";
import { t } from "../../../i18n";
import { mailSummary, type MailAccount } from "../../../lib/agent-settings";
import { errorText } from "../../../lib/api";
import { capabilityText, channelStateText, settingsTarget, type ChannelDetail } from "../../../lib/channels";
import {
  connectorState, connectorTone, deleteConnectorArchive, deleteConnectorData, deletedLine,
  feedsFooter, githubAuth, githubMachineLine, githubMachineWarns, githubOptions, githubScopeAdvice,
  imessageAIFooter, isCalmConnectorNotice, isEnabled, isSignedIn, setConnector, setGitHubAuth,
  signsInHere, storesData, switchFooter, switchLabel, undescribed,
  type ConnectorTone, type GitHubAuth, type HubConnector,
} from "../../../lib/connectors";
import { ago } from "../../../lib/format";
import { integrationHref } from "../../../lib/settings-href";
import { accountTitle } from "../../../lib/lark-accounts";
import { ownedAssistant } from "../../../lib/scoped-assistant-api";
import { countsOf, useSubscriptionSummary } from "../../../lib/subscriptions";
import { Button, cx, Dialog, Loading, Spinner, toast } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { GitHubInbox, useActions } from "./ConnectorControls";
import { SignInSteps } from "./ConnectorSignIn";
import { Group, Row, SettingsHint, Switch } from "../SettingsParts";
import { useChannelController } from "./ChannelSection";
import { showHubSideNote } from "./ConnectorSection";
import {
  BuiltinMark, ConnectorReadError, IntegrationDetailShell, IntegrationSubscriptionsRow,
  KnowledgeScopeRow, KnowledgeScopeShortcut, LastChannelEvent, openSettingsTarget,
  originBadgeLabel, IntegrationStatus, SavedRepositoriesRow, type IntegrationDetailSlots,
} from "./DetailShell";
import type { IntegrationTarget } from "./model";
import { DangerZone, DisclosureRow, INSET_BANNER_CLASS, SectionHeading } from "./primitives";
import { withChannelAccess, type IntegrationDetailModel } from "./detailModel";
import { LARK_USES_COUNT, LarkGatewaySettings, LarkUsesRows, type LarkGatewaySnapshot } from "./LarkGatewaySettings";
import { Mail, MailInboxSwitch } from "./MailBridge";
import {
  ModuleRestartStrip, useBrowserModuleHidden, useDetailModuleLifecycle,
} from "./ModuleLifecycleControls";
import { useDetailConnectors } from "./useDetailConnectors";
import { useIMessageSettings } from "./useIMessageSettings";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";
import { ScopedVoiceMeetingsSettings } from "./VoiceMeetingsSettings";

const CONN_DOT: Record<ConnectorTone, string> = {
  green: "bg-green",
  orange: "bg-orange",
  red: "bg-red",
  idle: "bg-line-strong",
};

export interface BuiltinDetailCommonProps {
  resourceKey: string;
  target: Extract<IntegrationTarget, { kind: "builtin" }>;
  model: IntegrationDetailModel;
  manager: string;
  onBack?: () => void;
  onSwitchAssistant?: () => void;
  onSettings?: (url: string, manager?: string) => void;
  onOpenSources?: (state?: string, manager?: string) => void;
}

// ── 1. Persona (`kind === "app"` system built-in) ───────────────────────────────────────

export function PersonaAppDetail({
  resourceKey,
  target,
  model,
  manager,
  onBack,
  onSwitchAssistant,
  onSettings,
}: BuiltinDetailCommonProps) {
  const channelId = target.channelId ?? target.id;
  const channelCtl = withChannelAccess(useChannelController(channelId, manager), model);
  const d: ChannelDetail | null = channelCtl.detail;

  const refreshAll = () => {
    model.refresh();
    void channelCtl.load();
  };

  const title = target.name ?? d?.name ?? "Persona";
  const description = target.description ?? d?.description;
  const isError = d?.state === "error";

  const status = (
    <>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", isError ? "bg-red" : "bg-green")} />
      <span className="truncate">
        {isError
          ? channelStateText(d)
          : `${t("settings-integrations.status_default_available")} · ${t("settings-integrations.persona_auto_subtitle")}`}
      </span>
      <LastChannelEvent detail={d} />
    </>
  );

  const link = d?.settings_url ? settingsTarget(d.settings_url) : null;
  const selfLink = Boolean(link && !link.anchor && link.sub === target.id && link.tab === "connectors");
  const extraSettingsUrl = d?.settings_url && !selfLink && link ? d.settings_url : null;

  const hasRecent = Boolean(d && (d.waiting.answers > 0 || d.waiting.asks > 0 || (d.conversations?.length ?? 0) > 0));
  const caps = d ? capabilityText(d.capabilities) : [];
  const capSummary = d?.surfaces?.length
    ? d.surfaces.join(" · ")
    : t("settings-integrations.persona_capabilities_count", { count: caps.length });

  const slots: IntegrationDetailSlots = {
    externalSources: (
      <>
        <section
          data-persona-related-settings
          aria-label={t("settings-integrations.persona_related_settings")}
          className="mb-6"
        >
          <SectionHeading title={t("settings-integrations.persona_related_settings")} />
          <Group anchor="persona-related-settings">
            <Row
              anchor="persona-notifications"
              icon="bell"
              label={t("settings-integrations.persona_notifications_title")}
              hint={t("settings-integrations.persona_notifications_hint")}
              wrapHint
              onClick={() => openSettingsTarget("settings/notifications", manager, onSettings)}
            />
            <Row
              anchor="persona-devices"
              icon="key"
              label={t("settings-integrations.persona_devices_title")}
              hint={t("settings-integrations.persona_devices_hint")}
              wrapHint
              onClick={() => openSettingsTarget("settings/devices", manager, onSettings)}
            />
            {extraSettingsUrl && (
              <Row
                anchor="persona-more-settings"
                icon="gear"
                label={t("settings-channels.more_settings")}
                hint={t("settings-channels.settings_elsewhere")}
                wrapHint
                onClick={() => openSettingsTarget(extraSettingsUrl, manager, onSettings)}
              />
            )}
          </Group>
        </section>
        {hasRecent && d && (
          <section data-persona-recent aria-label={t("settings-integrations.persona_recent_title")} className="mb-6">
            <SectionHeading title={t("settings-integrations.persona_recent_title")} />
            <Group anchor="persona-recent">
              {(d.waiting.answers > 0 || d.waiting.asks > 0) && (
                <Row label={t("settings-channels.waiting")}>
                  {[
                    d.waiting.answers > 0 && t("settings-channels.waiting_answers", { count: d.waiting.answers }),
                    d.waiting.asks > 0 && t("settings-channels.waiting_asks", { count: d.waiting.asks }),
                  ].filter(Boolean).join(" · ")}
                </Row>
              )}
              {d.conversations?.map((cv) => (
                <Row
                  key={cv.session_id}
                  label={cv.title || t("settings-channels.a_chat")}
                  hint={t("settings-channels.chat_hint", { when: ago(cv.at) })}
                />
              ))}
            </Group>
          </section>
        )}
      </>
    ),

    lifecycle: d ? (
      <DisclosureRow
        anchor="persona-capabilities"
        icon="info"
        title={t("settings-integrations.persona_capabilities_title")}
        summary={capSummary}
      >
        <div className="divide-y divide-line">
          {caps.map((cap) => (
            <div key={cap} className="flex items-center gap-2 px-4 py-2 text-meta text-ink-2">
              <Icon name="check" size={12} stroke={2.2} className="shrink-0 text-ink-3" />
              <span>{cap}</span>
            </div>
          ))}
          {d.surfaces && d.surfaces.length > 0 && (
            <Row label={t("settings-channels.surfaces")}>{d.surfaces.join(t("settings-channels.list_separator"))}</Row>
          )}
        </div>
      </DisclosureRow>
    ) : channelCtl.loading ? (
      <div className="px-4 py-3"><Loading /></div>
    ) : undefined,
  };

  return (
    <IntegrationDetailShell
      id={target.id}
      kind="builtin"
      resourceKey={resourceKey}
      manager={manager}
      onBack={onBack}
      onSwitchAssistant={onSwitchAssistant}
      onRefresh={refreshAll}
      refreshDisabled={channelCtl.loading || model.loading}
      mark={<BuiltinMark id={target.id} channel={d} />}
      title={title}
      badge={originBadgeLabel(model.item?.origin, "builtin")}
      status={status}
      headerLoading={channelCtl.loading && !d}
      headerBody={description ? <p className="text-meta leading-relaxed text-ink-2">{description}</p> : undefined}
      heroActionStrip={isError && d?.error ? (
        <div role="alert" className="flex items-start gap-2 text-label text-red">
          <Icon name="info" size={14} className="mt-0.5 shrink-0" />
          <span className="min-w-0 break-words">{d.error}</span>
        </div>
      ) : undefined}
      heroActionTone={isError ? "danger" : undefined}
      banner={channelCtl.error ? (
        <Group>
          <SettingsHint alert>{t("settings-integrations.channel_unavailable", { error: channelCtl.error })}</SettingsHint>
        </Group>
      ) : undefined}
      model={model}
      slots={slots}
      sectionTitles={{
        management: "",
      }}
    />
  );
}

// ── 2. GitHub built-in connector ────────────────────────────────────────────────────────

export function GitHubBuiltinDetail({
  resourceKey,
  target,
  model,
  manager,
  onBack,
  onSwitchAssistant,
  onSettings,
  onOpenSources,
}: BuiltinDetailCommonProps) {
  const { client } = useScopedAssistant(ownedAssistant(manager), "connector", "github");
  const { connectors, loaded: connectorsLoaded, load: loadConnector, loading: connectorLoading, error: connectorReadError, onSaved } =
    useDetailConnectors(model.relatedIds("connection", "connector", ["github"]), manager, model.readConnectors);
  const connector: HubConnector | undefined = connectors[0];
  const connectorError = connectorReadError || (connectorsLoaded && !connector ? t("settings-hubconnector.not_on_hub") : "");

  const reloadFresh = useCallback(() => loadConnector({ fresh: true }), [loadConnector]);
  const actions = useActions(reloadFresh, client);

  const editConnection = model.canEdit("connection", "connector", "github");
  const editInbox = model.canEdit("inbox_and_sync", "connector", "github");
  const showExternalSources = model.canEdit("external_sources");

  const [auth, setAuth] = useState<GitHubAuth | null>(null);
  const [authError, setAuthError] = useState("");
  const [choosing, setChoosing] = useState<string | null>(null);
  const [signInKey, setSignInKey] = useState(0);
  const [confirmAction, setConfirmAction] = useState<"" | "deleteData" | "deleteArchive">("");
  const [deletedNotice, setDeletedNotice] = useState("");

  const canSignInHere = Boolean(connector && signsInHere(connector));
  const loadAuth = useCallback(() => {
    if (!editConnection || !canSignInHere) return;
    githubAuth(client).then((x) => (setAuth(x), setAuthError("")), (e) => setAuthError(errorText(e)));
  }, [client, editConnection, canSignInHere]);

  useEffect(() => {
    loadAuth();
  }, [loadAuth]);

  const subscriptions = countsOf(useSubscriptionSummary(manager), (l) => l.connector === "github");
  const bindingSummary = useExternalBindingSummary(manager, "github");

  const refreshAll = () => {
    model.refresh();
    void loadConnector({ fresh: true });
    loadAuth();
  };

  const chooseAuthSource = async (machine: string | null) => {
    setChoosing(machine ?? "device");
    try {
      setAuth(await setGitHubAuth(machine, client));
      setSignInKey((n) => n + 1);
      await reloadFresh();
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setChoosing(null);
    }
  };

  const connected = Boolean(connector && isSignedIn(connector));
  const ghOpts = connector ? githubOptions(connector.options) : null;
  const missing = auth?.missing ?? [];
  const rateLimited = connector?.status === "rate_limited";
  const startingState = connector?.status === "starting";
  const hasGuide = Boolean(connector && connector.status !== "ok" && !startingState && connector.guide?.length);
  const hasMissingScopes = Boolean(auth && missing.length > 0 && connected);

  const selectedMachineName = auth?.source === "machine"
    ? auth.machines.find((m) => m.id === auth.machine)?.name
    : undefined;
  const viaSummary = connector?.via
    || (selectedMachineName
      ? t("settings-integrations.github_via_machine", { machine: selectedMachineName })
      : auth?.source === "device" && connected
        ? t("settings-hubconnector.device_flow")
        : "");

  const statusParts = connector
    ? [
        connectorState(connector),
        connector.account || "",
        viaSummary,
        connector.last_sync ? ago(connector.last_sync) : "",
      ].filter(Boolean)
    : [];

  const status = connector ? (
    <>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", CONN_DOT[connectorTone(connector)])} />
      <span className="truncate">{statusParts.join(" · ")}</span>
    </>
  ) : <IntegrationStatus status={model.status} />;

  const showMasterSwitch = Boolean(editConnection && connector && (signsInHere(connector) || undescribed(connector)));
  const heroControl = showMasterSwitch && connector ? (
    <div className="flex items-center gap-2">
      {actions.busy === "enabled" && <Spinner />}
      <Switch
        on={isEnabled(connector)}
        disabled={!!actions.busy}
        label={switchLabel(connector)}
        onChange={(on) => void actions.run("enabled", () => setConnector(connector.id, { enabled: on }, connector.manager, client))}
      />
    </div>
  ) : undefined;

  // Conditional Hero alert strip: errors, rate limits, missing scopes, or fix steps with one-click recheck.
  let heroActionStrip: React.ReactNode = undefined;
  let heroActionTone: "neutral" | "caution" | "danger" = "neutral";
  if (connector && (connector.error || hasGuide)) {
    heroActionTone = startingState ? "neutral" : rateLimited || connector.status === "not_signed_in" ? "caution" : "danger";
    heroActionStrip = (
      <div data-github-alert-strip className="flex flex-col gap-2">
        {connector.error && (
          <div role={isCalmConnectorNotice(connector) ? "status" : "alert"} className={cx("flex items-start gap-2 text-label leading-relaxed", heroActionTone === "danger" ? "text-red" : heroActionTone === "neutral" ? "text-ink-2" : "text-ink")}>
            <Icon name="info" size={14} className={cx("mt-0.5 shrink-0", heroActionTone === "danger" ? "text-red" : heroActionTone === "neutral" ? "text-ink-3" : "text-orange")} />
            <span className="min-w-0 flex-1 break-words select-text">{connector.error}</span>
          </div>
        )}
        {hasGuide && (
          <div className="flex flex-col gap-1.5">
            {connector.guide!.map((step, i) => (
              <div key={i} className="flex items-baseline gap-2.5 text-label text-ink">
                <span className="w-4 shrink-0 font-semibold text-accent-ink tabular-nums">{i + 1}</span>
                <span className="min-w-0 leading-relaxed select-text">{step}</span>
              </div>
            ))}
          </div>
        )}
        <div className="flex justify-end">
          <Button tone="secondary" size="sm" icon="retry" className="whitespace-nowrap" busy={connectorLoading} onClick={refreshAll}>
            {t("settings-hubconnector.recheck")}
          </Button>
        </div>
      </div>
    );
  } else if (hasMissingScopes && auth) {
    heroActionTone = "caution";
    heroActionStrip = (
      <div data-github-alert-strip className="flex flex-col gap-1.5">
        <div className="flex items-start gap-2 text-label leading-relaxed text-ink">
          <Icon name="info" size={14} className="mt-0.5 shrink-0 text-orange" />
          <span className="min-w-0 flex-1 select-text">{githubScopeAdvice(auth, missing)}</span>
        </div>
        {missing.flatMap((m) => m.affects).map((item) => (
          <p key={item} className="pl-5 text-submeta text-ink-2">{item}</p>
        ))}
        <div className="flex justify-end pt-0.5">
          <Button tone="secondary" size="sm" icon="retry" className="whitespace-nowrap" busy={connectorLoading} onClick={refreshAll}>
            {t("settings-hubconnector.recheck")}
          </Button>
        </div>
      </div>
    );
  } else if (connector && !isEnabled(connector)) {
    heroActionTone = "neutral";
    heroActionStrip = (
      <p className="text-label leading-relaxed text-ink-2">{switchFooter(connector)}</p>
    );
  }

  const renderAuthOption = (
    key: string,
    icon: "machine" | "key",
    title: string,
    sub: string,
    warn: boolean,
    selected: boolean,
    onPick: () => void,
  ) => (
    <button
      key={key}
      type="button"
      role="radio"
      aria-checked={selected}
      disabled={choosing !== null}
      onClick={onPick}
      className="flex w-full items-center gap-3 px-4 py-2.5 text-left transition-colors enabled:hover:bg-hover disabled:cursor-default"
    >
      <Icon name={icon} size={15} className="shrink-0 text-ink-3" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-meta text-ink">{title}</span>
        <span className={cx("mt-0.5 block truncate text-submeta", warn ? "text-orange" : "text-ink-3")}>{sub}</span>
      </span>
      {choosing === key ? <Spinner /> : selected ? <Icon name="check" size={14} stroke={2.6} className="shrink-0 text-accent-ink" /> : null}
    </button>
  );

  const hasSyncPolicyOtherRows = Boolean(
    connector && (
      (editInbox && (connector.inbox !== undefined || connector.archive !== undefined)) ||
      subscriptions
    ),
  );
  const hasSyncPolicyCard = Boolean(connector && (hasSyncPolicyOtherRows || showExternalSources));
  const showKnowledgeScope = Boolean(connector && (connector.archive !== undefined || connector.capabilities?.includes("history")));
  const showDanger = Boolean(editConnection && connector && (storesData(connector) || connector.archive !== undefined));
  const readOnlyNotice = model.canShow("connection", "connector") && !editConnection
    ? `${t("settings-integrations.projection_read_only")} · ${t("settings-integrations.read_only_admin_hint")}`
    : undefined;

  const authSourceCard = editConnection && connector && signsInHere(connector) ? (
    <>
      <Group anchor="github-auth-source" title={t("settings-hubconnector.source_title")} footer={t("settings-hubconnector.source_footer")}>
        <div role="radiogroup" aria-label={t("settings-hubconnector.source_title")} className="divide-y divide-line">
          {!auth && !authError && (
            <p className="flex items-center gap-2 px-4 py-3 text-meta text-ink-3">
              <Spinner size={11} />
              {t("settings-hubconnector.source_loading")}
            </p>
          )}
          {authError && <p className="px-4 py-3 text-meta text-red">{t("settings-hubconnector.source_failed", { error: authError })}</p>}
          {auth?.machines.map((m) =>
            renderAuthOption(
              m.id,
              "machine",
              m.name,
              githubMachineLine(m),
              githubMachineWarns(m),
              auth.source === "machine" && auth.machine === m.id,
              () => void chooseAuthSource(m.id),
            ),
          )}
          {auth && renderAuthOption(
            "device",
            "key",
            t("settings-hubconnector.device_flow"),
            t("settings-hubconnector.device_flow_detail"),
            false,
            auth.source === "device",
            () => void chooseAuthSource(null),
          )}
        </div>
      </Group>
      {auth?.source === "device" && isEnabled(connector) && !isSignedIn(connector) && (
        <SignInSteps
          key={signInKey}
          c={connector}
          client={client}
          reload={async () => {
            await reloadFresh();
            loadAuth();
          }}
          footer={t("settings-hubconnector.device_flow_footer")}
        />
      )}
    </>
  ) : null;

  const inboxSlot = (model.canShow("inbox_and_sync") || showExternalSources) ? (
    <>
      {hasSyncPolicyCard && connector && (
        <PolicySummaryGroup
          manager={manager}
          anchor="github-sync-policy"
          title={t("settings-integrations.github_sync_policy_title")}
          footer={editInbox ? feedsFooter(connector) || undefined : undefined}
          hasOtherRows={hasSyncPolicyOtherRows}
          leadingRows={(
            <>
              {editInbox && connector.inbox !== undefined && (
                <div className="flex items-center gap-3 px-4 py-2.5">
                  <span className="min-w-0 flex-1 truncate text-meta text-ink">{t("settings-hubconnector.to_inbox")}</span>
                  {actions.busy === "inbox" && <Spinner />}
                  <Switch
                    on={connector.inbox}
                    disabled={!!actions.busy}
                    label={t("settings-hubconnector.to_inbox")}
                    onChange={(v) => void actions.run("inbox", () => setConnector(connector.id, { inbox: v }, connector.manager, client))}
                  />
                </div>
              )}
              {editInbox && connector.archive !== undefined && (
                <div className="flex items-center gap-3 px-4 py-2.5">
                  <span className="min-w-0 flex-1 truncate text-meta text-ink">{t("settings-hubconnector.to_knowledge")}</span>
                  {actions.busy === "archive" && <Spinner />}
                  <Switch
                    on={connector.archive}
                    disabled={!!actions.busy}
                    label={t("settings-hubconnector.to_knowledge")}
                    onChange={(v) => void actions.run("archive", () => setConnector(connector.id, { archive: v }, connector.manager, client))}
                  />
                </div>
              )}
            </>
          )}
          items={showExternalSources ? [{
            externalRef: { provider: "github" },
            fixedProvider: "github",
            label: t("external-sources.channel_defaults"),
            icon: "sliders",
          }] : []}
          extraRows={subscriptions ? (
            <IntegrationSubscriptionsRow
              counts={subscriptions}
              scope={{ c: "github" }}
              onOpen={onOpenSources ? (st) => onOpenSources(st, manager) : undefined}
            />
          ) : undefined}
        />
      )}

      {editInbox && ghOpts ? (
        <GitHubInbox
          key={JSON.stringify(connector?.options)}
          options={ghOpts}
          onSaved={onSaved}
          client={client}
          title={t("settings-integrations.github_repo_ci_title")}
          extraRows={<SavedRepositoriesRow manager={manager} onSettings={onSettings} />}
        />
      ) : (
        <Group anchor="integration-saved-repositories" title={t("settings-integrations.github_repo_ci_title")}>
          <SavedRepositoriesRow manager={manager} onSettings={onSettings} />
        </Group>
      )}
    </>
  ) : undefined;

  const connectionSlot = (
    <>
      {connectorError && (
        <ConnectorReadError error={connectorError} onRetry={() => void loadConnector({ fresh: true })} loading={connectorLoading} />
      )}
      {!connector && !connectorError && (
        <Group><div className="px-4 py-3"><Loading /></div></Group>
      )}
      {authSourceCard}
      {connector && editConnection && showHubSideNote(connector) && (
        <p className="-mt-3 mb-5 px-1 text-submeta leading-relaxed text-ink-3">
          {t("settings-hubconnector.hub_side_note")}
        </p>
      )}
      {showExternalSources && !isExternalSourcesUnsupported(bindingSummary.error) && (
        <ConnectedWorkGroup
          manager={manager}
          provider="github"
          summary={bindingSummary}
          hideEmpty
          separateFinishedSection
        />
      )}
      {showKnowledgeScope && <KnowledgeScopeShortcut manager={manager} onSettings={onSettings} />}
    </>
  );

  const dangerSlot = showDanger && connector ? (
    <DangerZone
      title={t("settings-integrations.danger_data_title")}
      footer={deletedNotice || (storesData(connector) ? t("settings-hubconnector.data_footer") : undefined)}
    >
      {storesData(connector) && (
        <Row label={t("settings-hubconnector.delete_data")}>
          <Button
            tone="quiet"
            size="sm"
            disabled={!!actions.busy}
            className="whitespace-nowrap text-red"
            onClick={() => setConfirmAction("deleteData")}
          >
            {t("settings-hubconnector.delete")}
          </Button>
        </Row>
      )}
      {connector.archive !== undefined && (
        <Row label={t("settings-hubconnector.delete_archive")}>
          <Button
            tone="quiet"
            size="sm"
            disabled={!!actions.busy}
            className="whitespace-nowrap text-red"
            onClick={() => setConfirmAction("deleteArchive")}
          >
            {t("settings-hubconnector.delete")}
          </Button>
        </Row>
      )}
    </DangerZone>
  ) : undefined;

  const dialogs = connector ? (
    <>
      <Dialog
        open={confirmAction === "deleteData"}
        onClose={() => actions.busy !== "delete" && setConfirmAction("")}
        title={t("settings-hubconnector.delete_data_title", { name: connector.name })}
        width={420}
        footer={
          <>
            <Button tone="quiet" onClick={() => setConfirmAction("")} disabled={actions.busy === "delete"}>
              {t("common.cancel")}
            </Button>
            <Button
              tone="danger"
              busy={actions.busy === "delete"}
              onClick={() =>
                void actions.run("delete", () => deleteConnectorData(connector.id, client), (r) => {
                  setDeletedNotice(deletedLine(r as object));
                  setConfirmAction("");
                })}
            >
              {t("settings-hubconnector.delete")}
            </Button>
          </>
        }
      >
        <p className="text-meta leading-relaxed text-ink-2">
          {t("settings-hubconnector.delete_data_message", { name: connector.name })}
        </p>
      </Dialog>

      <Dialog
        open={confirmAction === "deleteArchive"}
        onClose={() => actions.busy !== "deleteArchive" && setConfirmAction("")}
        title={t("settings-hubconnector.delete_archive_title", { name: connector.name })}
        width={420}
        footer={
          <>
            <Button tone="quiet" onClick={() => setConfirmAction("")} disabled={actions.busy === "deleteArchive"}>
              {t("common.cancel")}
            </Button>
            <Button
              tone="danger"
              busy={actions.busy === "deleteArchive"}
              onClick={() =>
                void actions.run("deleteArchive", () => deleteConnectorArchive(connector.id, client), (r) => {
                  setDeletedNotice(deletedLine(r as object, false));
                  setConfirmAction("");
                })}
            >
              {t("settings-hubconnector.delete")}
            </Button>
          </>
        }
      >
        <p className="text-meta leading-relaxed text-ink-2">
          {t("settings-hubconnector.delete_archive_message", { name: connector.name })}
        </p>
      </Dialog>
    </>
  ) : undefined;

  return (
    <IntegrationDetailShell
      id={target.id}
      kind="builtin"
      resourceKey={resourceKey}
      manager={manager}
      onBack={onBack}
      onSwitchAssistant={onSwitchAssistant}
      onRefresh={refreshAll}
      refreshDisabled={connectorLoading || model.loading}
      mark={<BuiltinMark id="github" />}
      title={target.name ?? connector?.name ?? "GitHub"}
      badge={originBadgeLabel(model.item?.origin, "builtin")}
      status={status}
      headerLoading={connectorLoading && !connector}
      heroControl={heroControl}
      heroActionStrip={heroActionStrip}
      heroActionTone={heroActionTone}
      readOnlyNotice={readOnlyNotice}
      model={model}
      slots={{
        connection: connectionSlot,
        inbox: inboxSlot,
        danger: dangerSlot,
      }}
      slotOrder={connected ? ["inbox", "connection"] : ["connection", "inbox"]}
      sectionTitles={{
        inbox: t("settings-integrations.github_section_rules"),
        connection: connected
          ? t("settings-integrations.github_section_account_work")
          : t("settings-integrations.section_connection"),
        management: "",
      }}
      dialogs={dialogs}
    />
  );
}

// ── 3. Mail built-in service ────────────────────────────────────────────────────────────

export function MailBuiltinDetail({
  resourceKey,
  target,
  model,
  manager,
  onBack,
  onSwitchAssistant,
  onSettings,
  onOpenSources,
}: BuiltinDetailCommonProps) {
  const editService = model.canEdit("connection", "service");
  const serviceReadOnly = model.canShow("connection", "service") && !editService;
  const showExternalSources = model.canEdit("external_sources");
  const showInboxSection = showExternalSources || model.canShow("inbox_and_sync");

  const [reloadKey, setReloadKey] = useState(0);
  const [addOpen, setAddOpen] = useState(false);
  const [mailState, setMailState] = useState<{ accounts: MailAccount[] | null; error: string }>({ accounts: null, error: "" });

  const subscriptions = countsOf(useSubscriptionSummary(manager), (l) => l.connector === "mail");
  const bindingSummary = useExternalBindingSummary(manager, "mail", undefined, reloadKey);

  const accounts = mailState.accounts;
  const hasAccounts = Boolean(accounts?.length);

  const mailChannels = useMemo<ChannelChoice[]>(() => {
    const out: ChannelChoice[] = [{ ref: { provider: "mail" }, label: t("settings-connectors.mail") }];
    for (const account of accounts ?? []) {
      out.push({ ref: { provider: "mail", channel: account.id }, label: account.email });
    }
    return out;
  }, [accounts]);

  const refreshAll = () => {
    model.refresh();
    setReloadKey((k) => k + 1);
  };

  const failed = Boolean(mailState.error || accounts?.some((account) => account.status === "error"));
  const heroDot = failed
    ? "bg-red"
    : hasAccounts
      ? "bg-green"
      : "bg-line-strong";
  const heroStatusText = failed ? t("settings-integrations.status_error")
    : accounts?.length ? `${t("settings-integrations.status_connected")} · ${mailSummary(accounts)}`
    : accounts ? t("settings-integrations.status_not_configured") : undefined;

  const status = heroStatusText ? (
    <>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", heroDot)} />
      <span className="truncate">{heroStatusText}</span>
    </>
  ) : <IntegrationStatus status={model.status} />;

  const title = target.name ?? t("settings-connectors.mail");
  const description = target.description ?? t("settings-integrations.mail_description");

  const slots: IntegrationDetailSlots = {
    connection: editService ? (
      <Mail
        manager={manager}
        reloadKey={reloadKey}
        hideInboxSwitch
        hideExternalSources
        hideAddInHeader
        groupTitle=""
        addOpen={addOpen}
        onAddOpenChange={setAddOpen}
        onAccountsChange={setMailState}
      />
    ) : undefined,

    inbox: showInboxSection ? (
      <Group anchor="mail-inbox-sync">
        {editService && hasAccounts && <MailInboxSwitch key={reloadKey} manager={manager} />}
        {showExternalSources && hasAccounts && (
          <PolicySummaryRow
            manager={manager}
            externalRef={{ provider: "mail" }}
            fixedProvider="mail"
            label={t("external-sources.channel_defaults")}
            icon="sliders"
            channels={mailChannels}
            reloadKey={reloadKey}
          />
        )}
        {subscriptions && (
          <IntegrationSubscriptionsRow
            counts={subscriptions}
            scope={{ c: "mail" }}
            onOpen={onOpenSources ? (st) => onOpenSources(st, manager) : undefined}
          />
        )}
        <KnowledgeScopeRow manager={manager} onSettings={onSettings} />
      </Group>
    ) : undefined,

    externalSources: showExternalSources && hasAccounts && !isExternalSourcesUnsupported(bindingSummary.error) ? (
      <ConnectedWorkGroup
        manager={manager}
        provider="mail"
        summary={bindingSummary}
        hideEmpty
        separateFinishedSection
      />
    ) : undefined,
  };

  return (
    <IntegrationDetailShell
      id={target.id}
      kind="builtin"
      resourceKey={resourceKey}
      manager={manager}
      onBack={onBack}
      onSwitchAssistant={onSwitchAssistant}
      onRefresh={refreshAll}
      refreshDisabled={model.loading}
      mark={<BuiltinMark id="mail" />}
      title={title}
      badge={originBadgeLabel(model.item?.origin, "builtin")}
      status={status}
      heroControl={editService ? (
        <Button
          tone="accent"
          size="sm"
          icon="plus"
          className="whitespace-nowrap"
          testId="mail-hero-add"
          onClick={() => setAddOpen(true)}
        >
          {t("settings-connectors.add_mail")}
        </Button>
      ) : undefined}
      headerBody={description ? <p className="text-meta leading-relaxed text-ink-2">{description}</p> : undefined}
      heroActionStrip={mailState.error ? (
        <div role="alert" className="flex items-start gap-2 text-label text-red">
          <Icon name="info" size={14} className="mt-0.5 shrink-0" />
          <span className="min-w-0 break-words">{mailState.error}</span>
        </div>
      ) : undefined}
      heroActionTone={mailState.error ? "danger" : undefined}
      readOnlyNotice={serviceReadOnly ? `${t("settings-integrations.projection_read_only")} · ${t("settings-integrations.read_only_admin_hint")}` : undefined}
      model={model}
      slots={slots}
      sectionTitles={{
        connection: t("settings-integrations.mail_accounts_section"),
        inbox: t("settings-integrations.section_inbox"),
      }}
    />
  );
}

// ── 4. Lark Gateway (`lark`) built-in service ───────────────────────────────────────────

export function LarkGatewayDetail({
  resourceKey,
  target,
  model,
  manager,
  onBack,
  onSwitchAssistant,
  onSettings,
  onOpenSources,
}: BuiltinDetailCommonProps) {
  const editService = model.canEdit("connection", "service");
  const serviceReadOnly = model.canShow("connection", "service") && !editService;
  const showInboxSection = model.canShow("inbox_and_sync");
  const showExternalSources = model.canEdit("external_sources");

  const [reloadKey, setReloadKey] = useState(0);
  const [snapshot, setSnapshot] = useState<LarkGatewaySnapshot | null>(null);

  const subscriptions = countsOf(useSubscriptionSummary(manager), (l) => l.connector === "lark");
  const bindingSummary = useExternalBindingSummary(manager, "lark", undefined, reloadKey);

  const st = snapshot?.status ?? null;
  const accountList = snapshot?.accounts?.accounts ?? [];
  const defaultAccount = accountList.find((a) => a.id === snapshot?.accounts?.default) ?? accountList[0];

  const larkChannels = useMemo<ChannelChoice[]>(() => {
    const out: ChannelChoice[] = [{ ref: { provider: "lark" }, label: t("settings-connectors.lark") }];
    for (const account of accountList) {
      const channel = account.id > 1 ? String(account.id) : "";
      if (!channel) continue;
      out.push({ ref: { provider: "lark", channel }, label: accountTitle(account) });
    }
    return out;
  }, [accountList]);

  const refreshAll = () => {
    model.refresh();
    setReloadKey((k) => k + 1);
  };

  const gatewayError = st?.error || (snapshot?.error ? t("settings-connectors.lark_status_failed", { error: snapshot.error }) : "");
  const stateWord = gatewayError ? t("settings-integrations.status_error") : !st
    ? (snapshot?.loading ? t("settings-connectors.checking") : t("settings-connectors.status_unknown"))
    : !st.configured
      ? t("settings-connectors.not_configured")
      : st.connected
        ? t("settings-connectors.connected")
        : t("settings-connectors.unreachable");
  const dot = gatewayError || (st?.configured && !st.connected) ? "bg-red" : st?.connected ? "bg-green" : "bg-line-strong";
  const accountSummary = defaultAccount
    ? (accountList.length > 1
      ? t("settings-integrations.lark_accounts_count", { name: accountTitle(defaultAccount), count: accountList.length })
      : accountTitle(defaultAccount))
    : st?.name || "";
  const lastEvent = st?.last_event_at
    ? t("settings-integrations.lark_last_event_inline", { when: ago(new Date(st.last_event_at * 1000).toISOString()) })
    : "";

  const statusParts = [stateWord, accountSummary, lastEvent].filter(Boolean);
  const status = st || gatewayError ? (
    <>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", dot)} />
      <span className="truncate">{statusParts.join(" · ")}</span>
    </>
  ) : <IntegrationStatus status={model.status} />;

  const title = target.name ?? t("settings-connectors.lark");
  const description = target.description ?? t("settings-integrations.lark_gateway_description");

  const slots: IntegrationDetailSlots = {
    connection: editService ? (
      <LarkGatewaySettings manager={manager} reloadKey={reloadKey} onSnapshot={setSnapshot} />
    ) : undefined,

    inbox: showInboxSection ? (
      <Group anchor="lark-sync-policy">
        <KnowledgeScopeRow manager={manager} onSettings={onSettings} />
        {showExternalSources && st?.configured && (
          <PolicySummaryRow
            manager={manager}
            externalRef={{ provider: "lark" }}
            fixedProvider="lark"
            label={t("external-sources.channel_defaults")}
            icon="sliders"
            channels={larkChannels}
            reloadKey={reloadKey}
          />
        )}
        {subscriptions && (
          <IntegrationSubscriptionsRow
            counts={subscriptions}
            scope={{ c: "lark" }}
            onOpen={onOpenSources ? (stState) => onOpenSources(stState, manager) : undefined}
          />
        )}
      </Group>
    ) : undefined,

    externalSources: showExternalSources && st?.configured && !isExternalSourcesUnsupported(bindingSummary.error) ? (
      <ConnectedWorkGroup
        manager={manager}
        provider="lark"
        summary={bindingSummary}
        hideEmpty
        separateFinishedSection
      />
    ) : undefined,

    lifecycle: (
      <DisclosureRow
        anchor="lark-uses"
        icon="info"
        title={t("settings-connectors.lark_uses")}
        summary={t("settings-integrations.lark_uses_summary", { count: LARK_USES_COUNT })}
      >
        <LarkUsesRows />
      </DisclosureRow>
    ),
  };

  return (
    <IntegrationDetailShell
      id={target.id}
      kind="builtin"
      resourceKey={resourceKey}
      manager={manager}
      onBack={onBack}
      onSwitchAssistant={onSwitchAssistant}
      onRefresh={refreshAll}
      refreshDisabled={snapshot?.loading || model.loading}
      mark={<BuiltinMark id="lark" />}
      title={title}
      badge={originBadgeLabel(model.item?.origin, "builtin")}
      status={status}
      headerLoading={Boolean(snapshot?.loading && !st)}
      headerBody={description ? <p className="text-meta leading-relaxed text-ink-2">{description}</p> : undefined}
      heroActionStrip={gatewayError ? (
        <div role="alert" className="flex items-start gap-2 text-label text-red">
          <Icon name="info" size={14} className="mt-0.5 shrink-0" />
          <span className="min-w-0 break-words">{gatewayError}</span>
        </div>
      ) : undefined}
      heroActionTone={gatewayError ? "danger" : undefined}
      readOnlyNotice={serviceReadOnly ? `${t("settings-integrations.projection_read_only")} · ${t("settings-integrations.read_only_admin_hint")}` : undefined}
      model={model}
      slots={slots}
      sectionTitles={{
        connection: t("settings-integrations.lark_accounts_display_section"),
        inbox: t("settings-integrations.lark_sync_policy_section"),
        management: "",
      }}
    />
  );
}

// ── 5. Standalone `connector:larkcli` deep-link gentle notice ───────────────────────────

export function LarkCLIIntegratedBanner({
  manager,
  onOpenBuiltin,
  onSettings,
}: {
  manager: string;
  onOpenBuiltin?: (id: string, manager?: string) => void;
  onSettings?: (url: string, manager?: string) => void;
}) {
  return (
    <div
      data-larkcli-integrated-hint
      className={cx("mb-6 gap-2.5", INSET_BANNER_CLASS)}
    >
      <Icon name="info" size={14} className="shrink-0 text-ink-3" />
      <p className="min-w-0 flex-1 text-label leading-relaxed text-ink-2">
        {t("settings-integrations.larkcli_integrated_hint")}
      </p>
      <Button
        tone="secondary"
        size="sm"
        className="whitespace-nowrap"
        testId="larkcli-open-feishu-bot"
        onClick={() =>
          onOpenBuiltin
            ? onOpenBuiltin("feishu-bot", manager)
            : openSettingsTarget(integrationHref({ kind: "builtin", id: "feishu-bot" }, manager), manager, onSettings)
        }
      >
        {t("settings-integrations.larkcli_open_feishu_bot")}
      </Button>
    </div>
  );
}

// ── 6. Messages (iMessage) built-in connector (§3.10) ───────────────────────────────────

export function IMessageBuiltinDetail({
  resourceKey,
  target,
  model,
  manager,
  onBack,
  onSwitchAssistant,
  onSettings,
}: BuiltinDetailCommonProps) {
  const { client } = useScopedAssistant(ownedAssistant(manager), "connector", "imessage");
  const { connectors, loaded: connectorsLoaded, load: loadConnector, loading: connectorLoading, error: connectorReadError } =
    useDetailConnectors(model.relatedIds("connection", "connector", ["imessage"]), manager, model.readConnectors);
  const connector: HubConnector | undefined = connectors[0];
  const connectorError = connectorReadError || (connectorsLoaded && !connector ? t("settings-hubconnector.not_on_hub") : "");

  const editConnection = model.canEdit("connection", "connector", "imessage");
  const editInbox = model.canEdit("inbox_and_sync", "connector", "imessage");
  const showExternalSources = model.canEdit("external_sources");

  const messages = useIMessageSettings(client, editConnection, model.refresh);
  const reloadFresh = useCallback(() => loadConnector({ fresh: true }), [loadConnector]);
  const actions = useActions(reloadFresh, client);
  const bindingSummary = useExternalBindingSummary(manager, "imessage");

  const refreshAll = () => {
    model.refresh();
    void reloadFresh();
    messages.load(true);
  };

  const statusParts = connector
    ? [
        connectorState(connector),
        connector.via || connector.account || "",
        connector.last_sync ? ago(connector.last_sync) : "",
      ].filter(Boolean)
    : [];

  const status = connector ? (
    <>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", CONN_DOT[connectorTone(connector)])} />
      <span className="truncate">{statusParts.join(" · ")}</span>
    </>
  ) : <IntegrationStatus status={model.status} />;

  const showMasterSwitch = Boolean(editConnection && connector && (signsInHere(connector) || undescribed(connector)));
  const heroControl = showMasterSwitch && connector ? (
    <div className="flex items-center gap-2">
      {actions.busy === "enabled" && <Spinner />}
      <Switch
        on={isEnabled(connector)}
        disabled={!!actions.busy}
        label={switchLabel(connector)}
        onChange={(on) => void actions.run("enabled", () => setConnector(connector.id, { enabled: on }, connector.manager, client))}
      />
    </div>
  ) : undefined;

  const { ai } = messages;
  const showKnowledgeScope = Boolean(connector && (connector.archive !== undefined || connector.capabilities?.includes("history")));
  const hasInboxCard = Boolean(
    connectorError ||
    !connector ||
    (editConnection && ai !== undefined) ||
    (editInbox && (connector.inbox !== undefined || connector.archive !== undefined)) ||
    showKnowledgeScope,
  );
  const readOnlyNotice = model.canShow("connection", "connector") && !editConnection
    ? `${t("settings-integrations.projection_read_only")} · ${t("settings-integrations.read_only_admin_hint")}`
    : undefined;

  const inboxSlot = hasInboxCard ? (
    <>
      {connectorError && (
        <ConnectorReadError error={connectorError} onRetry={() => void loadConnector({ fresh: true })} loading={connectorLoading} />
      )}
      {!connector && !connectorError && (
        <Group><div className="px-4 py-3"><Loading /></div></Group>
      )}
      {connector && (
        <Group
          anchor="imessage-inbox-handling"
          footer={ai !== undefined ? imessageAIFooter(ai) : (editInbox ? feedsFooter(connector) || undefined : undefined)}
        >
          <IMessageSettingsRow messages={messages} />
          {editInbox && connector.inbox !== undefined && (
            <div className="flex items-center gap-3 px-4 py-2.5">
              <span className="min-w-0 flex-1 truncate text-meta text-ink">{t("settings-hubconnector.to_inbox")}</span>
              {actions.busy === "inbox" && <Spinner />}
              <Switch
                on={connector.inbox}
                disabled={!!actions.busy}
                label={t("settings-hubconnector.to_inbox")}
                onChange={(v) => void actions.run("inbox", () => setConnector(connector.id, { inbox: v }, connector.manager, client))}
              />
            </div>
          )}
          {editInbox && connector.archive !== undefined && (
            <div className="flex items-center gap-3 px-4 py-2.5">
              <span className="min-w-0 flex-1 truncate text-meta text-ink">{t("settings-hubconnector.to_knowledge")}</span>
              {actions.busy === "archive" && <Spinner />}
              <Switch
                on={connector.archive}
                disabled={!!actions.busy}
                label={t("settings-hubconnector.to_knowledge")}
                onChange={(v) => void actions.run("archive", () => setConnector(connector.id, { archive: v }, connector.manager, client))}
              />
            </div>
          )}
          {showKnowledgeScope && <KnowledgeScopeRow manager={manager} onSettings={onSettings} />}
        </Group>
      )}
    </>
  ) : undefined;

  const externalSourcesSlot = showExternalSources && !isExternalSourcesUnsupported(bindingSummary.error) ? (
    <ConnectedWorkGroup
      manager={manager}
      provider="imessage"
      summary={bindingSummary}
      hideEmpty
      separateFinishedSection
    />
  ) : undefined;

  return (
    <IntegrationDetailShell
      id={target.id}
      kind="builtin"
      resourceKey={resourceKey}
      manager={manager}
      onBack={onBack}
      onSwitchAssistant={onSwitchAssistant}
      onRefresh={refreshAll}
      refreshDisabled={connectorLoading || model.loading}
      mark={<BuiltinMark id="imessage" />}
      title={target.name ?? connector?.name ?? "Messages"}
      badge={originBadgeLabel(model.item?.origin, "builtin")}
      status={status}
      headerLoading={connectorLoading && !connector}
      headerBody={<p className="text-meta leading-relaxed text-ink-2">{t("settings-hubconnector.imessage_read_only")}</p>}
      heroControl={heroControl}
      heroActionStrip={connector?.error ? (
        <div
          role={isCalmConnectorNotice(connector) ? "status" : "alert"}
          className={cx("flex items-start gap-2 text-label leading-relaxed", isCalmConnectorNotice(connector) ? "text-ink-2" : "text-red")}
        >
          <Icon name="info" size={14} className={cx("mt-0.5 shrink-0", connector.status === "rate_limited" ? "text-orange" : connector.status === "starting" ? "text-ink-3" : "")} />
          <span className="min-w-0 break-words select-text">{connector.error}</span>
        </div>
      ) : undefined}
      heroActionTone={connector?.error ? (connector.status === "starting" ? "neutral" : connector.status === "rate_limited" ? "caution" : "danger") : undefined}
      readOnlyNotice={readOnlyNotice}
      model={model}
      slots={{
        inbox: inboxSlot,
        externalSources: externalSourcesSlot,
        danger: ai === undefined ? undefined : <IMessageDangerZone messages={messages} />,
      }}
      sectionTitles={{
        inbox: t("settings-integrations.imessage_section_inbox"),
        management: "",
      }}
    />
  );
}

type MessageSettings = ReturnType<typeof useIMessageSettings>;

export function IMessageSettingsRow({ messages }: { messages: MessageSettings }) {
  const label = t("settings-hubconnector.imessage_ai");
  if (messages.ai === undefined) return null;
  return (
    <>
      <div className="flex items-center gap-3 px-4 py-2.5">
        <Icon name="spark" size={15} className="shrink-0 text-accent" />
        <span className="min-w-0 flex-1 truncate text-meta text-ink">{label}</span>
        {messages.busy === "ai" && <Spinner />}
        <Switch on={messages.ai} disabled={!!messages.busy} label={label} onChange={messages.onAI} />
      </div>
      {messages.error && <SettingsHint alert>{messages.error}</SettingsHint>}
    </>
  );
}

export function IMessageDangerZone({ messages }: { messages: MessageSettings }) {
  return (
    <>
      <DangerZone title={t("settings-integrations.danger_data_title")} footer={messages.deleted || undefined}>
        <Row label={t("settings-hubconnector.imessage_delete")}
          hint={messages.ai ? t("settings-hubconnector.imessage_delete_blocked") : undefined} wrapHint>
          <Button tone="quiet" size="sm" disabled={!messages.canDelete} className="whitespace-nowrap text-red" onClick={messages.onDelete}>
            {t("settings-hubconnector.delete")}
          </Button>
        </Row>
      </DangerZone>
      <Dialog open={messages.confirm} onClose={messages.onCancel} title={t("settings-hubconnector.imessage_delete_title")} width={420}
        footer={<>
          <Button tone="quiet" onClick={messages.onCancel} disabled={messages.busy === "delete"}>{t("common.cancel")}</Button>
          <Button tone="danger" busy={messages.busy === "delete"} disabled={!messages.canDelete} onClick={messages.onConfirm}>
            {t("settings-hubconnector.delete")}
          </Button>
        </>}>
        <p className="text-meta leading-relaxed text-ink-2">{t("settings-hubconnector.imessage_delete_message")}</p>
      </Dialog>
    </>
  );
}

// ── 7. Built-in modules & dormant (module-off) built-in hosts (#28451 PR 3) ──────────────

export interface BuiltinModuleDetailProps {
  resourceKey: string;
  target: IntegrationTarget;
  model: IntegrationDetailModel;
  manager: string;
  onBack?: () => void;
  onSwitchAssistant?: () => void;
  onSettings?: (url: string, manager?: string) => void;
}

/**
 * Unified detail view for standalone built-in modules (`builtin_module:*`) and dormant
 * (`module_off`) built-in hosts (`service:*`, `connector:*`, dormant `extension:*`),
 * providing in-place hot/cold toggling, accurate restart guidance, migrated module settings
 * (`recording`, `voice`, `weekly-review`, `task-workspace`, `execution-pools`), read-only
 * feature contributions, and per-browser display preference.
 */
export function BuiltinModuleDetail({
  resourceKey,
  target,
  model,
  manager,
  onBack,
  onSwitchAssistant,
  onSettings,
}: BuiltinModuleDetailProps) {
  const [reloadKey, setReloadKey] = useState(0);
  const lifecycleCtl = useDetailModuleLifecycle(manager, model);
  const { lifecycle, saving, saveError, conflictNotice, restartPhase, restartError, isRestarting, toggle } = lifecycleCtl;
  const moduleId = lifecycle?.moduleId ?? (model.ref.kind === "builtin_module" ? model.ref.id : target.id);
  const browserHidden = useBrowserModuleHidden(moduleId);

  const refreshAll = () => {
    model.refresh();
    setReloadKey((k) => k + 1);
  };

  const title = model.item?.name ?? target.name ?? moduleId;
  const description = model.item?.description ?? (target.kind === "builtin" ? target.description : undefined);
  const compiled = lifecycle ? lifecycle.compiled : true;
  const loaded = lifecycle ? lifecycle.loaded : !model.moduleOff;
  const enabled = lifecycle ? lifecycle.enabled : !model.moduleOff;
  const hotReload = lifecycle ? lifecycle.hotReload : false;
  const restartRequired = Boolean(compiled && lifecycle?.restartRequired);
  const loadFailed = Boolean(compiled && enabled && !loaded && !restartRequired && lifecycle?.reason);

  const dotTone = !compiled
    ? "bg-line-strong"
    : restartRequired
      ? "bg-orange"
      : loadFailed
        ? "bg-red"
        : loaded
          ? "bg-green"
          : "bg-line-strong";

  const statusText = !compiled
    ? (lifecycle?.reason || t("settings-integrations.module_uncompiled_badge"))
    : restartRequired
      ? t("settings-integrations.restart_pending_badge")
      : loadFailed
        ? t("settings-integrations.status_error")
        : loaded
          ? (hotReload
            ? `${t("settings-labs.personal_todos_status_active")} · ${t("settings-integrations.module_hot_badge")}`
            : t("settings-labs.personal_todos_status_active"))
          : t("settings-integrations.projection_module_off");

  const status = (
    <>
      <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", dotTone)} />
      <span className="truncate">{statusText}</span>
    </>
  );

  const heroControl = lifecycle && compiled ? (
    <div data-settings-row="module-switch" className="flex items-center gap-2" aria-busy={saving || undefined}>
      {saving && <Spinner size={12} />}
      <Switch
        on={enabled}
        disabled={saving || isRestarting}
        label={title}
        onChange={(nextOn) => void toggle(nextOn)}
      />
    </div>
  ) : undefined;

  const showRestartStrip = Boolean(
    compiled && (restartRequired || isRestarting || restartPhase === "timeout" || restartPhase === "restarted" || restartError),
  );
  const showOffNotice = Boolean(compiled && !enabled && !loaded && !showRestartStrip);
  const showUncompiledNotice = !compiled;
  const hasActionStrip = Boolean(
    showRestartStrip || showOffNotice || showUncompiledNotice || loadFailed || saveError || conflictNotice,
  );
  const heroActionTone: "neutral" | "caution" | "danger" =
    saveError || loadFailed || restartError
      ? "danger"
      : restartRequired || isRestarting || restartPhase === "timeout" || conflictNotice
        ? "caution"
        : "neutral";

  const heroActionStrip = hasActionStrip ? (
    <>
      {conflictNotice && (
        <p role="alert" className="text-label leading-relaxed text-orange">{conflictNotice}</p>
      )}
      {saveError && (
        <p role="alert" className="text-label leading-relaxed text-red">{saveError}</p>
      )}
      {loadFailed && lifecycle?.reason && (
        <p role="alert" className="text-label leading-relaxed text-red">{lifecycle.reason}</p>
      )}
      {showRestartStrip && <ModuleRestartStrip ctl={lifecycleCtl} />}
      {showOffNotice && (
        <p data-module-off-notice className="text-label leading-relaxed text-ink-2">
          {t(hotReload
            ? "settings-integrations.module_off_hot_notice"
            : "settings-integrations.module_off_cold_notice")}
        </p>
      )}
      {showUncompiledNotice && (
        <p data-module-uncompiled-notice className="text-label leading-relaxed text-ink-2">
          {lifecycle?.reason || t("settings-integrations.module_uncompiled_hint")}
        </p>
      )}
    </>
  ) : undefined;

  const isRecordingConfig = moduleId === "recording" && loaded;
  const isVoiceConfig = moduleId === "voice" && loaded;
  const isWeeklyReview = moduleId === "weekly-review";
  const isTaskWorkspace = moduleId === "task-workspace" && loaded;
  const isExecutionPools = moduleId === "execution-pools" && loaded;

  let configSlot: React.ReactNode = undefined;
  let configSectionTitle: string | undefined = undefined;
  if (isRecordingConfig) {
    configSectionTitle = t("settings-integrations.module_settings_section");
    configSlot = (
      <ScopedVoiceMeetingsSettings
        manager={manager}
        scope="recording"
        reloadKey={reloadKey}
        hideWhenUnavailable={false}
      />
    );
  } else if (isVoiceConfig) {
    configSectionTitle = t("settings-integrations.module_settings_section");
    configSlot = (
      <ScopedVoiceMeetingsSettings
        manager={manager}
        scope="voice"
        reloadKey={reloadKey}
        hideWhenUnavailable={false}
      />
    );
  } else if (isWeeklyReview) {
    configSectionTitle = t("settings-integrations.module_settings_section");
    configSlot = browserHidden ? (
      <Group anchor="module-browser-hidden">
        <SettingsHint>{t("settings-integrations.module_hidden_in_browser_hint")}</SettingsHint>
      </Group>
    ) : (
      <div data-embedded-module-settings="weekly-review">
        <ModuleSettingsPage tab="weekly-review" manager={manager} />
      </div>
    );
  } else if (isTaskWorkspace) {
    configSectionTitle = t("settings-integrations.module_settings_section");
    configSlot = browserHidden ? (
      <Group anchor="module-browser-hidden">
        <SettingsHint>{t("settings-integrations.module_hidden_in_browser_hint")}</SettingsHint>
      </Group>
    ) : (
      <div data-embedded-module-settings="task-workspace">
        <ModuleSettingsPage tab="task-workspace" manager={manager} />
      </div>
    );
  } else if (isExecutionPools) {
    configSectionTitle = t("settings-integrations.module_settings_section");
    configSlot = (
      <Group
        anchor="execution-pools-shortcuts"
        footer={t("settings-integrations.execution_pools_entry_footer")}
      >
        <Row
          anchor="execution-pools-open-pools"
          icon="hub"
          label={t("settings-integrations.execution_pools_open_pools")}
          hint={t("settings-integrations.execution_pools_open_pools_hint")}
          wrapHint
          onClick={() => openSettingsTarget("settings/models#settings-execution-pools", manager, onSettings)}
        />
        <Row
          anchor="execution-pools-open-zones"
          icon="machine"
          label={t("settings-integrations.execution_pools_open_zones")}
          hint={t("settings-integrations.execution_pools_open_zones_hint")}
          wrapHint
          onClick={() => openSettingsTarget("settings/models#settings-execution-zones", manager, onSettings)}
        />
      </Group>
    );
  }

  const headerBody = (description || moduleId === "office") ? (
    <>
      {description && <p className="text-meta leading-relaxed text-ink-2">{description}</p>}
      {moduleId === "office" && (
        <p className="text-submeta leading-relaxed text-ink-3">{t("settings-integrations.office_cli_note")}</p>
      )}
    </>
  ) : undefined;

  return (
    <IntegrationDetailShell
      id={target.id}
      kind={target.kind === "extension" ? "extension" : "builtin"}
      resourceKey={resourceKey}
      manager={manager}
      onBack={onBack}
      onSwitchAssistant={onSwitchAssistant}
      onRefresh={refreshAll}
      refreshDisabled={model.loading}
      mark={<BuiltinMark id={target.id} moduleId={moduleId} muted={!loaded} />}
      title={title}
      badge={originBadgeLabel(model.item?.origin, target.kind === "extension" ? "extension" : "builtin")}
      status={status}
      headerBody={headerBody}
      heroControl={heroControl}
      heroActionStrip={heroActionStrip}
      heroActionTone={heroActionTone}
      model={model}
      moduleLifecycleInHero
      contributionsDefaultOpen={!configSlot}
      slots={{
        extensionSettings: configSlot,
      }}
      sectionTitles={configSectionTitle ? { "extension-settings": configSectionTitle } : undefined}
    />
  );
}
