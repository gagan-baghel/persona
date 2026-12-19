// Settings v2 System & Integrations domain pages (#23508 PR 4):
// - IntegrationsPage: preserves lazy Integrations boundary, split-pane layout, onPageWide reset, and back callbacks.
// - DevicesPage: integrates paired Devices, DesktopSettings, This Browser (About), and local device preference guidance.
// - HubPage: integrates HubSettings, HubList, RecoverySettings subpage, and AgentGroup.
import { Suspense, useEffect } from "react";
import { t } from "../../i18n";
import { lazyPage } from "../../lib/lazy-page";
import type { IntegrationsRoute, IntegrationView } from "../../lib/settings-href";
import { settingsPrefill } from "../../lib/settings-prefill";
import { Loading, Pill } from "../../ui/atoms";
import { HubList } from "../Hubs";
import { About } from "../settings/About";
import { Devices } from "../settings/Devices";
import { AgentGroup } from "../settings/AgentGroup";
import { ReadGroup } from "../settings/ReadGroup";
import { DesktopSettings } from "../settings/DesktopSettings";
import { HubSettings } from "../settings/HubSettings";
import { decodeIntegrationsRoute } from "../settings/integrations/compat/legacy-routes";
import { RecoverySettings } from "../settings/RecoverySettings";
import { Group, Row } from "../settings/SettingsParts";
import { type V2CategoryId } from "./registry";

const Integrations = lazyPage(() => import("../settings/Integrations").then((m) => m.Integrations));
const LabsSettings = lazyPage(() => import("../settings/Labs").then((m) => m.LabsSettings));

// ── Integrations ────────────────────────────────────────────────────

export interface IntegrationsPageProps {
  integration: IntegrationsRoute | undefined;
  integrationsSplit: boolean;
  phone: boolean;
  parentView: IntegrationView | undefined;
  search: string;
  onGoBack: () => void;
  onOpenIntegration: (
    next: IntegrationsRoute,
    action?: "push" | "replace" | "root",
  ) => void;
  onPageWide: (wide: boolean) => void;
  onOpenSettingsUrl: (url: string, owner?: string) => void;
}

export function IntegrationsPage({
  integration,
  integrationsSplit,
  phone,
  parentView,
  search,
  onGoBack,
  onOpenIntegration,
  onPageWide,
  onOpenSettingsUrl,
}: IntegrationsPageProps) {
  useEffect(() => () => onPageWide(false), [onPageWide]);
  const route = integration ?? decodeIntegrationsRoute("integrations", null);

  return (
    <div
      data-settings-v2-page="integrations"
      className={integrationsSplit ? "flex h-full min-h-0 min-w-0 flex-1 overflow-hidden" : undefined}
    >
      <Suspense fallback={integrationsSplit ? <div className="px-4 py-5"><Loading /></div> : <Loading />}>
        <Integrations
          route={route}
          prefill={settingsPrefill(search)}
          twoCol={integrationsSplit}
          headerBack={phone}
          parentView={parentView}
          onBack={onGoBack}
          onOpen={onOpenIntegration}
          onPageWide={onPageWide}
          onSettings={onOpenSettingsUrl}
        />
      </Suspense>
    </div>
  );
}

// ── Devices ──────────────────────────────────────────────────────────

export function DevicesPage({ onNavigate }: { onNavigate: (cat: V2CategoryId) => void }) {
  return (
    <div data-settings-v2-page="devices">
      <Devices />
      <DesktopSettings />
      <About />
      <Group anchor="device-local-prefs" title={t("settings-v2.devices_local_title")}>
        <Row
          icon="sun"
          anchor="device-local-appearance"
          label={t("settings-v2.devices_local_appearance")}
          hint={t("settings-v2.devices_local_appearance_hint")}
          onClick={() => onNavigate("appearance")}
        />
        <Row
          icon="keyboard"
          anchor="device-local-shortcuts"
          label={t("settings-v2.devices_local_shortcuts")}
          hint={t("settings-v2.devices_local_shortcuts_hint")}
          onClick={() => onNavigate("shortcuts")}
        />
        <Row
          icon="shield"
          anchor="device-local-scope"
          label={t("settings-v2.devices_local_scope")}
          hint={t("settings-v2.devices_local_scope_hint")}
        >
          <Pill>{t("settings-v2.devices_local_badge")}</Pill>
        </Row>
      </Group>
    </div>
  );
}

// ── Hub (+ Recovery subpage) ────────────────────────────────────────

export function HubPage({
  isRecoverySubpage,
  onOpenRecovery,
  onBackToHub,
}: {
  isRecoverySubpage: boolean;
  onOpenRecovery: () => void;
  onBackToHub: () => void;
}) {
  if (isRecoverySubpage) {
    return (
      <div data-settings-v2-page="hub-recovery">
        <RecoverySettings onBack={onBackToHub} />
      </div>
    );
  }

  return (
    <div data-settings-v2-page="hub">
      <HubSettings onOpenRecovery={onOpenRecovery} />
      <HubList />
      <AgentGroup />
      <ReadGroup />
    </div>
  );
}

// ── Labs ───────────────────────────────────────────────────────────

export function LabsPage() {
  return (
    <div data-settings-v2-page="labs">
      <Suspense fallback={<Loading />}>
        <LabsSettings />
      </Suspense>
    </div>
  );
}
