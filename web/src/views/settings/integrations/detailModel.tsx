import { t } from "../../../i18n";
import type { CapabilityContribution, CapabilityModuleLifecycle } from "../../../lib/capabilities-catalog-wire";
import type { ChannelDetail } from "../../../lib/channels";
import type { HubConnector } from "../../../lib/connectors";
import type { IntegrationConfigurationGroup, IntegrationKind, IntegrationSectionKind } from "../../../lib/integrations-projection-wire";
import type { ScopedAssistantClient } from "../../../lib/scoped-assistant-api";
import { Button } from "../../../ui/atoms";
import { Group, SettingsHint } from "../SettingsParts";
import type { IntegrationItem, IntegrationTone } from "./catalog";
import type { IntegrationResourceIdentity } from "./model";

export interface IntegrationDetailModel {
  ref: IntegrationResourceIdentity;
  item?: IntegrationItem;
  moduleOff?: boolean;
  moduleLifecycle?: CapabilityModuleLifecycle;
  contributions?: readonly CapabilityContribution[];
  status?: { text: string; tone: IntegrationTone };
  canShow(section: IntegrationSectionKind, kind?: IntegrationKind): boolean;
  canEdit(section: IntegrationSectionKind, kind?: IntegrationKind, id?: string): boolean;
  relatedIds(section: IntegrationSectionKind, kind: IntegrationKind, idsFromDomain: readonly string[]): readonly string[];
  externalSources(idsFromDomain: readonly string[], kind?: IntegrationKind): readonly string[];
  configurationGroups: readonly IntegrationConfigurationGroup[];
  editableConfigurationGroups: readonly IntegrationConfigurationGroup[];
  configurationUnavailable?: boolean;
  credentialsReadOnly?: boolean;
  readConnectors(client: ScopedAssistantClient, fresh?: boolean): Promise<HubConnector[]>;
  issue?: { title?: string; text: string };
  refresh: () => void;
  loading: boolean;
}

export function withChannelAccess<T extends { detail: ChannelDetail | null }>(ctl: T, model: IntegrationDetailModel): T {
  const { detail } = ctl;
  return detail && !model.canEdit("conversation_and_push", "channel", detail.id)
    ? { ...ctl, detail: { ...detail, read_only: true } }
    : ctl;
}

export function IntegrationReadProblem({ text, retry, title, busy }: { text: string; retry: () => void; title?: string; busy?: boolean }) {
  return (
    <Group title={title}>
      <SettingsHint alert>{text}</SettingsHint>
      <div className="px-4 py-2.5">
        <Button className="min-h-11" onClick={retry} busy={busy}>{t("sidebar.retry")}</Button>
      </div>
    </Group>
  );
}
