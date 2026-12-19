import { useCallback, useEffect, useMemo } from "react";
import { t } from "../../../i18n";
import type { IntegrationCategoryMeta } from "../../../lib/capabilities-catalog-wire";
import { hubHasExt } from "../../../lib/extension-api";
import { onAuthChange } from "../../../lib/extension-auth";
import { watchOperations } from "../../../lib/extension-operations";
import { EXTENSIONS_CHANGED } from "../../../lib/extension-prompts";
import type { IntegrationKind } from "../../../lib/integrations-projection-wire";
import { sameManager } from "../../../lib/manager-choice";
import { isResumed } from "../../../lib/reconnect";
import { ownedAssistant } from "../../../lib/scoped-assistant-api";
import { isIntegrationDetailRoute, type IntegrationsRoute } from "../../../lib/settings-href";
import { onHubEvent, useStore } from "../../../lib/store";
import { useInboxSourcesShown, useSubscriptionsShown } from "../../../lib/subscriptions";
import { isIntegrationRowSelected, resolveIntegrationTarget, resolveSourceItem, type IntegrationItem } from "./catalog";
import { legacyDetailModel, legacyDetailModuleOff, legacyDetailTarget, readLegacySettingsAccess, useLegacyCatalogAdapter } from "./compat/legacy-catalog-adapter";
import { legacyModuleItems, readLegacyModules } from "./compat/legacy-modules";
import { capabilityDetailModel, projectedDetailModel, projectedIntegrationTarget } from "./projectedDetail";
import { integrationResourceKey } from "./model";
import {
  capabilityCatalogItem, capabilityResource, projectedCatalogItem, projectedResource, projectionSourceErrors,
} from "./projectedCatalog";
import {
  useCapabilitiesCatalogProjection, useCapabilityDetailProjection, useIntegrationCatalogProjection,
  useIntegrationDetailProjection, useIntegrationProjectionMode, useIntegrationRead, useProjectedMarkets,
} from "./useIntegrationProjection";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";

const EMPTY: IntegrationItem[] = [];
const EMPTY_CATEGORIES: readonly IntegrationCategoryMeta[] = [];

/** Negotiates one reader per assistant (`capabilities_catalog_v1` -> `integrations_projection_v1` -> legacy) and exposes a common catalog and detail to Settings. */
export function useIntegrationData(route: IntegrationsRoute, manager: string, split: boolean, crossAssistant: boolean) {
  const { view } = route;
  const sourceState = view.kind === "source" ? view.state : undefined;
  const showDetail = isIntegrationDetailRoute(view);
  const mode = useIntegrationProjectionMode(manager);
  const legacy = mode.mode === "legacy";
  const capabilities = mode.mode === "capabilities";
  const projected = mode.mode === "projection";
  const moduleId = view.kind === "builtin_module" ? view.id : undefined;
  const needsCatalog = view.kind === "list" || split || view.kind === "source" || view.kind === "builtin";
  const projectCapabilitiesCatalog = capabilities && (needsCatalog || !!moduleId);
  const projectV1Catalog = projected && needsCatalog;
  const projectCatalog = projectCapabilitiesCatalog || projectV1Catalog;
  const needsLegacyModules = (legacy || projected) && (view.kind === "list" || split || !!moduleId);
  const hasExtensions = useStore((s) => hubHasExt(s.features, "manager"));
  const hasSubscriptions = useSubscriptionsShown();
  const hasInboxSources = useInboxSourcesShown();

  const { client } = useScopedAssistant(ownedAssistant(manager), "integrations", "catalog");
  const legacyCatalog = useLegacyCatalogAdapter(legacy, client);
  const checkLegacyAccess = legacy && showDetail && !moduleId;
  const legacyAccess = useIntegrationRead(manager, "legacy-integration-access", "", checkLegacyAccess ? readLegacySettingsAccess : undefined);
  const legacyModules = useIntegrationRead(manager, "legacy-module-switches", "", needsLegacyModules ? readLegacyModules : undefined);
  const capCatalog = useCapabilitiesCatalogProjection(manager, projectCapabilitiesCatalog);
  const v1Catalog = useIntegrationCatalogProjection(manager, projectV1Catalog);
  const markets = useProjectedMarkets(manager, projectCatalog && hasExtensions && !crossAssistant);

  // A failed list read still allows a direct detail request on this assistant.
  const capItems = capCatalog.value?.items ?? (capCatalog.error ? [] : undefined);
  const capResource = capabilities ? capabilityResource(view, capItems) : null;
  const v1Resource = projected ? projectedResource(view, v1Catalog.value?.items) : null;
  const useCapabilityDetail = capabilities && showDetail && Boolean(capResource);
  const useV1Detail = projected && showDetail && Boolean(v1Resource);

  const catalogReadyForSource = capabilities ? Boolean(capCatalog.value) : Boolean(v1Catalog.value);
  const capDetail = useCapabilityDetailProjection(manager, useCapabilityDetail && (!sourceState || catalogReadyForSource) ? capResource : null);
  const v1Detail = useIntegrationDetailProjection(manager, useV1Detail && (!sourceState || catalogReadyForSource) ? v1Resource : null);

  const refreshCapCatalog = capCatalog.refresh;
  const refreshV1Catalog = v1Catalog.refresh;
  const refreshMarkets = markets.refresh;
  const refreshCapDetail = capDetail.refresh;
  const refreshV1Detail = v1Detail.refresh;
  const refreshLegacy = legacyCatalog.refresh;
  const refreshAccess = legacyAccess.refresh;
  const refreshLegacyModules = legacyModules.refresh;
  const refreshLegacySubscriptions = legacyCatalog.refreshSubscriptions;
  const reloadDetail = useCallback(() => {
    if (useCapabilityDetail) refreshCapDetail();
    if (useV1Detail) refreshV1Detail();
    if (projectCapabilitiesCatalog) refreshCapCatalog();
    if (projectV1Catalog) refreshV1Catalog();
    if (checkLegacyAccess) refreshAccess();
    if (needsLegacyModules) refreshLegacyModules();
  }, [
    checkLegacyAccess, useCapabilityDetail, useV1Detail, projectCapabilitiesCatalog, projectV1Catalog,
    needsLegacyModules, refreshLegacyModules, refreshCapDetail, refreshV1Detail, refreshCapCatalog, refreshV1Catalog, refreshAccess,
  ]);
  const reloadCatalog = useCallback(() => {
    reloadDetail();
    if (legacy) void refreshLegacy();
    if (projectCatalog) refreshMarkets();
  }, [legacy, projectCatalog, refreshMarkets, refreshLegacy, reloadDetail]);

  useEffect(() => {
    if (!(legacy || projectCatalog) || !(hasSubscriptions || hasInboxSources)) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const off = onHubEvent("subscription", () => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        if (projectCapabilitiesCatalog) refreshCapCatalog();
        else if (projectV1Catalog) refreshV1Catalog();
        else void refreshLegacySubscriptions();
      }, 1000);
    });
    return () => {
      clearTimeout(timer);
      off();
    };
  }, [
    hasSubscriptions, hasInboxSources, legacy, projectCatalog, projectCapabilitiesCatalog, projectV1Catalog,
    refreshCapCatalog, refreshV1Catalog, refreshLegacySubscriptions,
  ]);

  // Coalesce operation notices that describe the same install, upgrade or uninstall.
  useEffect(() => {
    let active = true;
    let queued = false;
    const again = () => {
      if (queued) return;
      queued = true;
      queueMicrotask(() => {
        queued = false;
        if (active) reloadCatalog();
      });
    };
    window.addEventListener(EXTENSIONS_CHANGED, again);
    const stop = watchOperations(() => {});
    return () => {
      active = false;
      window.removeEventListener(EXTENSIONS_CHANGED, again);
      stop();
    };
  }, [reloadCatalog]);

  useEffect(() => onAuthChange((_id, _auth, from) => {
    if ((projectCatalog || useCapabilityDetail || useV1Detail) && from === manager) reloadDetail();
  }), [projectCatalog, useCapabilityDetail, useV1Detail, manager, reloadDetail]);
  useEffect(() => {
    if (!(capabilities || needsLegacyModules)) return;
    return onHubEvent("assistant_settings", (event) => {
      if (event.manager === manager) reloadDetail();
    });
  }, [capabilities, needsLegacyModules, manager, reloadDetail]);
  useEffect(() => onHubEvent("hello", (m) => !isResumed(m) && reloadCatalog()), [reloadCatalog]);

  // Pure capabilities catalog preserves switched-off built-in modules (`module_off`) so users can discover and open them.
  const capabilityRows = useMemo(() => capCatalog.value?.items.map(capabilityCatalogItem) ?? EMPTY, [capCatalog.value]);
  const v1Rows = useMemo(() => v1Catalog.value?.items.filter((item) => item.availability.state !== "module_off").map(projectedCatalogItem)
    ?? EMPTY, [v1Catalog.value]);
  const moduleRows = useMemo(() => legacyModules.value ? legacyModuleItems(manager, legacyModules.value) : EMPTY,
    [manager, legacyModules.value]);
  const catalogItems = legacy ? legacyCatalog.items : capabilities ? capabilityRows : v1Rows;
  const items = useMemo(() => moduleRows.length ? [...catalogItems, ...moduleRows] : catalogItems, [catalogItems, moduleRows]);
  const categories = capabilities ? (capCatalog.value?.categories ?? EMPTY_CATEGORIES) : EMPTY_CATEGORIES;

  const legacyTarget = legacy && showDetail && !moduleId && resolveIntegrationTarget(route, catalogItems, manager);
  const local = legacyTarget ? legacyDetailTarget(legacyTarget, manager) : undefined;
  const legacyModule = moduleId ? moduleRows.find(({ id }) => id === moduleId) : undefined;
  const fullAccess = !legacyAccess.error && legacyAccess.value === true;
  const loadModel = useMemo(() => {
    if (useCapabilityDetail && capDetail.value) {
      return capabilityDetailModel(capDetail.value, reloadDetail, capDetail.loading);
    }
    if (useV1Detail && v1Detail.value) {
      return projectedDetailModel(v1Detail.value, reloadDetail, v1Detail.loading);
    }
    if (legacyModule?.ref) {
      return {
        ...legacyDetailModel(legacyModule.ref, false, reloadDetail, legacyModules.loading),
        item: legacyModule,
        moduleOff: !legacyModule.moduleLifecycle?.loaded,
        moduleLifecycle: legacyModule.moduleLifecycle,
      };
    }
    return undefined;
  }, [useCapabilityDetail, capDetail.value, capDetail.loading, useV1Detail, v1Detail.value, v1Detail.loading,
    legacyModule, legacyModules.loading, reloadDetail]);
  const model = loadModel ?? (local && {
    ...legacyDetailModel(local.ref, fullAccess, reloadDetail, legacyAccess.loading),
    moduleOff: legacyDetailModuleOff(local.target, legacyCatalog.hasMail, legacyCatalog.larkModule),
  });
  const target = loadModel ? projectedIntegrationTarget(loadModel, view.kind === "channel" ? view.id : undefined)
    : local?.target;
  const activeResource = useCapabilityDetail ? capResource : v1Resource;
  const ready = moduleId ? Boolean(loadModel) : legacy || (capabilities || projected) && (!activeResource || Boolean(loadModel));
  const sourceItem = legacy ? resolveSourceItem(route, items, manager)
    : loadModel?.ref.kind === activeResource?.kind && loadModel?.ref.id === activeResource?.id ? loadModel?.item : undefined;
  const source = sourceState && ready ? {
    state: sourceState,
    item: sourceItem || null,
    key: integrationResourceKey(manager, loadModel?.ref.kind === "subscription" ? "subscription" : "push_source",
      activeResource?.id ?? sourceItem?.id ?? sourceState),
    // Connector and extension source settings are addressed directly on the domain UI.
    editable: loadModel
      ? Boolean(activeResource && loadModel.canEdit("inbox_and_sync", activeResource.kind as IntegrationKind, activeResource.id))
      : capabilities || projected || fullAccess,
    model: loadModel,
  } : null;
  const selected = (item: IntegrationItem) => {
    if (item.ref && loadModel) {
      return item.ref.manager === loadModel.ref.manager && item.ref.kind === loadModel.ref.kind && item.ref.id === loadModel.ref.id;
    }
    if (item.ref && "id" in view) return view.kind === item.view.kind && view.id === item.id;
    return isIntegrationRowSelected(route, item, manager);
  };

  const errors = legacy ? legacyCatalog.errors : projected ? projectionSourceErrors(v1Catalog.value?.availability ?? []) : [];
  const loaded = legacy ? legacyCatalog.loaded : capabilities ? Boolean(capCatalog.value) : Boolean(v1Catalog.value);
  const activeCatalogError = capabilities ? capCatalog.error : v1Catalog.error;
  const activeCatalogErrorRaw = capabilities ? capCatalog.errorRaw : v1Catalog.errorRaw;
  const activeCatalogLoading = capabilities ? capCatalog.loading : v1Catalog.loading;
  const activeDetailError = useCapabilityDetail ? capDetail.error : v1Detail.error;
  const moduleDetailError = moduleId && !ready
    ? capabilities ? capCatalog.error
      : legacyModules.error ?? (needsLegacyModules && !legacyModules.loading
        ? t(legacyModules.value === null ? "settings-features.manager_modules_unsupported" : "settings-extensions.unavailable")
        : undefined)
    : undefined;
  return {
    items, selected, counts: projected && !moduleRows.length ? v1Catalog.value?.counts : undefined,
    categories, supportsCategories: capabilities, catalogMode: mode.mode, hasInboxSources,
    hasFeishuBot: loaded
      ? items.some((it) => it.kind === "builtin" && it.id === "feishu-bot" && it.availabilityState !== "module_off" && sameManager(it.manager, manager))
      : legacyCatalog.larkModule,
    loaded, canShowEmpty: loaded && !legacyModules.loading && (legacy || capabilities || !errors.length),
    loading: legacyModules.loading || (legacy ? legacyCatalog.loading : activeCatalogLoading || mode.mode === "pending"),
    markets: legacy ? legacyCatalog.markets : markets.value,
    errors: legacyModules.error ? [...errors, legacyModules.error] : errors,
    error: mode.mode === "error" ? mode.error : activeCatalogError,
    /** `error` is the hub's or the network's text, not the page's own sentence: a list folds it (#24539). */
    errorRaw: mode.mode === "error" ? mode.raw : activeCatalogErrorRaw,
    refresh: mode.mode === "error" ? mode.retry : reloadCatalog,
    detail: {
      ready, model, target: target && { ...target, manager }, source,
      error: mode.mode === "error" ? mode.error : activeDetailError ?? moduleDetailError ??
        (sourceState && !catalogReadyForSource ? activeCatalogError : undefined),
      refresh: mode.mode === "error" ? mode.retry : reloadDetail,
    },
  };
}
