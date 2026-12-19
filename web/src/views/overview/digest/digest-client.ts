// Typed client for the server-owned overview digest (PR-D2). Mirrors Home.tsx's useRoutines call: the page is
// served by the hub same-origin, api() prefixes /api/v1, and the chosen manager header routes the relay.
import { api } from "../../../lib/api";
import { chosenManager, stampedHeaders } from "../../../lib/manager-choice";
import type { DigestAxis, OverviewDigest } from "./digest-types";

export const DIGEST_PATH = "/assistant/overview-digest";

export function digestQuery(axis: DigestAxis, limit?: number): string {
  const q = new URLSearchParams({ axis });
  if (limit && limit > 0) q.set("limit", String(limit));
  return `${DIGEST_PATH}?${q.toString()}`;
}

export function fetchOverviewDigest(axis: DigestAxis, limit = 10): Promise<OverviewDigest> {
  return api<OverviewDigest>(digestQuery(axis, limit), {
    headers: stampedHeaders(chosenManager() ?? undefined),
  });
}
