// Typed client for the manager-scoped rework escalation document (#31963). The hub stores one JSON document under
// assistant.rework_escalation and serves it at /assistant/rework-escalation. An absent document comes back as an
// empty object (or null), which fetchReworkEscalation normalizes to null so parseConfig applies the off default.
import { api } from "./api";

export const REWORK_ESCALATION_PATH = "/assistant/rework-escalation";

/** The raw stored document; null when the hub has no document yet. */
export type ReworkEscalationDocument = Record<string, unknown> | null;

/** The requester shape the page's manager-scoped `scopedApi` satisfies; the global api client is the default. */
export type ReworkEscalationRequester = typeof api;

function isDocument(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value)
    && Object.keys(value as Record<string, unknown>).length > 0;
}

/**
 * Read the raw document. An absent/empty document (`{}`, `null`, empty body) resolves to `null`; a non-empty object
 * is returned untouched for parseConfig to validate field by field.
 */
export async function fetchReworkEscalation(
  signal?: AbortSignal,
  requester: ReworkEscalationRequester = api,
): Promise<ReworkEscalationDocument> {
  const doc = await requester<unknown>(REWORK_ESCALATION_PATH, { signal });
  return isDocument(doc) ? doc : null;
}

/** PUT the normalized wire document and return the document the hub stored (its validated echo). */
export function saveReworkEscalation(
  wire: Record<string, unknown>,
  signal?: AbortSignal,
  requester: ReworkEscalationRequester = api,
): Promise<Record<string, unknown>> {
  return requester<Record<string, unknown>>(REWORK_ESCALATION_PATH, { method: "PUT", json: wire, signal });
}
