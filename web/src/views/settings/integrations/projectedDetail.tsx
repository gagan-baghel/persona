import { t } from "../../../i18n";
import type { DecodedCapabilityDetail, DecodedCapabilitySection } from "../../../lib/capabilities-catalog";
import {
  INTEGRATION_CONFIGURATION_GROUPS, INTEGRATION_STATES, type IntegrationDetail, type IntegrationKind,
  type IntegrationSection, type IntegrationSectionKind,
} from "../../../lib/integrations-projection-wire";
import { readProjectedConnectors } from "../../../lib/integrations-projection";
import type { IntegrationDetailModel } from "./detailModel";
import type { IntegrationTarget } from "./model";
import { capabilityCatalogItem, capabilityLabel, projectedCatalogItem, projectionSourceErrors, projectionStatus } from "./projectedCatalog";

function readable(section: IntegrationSection) {
  return INTEGRATION_STATES.includes(section.availability.state) && section.availability.state !== "module_off" &&
    section.availability.reason !== "read_failed";
}

export function editableSection(section: IntegrationSection): boolean {
  // credentials_read_only is carried on the section for credential fields. Service controls follow edit.
  return readable(section) && section.edit === "settings" && section.availability.state !== "read_only";
}

const configurationSectionKinds: readonly IntegrationSectionKind[] = [
  "connection", "conversation_and_push", "inbox_and_sync", "extension_configuration",
];

export function projectedIntegrationTarget(model: IntegrationDetailModel, requestedChannel?: string): IntegrationTarget | null {
  const { kind, id, manager } = model.ref;
  const name = model.item?.name;
  const description = model.item?.description;
  if (kind === "push_source" || kind === "subscription") return null;
  if (kind === "builtin_module") {
    return { kind: "builtin", id, manager, name, description, connectorId: null };
  }
  const channels = model.relatedIds("conversation_and_push", "channel", []);
  const channelId = requestedChannel && channels.includes(requestedChannel) ? requestedChannel : channels[0];
  if (kind === "extension") return { kind: "extension", id, manager, name, channelId };
  const connectorId = kind === "service" && (id === "mail" || id === "lark") ? null
    : model.relatedIds("connection", "connector", [])[0] ?? null;
  return { kind: "builtin", id, manager, name, description, channelId, connectorId };
}

function readableCapabilitySection(section: DecodedCapabilitySection): boolean {
  return section.availability.state !== "module_off" && section.availability.reason !== "read_failed";
}

function editableCapabilitySection(section: DecodedCapabilitySection): boolean {
  return readableCapabilitySection(section) && section.edit === "settings" && section.availability.state !== "read_only";
}

function capabilitySectionMatches(section: DecodedCapabilitySection, kind: IntegrationSectionKind): boolean {
  switch (kind) {
    case "connection": return section.kind === "connection";
    case "conversation_and_push":
    case "inbox_and_sync":
    case "external_sources": return section.kind === "routing";
    case "extension_configuration":
    case "information_access":
    case "lifecycle": return section.kind === "configuration";
  }
}

/** Adapts `/api/v1/assistant/capabilities/{kind}/{id}` into IntegrationDetailModel (including switched-off built-in modules). */
export function capabilityDetailModel(detail: DecodedCapabilityDetail, refresh: () => void, loading: boolean): IntegrationDetailModel {
  const { item, sections } = detail;
  const catalogItem = capabilityCatalogItem(item);
  const matching = (kind: IntegrationSectionKind, resource?: IntegrationKind) =>
    sections.filter((section) => capabilitySectionMatches(section, kind) && (!resource || section.ref.kind === resource) && readableCapabilitySection(section));
  const isExtension = item.ref.kind === "extension";
  const ownSections = isExtension
    ? sections.filter((section) =>
        section.ref.kind === item.ref.kind &&
        section.ref.id === item.ref.id &&
        section.ref.manager === item.ref.manager)
    : [];
  const ownConfig = ownSections.filter((section) => section.kind === "configuration");
  const extensionLive = isExtension && item.availability.state !== "module_off" && item.availability.reason !== "read_failed";
  const extensionReadOnly = item.availability.state === "read_only" ||
    Boolean(item.relationship_issue) ||
    (ownSections.length > 0 && ownSections.every((section) => !editableCapabilitySection(section)));
  const groupsFrom = (predicate: (section: DecodedCapabilitySection) => boolean) => {
    const out = new Set<(typeof INTEGRATION_CONFIGURATION_GROUPS)[number]>();
    for (const section of ownSections) {
      if (!predicate(section)) continue;
      if (section.kind === "connection") out.add("connection");
      else if (section.kind === "routing") {
        out.add("channel");
        out.add("inbox");
      } else if (section.kind === "configuration") {
        out.add("general");
        out.add("advanced");
      }
    }
    return [...out];
  };
  const hasFailedSection = sections.some(({ availability }) => availability.reason === "read_failed");
  const configurationGroups = groupsFrom(readableCapabilitySection);
  const editableConfigurationGroups = groupsFrom(editableCapabilitySection);
  return {
    ref: item.ref,
    item: catalogItem,
    moduleOff: item.availability.state === "module_off",
    moduleLifecycle: item.module_lifecycle,
    contributions: item.contributions,
    status: projectionStatus(item.availability, item.ref),
    canShow: (kind, resource) => {
      if (extensionLive && (!resource || resource === "extension") && (kind === "lifecycle" || kind === "information_access")) {
        return true;
      }
      return matching(kind, resource).length > 0;
    },
    canEdit: (kind, resource, id) => {
      if (extensionLive && (!resource || resource === "extension") && (kind === "lifecycle" || kind === "information_access")) {
        return (!id || id === item.ref.id) && !extensionReadOnly;
      }
      return matching(kind, resource).some((s) => (!id || s.ref.id === id) && editableCapabilitySection(s));
    },
    relatedIds: (kind, resource) => matching(kind, resource).map(({ ref }) => ref.id),
    externalSources: (_, resource) => matching("external_sources", resource).filter(editableCapabilitySection).map(({ ref }) => ref.id),
    configurationGroups,
    editableConfigurationGroups,
    configurationUnavailable: ownConfig.some(({ availability }) => availability.reason === "read_failed"),
    credentialsReadOnly: matching("connection", "service")[0]?.credentials_edit === "read_only",
    readConnectors: readProjectedConnectors,
    issue: hasFailedSection || item.availability.reason === "read_failed"
      ? { text: t("settings-integrations.projection_section_error") }
      : undefined,
    refresh,
    loading,
  };
}

export function projectedDetailModel(detail: IntegrationDetail, refresh: () => void, loading: boolean): IntegrationDetailModel {
  const { item, sections } = detail;
  const matching = (kind: IntegrationSectionKind, resource?: IntegrationKind) =>
    sections.filter((section) => section.kind === kind && (!resource || section.ref.kind === resource) && readable(section));
  const configurationSections = sections.filter(({ kind, ref }) => item.ref.kind === "extension" &&
    ref.kind === item.ref.kind && ref.id === item.ref.id && ref.manager === item.ref.manager && configurationSectionKinds.includes(kind));
  const groups = (include: (section: IntegrationSection) => boolean) =>
    [...new Set(configurationSections.filter(include).flatMap((section) => section.configuration_groups ?? []))];
  return {
    ref: item.ref,
    item: projectedCatalogItem(item),
    moduleOff: item.availability.state === "module_off",
    status: projectionStatus(item.availability, item.ref),
    canShow: (kind, resource) => matching(kind, resource).length > 0,
    canEdit: (kind, resource, id) => matching(kind, resource).some((s) => (!id || s.ref.id === id) && editableSection(s)),
    relatedIds: (kind, resource) => matching(kind, resource).map(({ ref }) => ref.id),
    externalSources: (_, resource) => matching("external_sources", resource).filter(editableSection).map(({ ref }) => ref.id),
    configurationGroups: groups(readable),
    editableConfigurationGroups: groups(editableSection),
    configurationUnavailable: configurationSections.some(({ availability }) => availability.reason === "read_failed"),
    credentialsReadOnly: matching("connection", "service")[0]?.credentials_read_only,
    readConnectors: readProjectedConnectors,
    issue: detailIssue(detail),
    refresh, loading,
  };
}

const sectionLabels: Record<IntegrationSectionKind, string> = {
  connection: "settings-integrations.section_connection",
  conversation_and_push: "settings-integrations.section_channel",
  inbox_and_sync: "settings-integrations.section_inbox",
  external_sources: "settings-integrations.filter_data",
  extension_configuration: "settings-integrations.section_extension_settings",
  information_access: "settings-extensioninfoaccess.title",
  lifecycle: "settings-integrations.section_management",
};

function detailIssue(detail: IntegrationDetail): IntegrationDetailModel["issue"] {
  const sections = detail.sections.filter(({ availability }) => availability.reason === "read_failed");
  const capabilities = detail.item.capability_availability?.filter(({ availability }) => availability.reason === "read_failed") ?? [];
  const labels = new Set([
    ...sections.map(({ kind }) => t(sectionLabels[kind])),
    ...capabilities.map(({ capability }) => t(capabilityLabel[capability])),
    ...projectionSourceErrors(detail.availability),
  ]);
  if (!labels.size && detail.item.availability.reason !== "read_failed") return;
  return {
    title: labels.size ? [...labels].join(" · ") : undefined,
    text: t("settings-integrations.projection_section_error"),
  };
}
