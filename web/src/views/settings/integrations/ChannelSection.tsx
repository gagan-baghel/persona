// Channel state and unified v2 sections (merged Send-to + routing + features, conditional idle timeout presets,
// L3 folded recent chats & capabilities) for IntegrationDetail (#14847 / #18077).
import { useEffect } from "react";
import { t } from "../../../i18n";
import { capabilityText, settingsTarget, type ChannelDetail } from "../../../lib/channels";
import type { ConfigurationField } from "../../../lib/configuration/contract";
import type { ConfigurationController, FormState } from "../../../lib/configuration/controller";
import { ago } from "../../../lib/format";
import { Button, cx, Loading } from "../../../ui/atoms";
import { ErrorNotice } from "../../../ui/ErrorNotice";
import { Icon } from "../../../ui/icons";
import { ConfigurationFormView } from "../configuration/ConfigurationForm";
import { Group, Row, SettingsHint, Switch } from "../SettingsParts";
import type { ChannelController } from "../useChannelController";
import { ChannelTargetControls } from "./ChannelControls";
import type { IntegrationTarget } from "./model";
import { DisclosureRow } from "./primitives";

export type { ChannelController };
export { useChannelController } from "../useChannelController";

export const THREAD_IDLE_PRESETS: readonly { hours: number; labelKey: string }[] = [
  { hours: 0, labelKey: "settings-integrations.thread_idle_preset_default" },
  { hours: 24, labelKey: "settings-integrations.thread_idle_preset_1d" },
  { hours: 72, labelKey: "settings-integrations.thread_idle_preset_3d" },
  { hours: 168, labelKey: "settings-integrations.thread_idle_preset_7d" },
];

/** Whether this channel can send a test message or check connection from the L1 Hero quick action row. */
export function canTestChannel(d: ChannelDetail | null): boolean {
  if (!d || d.read_only || d.source === "market") return false;
  return d.state === "connected" && Boolean(d.capabilities.push || d.capabilities.reply_only);
}

function renderRoutingFieldExtra(field: ConfigurationField, ctl: ConfigurationController, s: FormState) {
  if (field.id !== "thread_idle_hours") return null;
  const fs = s.fields[field.id];
  const raw = fs?.draft ?? (fs?.pending !== undefined ? String(fs.pending) : s.doc?.values[field.id] !== undefined ? String(s.doc.values[field.id]) : "0");
  const can = ctl.canWrite(field.id);
  return (
    <div data-thread-idle-presets className="mt-2 flex flex-wrap items-center gap-1.5">
      {THREAD_IDLE_PRESETS.map((preset) => {
        const active = raw === String(preset.hours);
        return (
          <button
            key={preset.hours}
            type="button"
            data-idle-preset={preset.hours}
            disabled={!can}
            aria-pressed={active}
            onClick={() => {
              if (active && fs?.draft === undefined) return;
              ctl.discard(field.id);
              ctl.choose(field.id, preset.hours);
            }}
            className={cx(
              "rounded-full px-2.5 py-1 text-submeta font-medium whitespace-nowrap transition-colors disabled:opacity-50",
              active ? "bg-ink text-surface" : "bg-inset text-ink-2 hover:bg-hover",
            )}
          >
            {t(preset.labelKey)}
          </button>
        );
      })}
    </div>
  );
}

function ChannelRoutingForm({ routing }: { routing: NonNullable<ChannelController["routing"]> }) {
  useEffect(routing.start, [routing]);
  return (
    <ConfigurationFormView
      ctl={routing.form}
      embedded
      hideDefaultWhenAtDefault
      fieldExtra={renderRoutingFieldExtra}
      onReload={() => void routing.reload()}
    />
  );
}

type ChannelEnable = { name: string; on: boolean; disabled: boolean; change: (on: boolean) => void; paused?: boolean };

/**
 * L2-B Chat & Delivery controls: merges default destination ("Send to"), group/topic routing, and channel features
 * into one unified card without stacked grey subheadings.
 * Static capabilities and recent chats are demoted to L3 via `ChannelActivityDisclosure`, and test-message action
 * lives in the L1 Hero strip.
 */
export function ChannelDeliveryBlock({
  ctl,
  target,
  targetOnly,
  enable,
  cardTitle,
  onSettings,
}: {
  ctl: ChannelController;
  target: IntegrationTarget;
  targetOnly?: boolean;
  /** An owning extension can supply the contribution switch or delegate it to the matching connector control. */
  enable?: ChannelEnable | null;
  cardTitle?: string;
  onSettings?: (url: string) => void;
}) {
  const d = ctl.detail;
  const editable = d && !d.read_only && d.source !== "market";
  const control: ChannelEnable | null | undefined = enable === undefined && editable ? {
    name: d.name, on: d.enabled, disabled: !!ctl.busy, change: (on: boolean) => void ctl.change("enabled", { enabled: on }),
  } : enable;
  const label = control && t("settings-channels.enable", { name: control.name });
  const enableRow = control && label ? (
    <>
      {control.paused && <SettingsHint caution>{t("settings-integrations.channel_disabled_notice")}</SettingsHint>}
      <Row label={label}>
        <Switch on={control.on} onChange={control.change} disabled={control.disabled} label={label} />
      </Row>
    </>
  ) : null;
  const loadError = ctl.error && (
    <Group>
      <SettingsHint alert>{t("settings-integrations.channel_unavailable", { error: ctl.error })}</SettingsHint>
    </Group>
  );
  const conflictBanner = ctl.conflict ? (
    <div
      data-channel-conflict
      className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-card bg-surface px-4 py-2.5 shadow-card"
    >
      <p role="alert" className="min-w-0 flex-1 text-meta leading-snug text-red">{ctl.conflict}</p>
      <Button
        size="sm"
        tone="secondary"
        icon="retry"
        busy={ctl.loading}
        className="whitespace-nowrap"
        data-channel-conflict-refresh
        onClick={() => void ctl.load()}
      >
        {t("settings-channels.refresh")}
      </Button>
    </div>
  ) : null;
  if (!d) {
    if (enableRow) return <Group anchor="channel-routing-delivery" title={cardTitle} footer={t("settings-channels.disable_footer")}>{enableRow}</Group>;
    if (loadError) return loadError;
    if (ctl.loading) {
      return (
        <Group>
          <div className="px-4 py-3"><Loading /></div>
        </Group>
      );
    }
    return null;
  }

  const link = d.settings_url && settingsTarget(d.settings_url);
  const selfLink = link && !link.anchor && link.sub === target.id && link.tab === (target.kind === "extension" ? "extensions" : "connectors");
  const openSettings = selfLink ? undefined : onSettings;
  const settingsUrl = d.settings_url;

  if (targetOnly) {
    return (
      <>
        {loadError}
        {conflictBanner}
        <ChannelTargetControls ctl={ctl} onSettings={openSettings} />
        {d.read_only && settingsUrl && openSettings && (
          <Group footer={t("settings-channels.settings_elsewhere")}>
            <Row label={t("settings-channels.more_settings")} onClick={() => openSettings(settingsUrl)} />
          </Group>
        )}
      </>
    );
  }

  const showRouting = d.source === "plugin" && (d.kind === "im" || d.kind === "mention") && d.installed && !d.read_only;
  const hasFeatures = editable && (d.features?.length ?? 0) > 0;
  const hasMergedCard = Boolean(
    enableRow ||
    (editable && d.target) ||
    (showRouting && ctl.routing) ||
    hasFeatures,
  );

  return (
    <>
      {loadError}
      {conflictBanner}
      {d.state === "error" && d.error && (
        <ErrorNotice role="alert" className="mb-4" message={d.error} />
      )}

      {hasMergedCard && (
        <Group
          anchor="channel-routing-delivery"
          title={cardTitle}
          footer={enableRow && d.source === "plugin" ? t("settings-channels.disable_footer") : undefined}
        >
          {enableRow}

          <ChannelTargetControls ctl={ctl} onSettings={openSettings} embedded />

          {showRouting && ctl.routing && (
            <fieldset className="min-w-0" data-channel-routing disabled={!!ctl.busy && ctl.busy !== "routing"}>
              <ChannelRoutingForm key={ctl.routing.form.source.key} routing={ctl.routing} />
            </fieldset>
          )}

          {hasFeatures && d.features!.map((f) => (
            <Row key={f.id} label={f.title} hint={f.description} wrapHint>
              <Switch
                on={f.on}
                onChange={(on) => void ctl.change(`f:${f.id}`, { features: { [f.id]: on } })}
                disabled={!!ctl.busy}
                label={f.title}
              />
            </Row>
          ))}
        </Group>
      )}

      {d.read_only && settingsUrl && openSettings && (
        <Group footer={t("settings-channels.settings_elsewhere")}>
          <Row label={t("settings-channels.more_settings")} onClick={() => openSettings(settingsUrl)} />
        </Group>
      )}
    </>
  );
}

/** L3 folded disclosure for recent channel activity and static capabilities (demoted out of the main interactive flow). */
export function ChannelActivityDisclosure({ detail }: { detail: ChannelDetail | null }) {
  if (!detail) return null;
  const caps = capabilityText(detail.capabilities);
  const recentCount = (detail.conversations?.length ?? 0) + (detail.waiting.answers > 0 || detail.waiting.asks > 0 ? 1 : 0);
  const hasRecent = recentCount > 0;
  if (!hasRecent && !caps.length && !(detail.surfaces?.length)) return null;

  const summaryParts = [
    hasRecent ? t("settings-integrations.count", { count: detail.conversations?.length || recentCount }) : "",
    caps.length ? t("settings-integrations.persona_capabilities_count", { count: caps.length }) : "",
  ].filter(Boolean);

  return (
    <Group anchor="channel-activity-capabilities">
      <DisclosureRow
        icon="info"
        anchor="channel-activity-capabilities"
        title={t("settings-integrations.channel_activity_capabilities_title")}
        summary={summaryParts.join(" · ") || undefined}
        lazy
      >
        <div className="divide-y divide-line">
          {hasRecent && (
            <div className="divide-y divide-line">
              <div className="px-4 pt-2.5 pb-1 text-label font-medium text-ink-3">{t("settings-channels.recent")}</div>
              {(detail.waiting.answers > 0 || detail.waiting.asks > 0) && (
                <Row label={t("settings-channels.waiting")}>
                  {[
                    detail.waiting.answers > 0 && t("settings-channels.waiting_answers", { count: detail.waiting.answers }),
                    detail.waiting.asks > 0 && t("settings-channels.waiting_asks", { count: detail.waiting.asks }),
                  ].filter(Boolean).join(" · ")}
                </Row>
              )}
              {detail.conversations?.map((cv) => (
                <Row
                  key={cv.session_id}
                  label={cv.title || t("settings-channels.a_chat")}
                  hint={t("settings-channels.chat_hint", { when: ago(cv.at) })}
                />
              ))}
            </div>
          )}
          {(caps.length > 0 || (detail.surfaces?.length ?? 0) > 0) && (
            <div className="divide-y divide-line">
              <div className="px-4 pt-2.5 pb-1 text-label font-medium text-ink-3">{t("settings-channels.capabilities")}</div>
              {caps.map((cap) => (
                <div key={cap} className="flex items-center gap-2 px-4 py-2 text-meta text-ink-2">
                  <Icon name="check" size={12} stroke={2.2} className="shrink-0 text-ink-3" />
                  <span>{cap}</span>
                </div>
              ))}
              {detail.surfaces && detail.surfaces.length > 0 && (
                <Row label={t("settings-channels.surfaces")}>{detail.surfaces.join(t("settings-channels.list_separator"))}</Row>
              )}
            </div>
          )}
        </div>
      </DisclosureRow>
    </Group>
  );
}
