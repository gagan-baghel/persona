import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../../i18n";
import { ApiError, credentialOwner, errorText, subscribeCredentialOwner } from "../../../lib/api";
import { extRoot } from "../../../lib/extension-api";
import {
  readCapabilitiesCatalog, readCapabilityDetail, supportsCapabilitiesCatalog, type DecodedCapabilityCatalog,
} from "../../../lib/capabilities-catalog";
import { readIntegrationDetail, readIntegrationsCatalog, supportsIntegrationsProjection } from "../../../lib/integrations-projection";
import type { IntegrationCatalog, IntegrationKind } from "../../../lib/integrations-projection-wire";
import { BUILTIN_MANAGER } from "../../../lib/manager-choice";
import { setRoster, useRoster, type ManagerList } from "../../../lib/managers";
import { currentScopedAssistantRoster, ownedAssistant, verifyScopedAssistantRoster, type ScopedAssistantClient } from "../../../lib/scoped-assistant-api";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";

/** A failed read in words: the page's own sentence (`raw` false: the assistant is offline or gone), or the error as the
 *  hub or the network gave it (`raw` true), which a list folds under "Original" (DESIGN_SYSTEM.md 3.10.1, #24539). */
type ReadFailure = { error: string; raw: boolean };
type Decision = { mode: "pending" | "capabilities" | "projection" | "legacy" } | ({ mode: "error" } & ReadFailure);

const unavailable = () => t("settings-integrations.projection_temporarily_unavailable");
const pending: Decision = { mode: "pending" };
const temporary = (error: unknown) => error instanceof ApiError && error.status === 503;
const readError = (error: unknown): ReadFailure => error instanceof ApiError && error.status === 503 &&
  (error.code === "assistant_offline" || typeof error.body.error !== "string") ? { error: unavailable(), raw: false } : { error: errorText(error), raw: true };

/** An unknown roster waits for negotiation. Only a confirmed absence selects the legacy catalog. */
export function useIntegrationProjectionMode(manager: string) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const key = JSON.stringify([owner, manager]);
  const observed = useRoster();
  const verifiedRoster = useRef<{ owner: string; value: ManagerList }>(undefined);
  const roster = currentScopedAssistantRoster() ??
    (verifiedRoster.current?.owner === owner && observed === verifiedRoster.current.value ? observed : null);
  const [checkedMode, setCheckedMode] = useState<{ key: string; decision: Decision }>();
  const [attempt, setAttempt] = useState(0);
  const target = roster?.managers.find(({ id }) => id === manager);
  const decision = checkedMode?.key === key ? checkedMode.decision : pending;

  useEffect(() => {
    const setDecision = (next: Decision, keepProjection = false) => setCheckedMode((previous) =>
      keepProjection && previous?.key === key && (previous.decision.mode === "capabilities" || previous.decision.mode === "projection")
        ? previous
        : { key, decision: next });
    const decide = (checked: ManagerList | null) => {
      const target = checked?.managers.find(({ id }) => id === manager);
      if (checked ? !target : manager !== BUILTIN_MANAGER) {
        setDecision({ mode: "error", error: t("settings-managers.err_gone"), raw: false });
      } else if (target && target.online !== true) {
        // The roster only advertises a connected assistant's capabilities. Keep a known projection.
        setDecision({ mode: "error", error: unavailable(), raw: false }, true);
      } else if (supportsCapabilitiesCatalog(checked, manager)) {
        setDecision({ mode: "capabilities" });
      } else {
        setDecision({ mode: supportsIntegrationsProjection(checked, manager) ? "projection" : "legacy" });
      }
    };
    if (roster && (!target || target.online === true)) {
      decide(roster);
      return;
    }
    let active = true;
    void verifyScopedAssistantRoster().then(
      (checked) => {
        if (!active) return;
        const wasOffline = observed?.managers.some((target) => target.id === manager && target.online === false);
        if (checked && (!observed || wasOffline && checked.managers.some((target) => target.id === manager && target.online))) {
          verifiedRoster.current = { owner, value: checked };
          setRoster(checked);
        }
        decide(checked);
      },
      (error: unknown) => {
        if (active) setDecision({ mode: "error", ...readError(error) }, temporary(error));
      },
    );
    return () => { active = false; };
  }, [roster, observed, manager, target, owner, key, attempt]);

  const retry = useCallback(() => {
    setCheckedMode(undefined);
    setAttempt((n) => n + 1);
  }, []);
  const staleLegacy = decision.mode === "legacy" && roster &&
    (target?.online !== true || target.integrations_projection_v1 === true || target.capabilities_catalog_v1 === true);
  const staleProjection = decision.mode === "projection" && roster && target?.capabilities_catalog_v1 === true;
  return {
    ...(staleLegacy || staleProjection ? pending : decision),
    retry,
  };
}

type IntegrationRead<T> = { key: string; routing: string; attempt: number; value?: T; error?: string; errorRaw?: boolean };

export function useIntegrationRead<T>(
  manager: string, kind: string, id: string, read?: (client: ScopedAssistantClient, fresh: boolean) => Promise<T>,
  keepWhileUnavailable?: (value: T) => boolean,
) {
  const { client, routing } = useScopedAssistant(ownedAssistant(manager), kind, id);
  const [attempt, setAttempt] = useState(0);
  const readAttempt = useRef(0);
  const [snapshot, setSnapshot] = useState<IntegrationRead<T>>();
  const refresh = useCallback(() => setAttempt((n) => n + 1), []);

  useEffect(() => {
    if (!read) {
      setSnapshot(undefined);
      return;
    }
    let active = true;
    const request = { key: client.key, routing, attempt };
    const fresh = readAttempt.current !== attempt;
    readAttempt.current = attempt;
    void read(client, fresh).then(
      (value) => { if (active) setSnapshot({ ...request, value }); },
      (error: unknown) => {
        if (!active) return;
        const failure = readError(error);
        setSnapshot((previous) => ({
          ...request, value: temporary(error) && previous?.key === request.key ? previous.value : undefined,
          error: failure.error, errorRaw: failure.raw,
        }));
      },
    );
    return () => { active = false; };
  }, [client, routing, read, attempt]);

  const current = read && snapshot?.key === client.key ? snapshot : undefined;
  const loading = !!read && (!current || current.routing !== routing || current.attempt !== attempt);
  const value = current?.value;
  const visible = value !== undefined && (loading || current?.error) && keepWhileUnavailable && !keepWhileUnavailable(value)
    ? undefined : value;
  const error = !loading || visible !== undefined ? current?.error : undefined;
  return { value: visible, error, errorRaw: error !== undefined && current?.errorRaw === true, loading, refresh };
}

const catalogHasRows = (value: IntegrationCatalog) => value.items.some((item) => item.availability.state !== "module_off");
const capabilitiesHasRows = (value: DecodedCapabilityCatalog) => value.items.length > 0;

export function useIntegrationCatalogProjection(manager: string, enabled: boolean) {
  return useIntegrationRead(manager, "integrations", "", enabled ? readIntegrationsCatalog : undefined, catalogHasRows);
}

export function useCapabilitiesCatalogProjection(manager: string, enabled: boolean) {
  return useIntegrationRead(manager, "capabilities", "", enabled ? readCapabilitiesCatalog : undefined, capabilitiesHasRows);
}

export function useIntegrationDetailProjection(manager: string, resource: { kind: IntegrationKind; id: string } | null) {
  const kind = resource?.kind;
  const id = resource?.id ?? "";
  const read = useCallback((client: ScopedAssistantClient, fresh: boolean) => readIntegrationDetail(client, kind!, id, fresh), [kind, id]);
  return useIntegrationRead(manager, kind ?? "", id, resource ? read : undefined);
}

export function useCapabilityDetailProjection(manager: string, resource: { kind: string; id: string } | null) {
  const kind = resource?.kind;
  const id = resource?.id ?? "";
  const read = useCallback((client: ScopedAssistantClient, fresh: boolean) => readCapabilityDetail(client, kind!, id, fresh), [kind, id]);
  return useIntegrationRead(manager, kind ? `capability:${kind}` : "", id, resource ? read : undefined);
}

export function useProjectedMarkets(manager: string, enabled: boolean) {
  const root = extRoot();
  const read = useCallback(async (client: ScopedAssistantClient, fresh: boolean) => {
    const result = await client.read<{ markets?: unknown[] }>(`${root}/-/markets`, { fresh });
    return Array.isArray(result.markets) && result.markets.length > 0;
  }, [root]);
  return useIntegrationRead(manager, "extension-markets", "", enabled ? read : undefined);
}
