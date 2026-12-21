// Prefer the Hub's delivery auth projection; older Hubs get a scoped, read-only connector fallback.
import { useEffect, useState } from "react";
import type { api } from "./api";
import type { GitHubAuth } from "./connectors";
import { githubAuthStatusFromConnector } from "./delivery-verification";
import type { GitHubAuthStatus } from "./types";

export interface DeliveryGateAuthProfile {
  delivery_gate?: string;
  github_auth_status?: GitHubAuthStatus;
}

export function useDeliveryGateAuthStatus(
  manager: string,
  info: DeliveryGateAuthProfile | null,
  scopedApi: typeof api,
): GitHubAuthStatus | undefined {
  const hubStatus = info?.github_auth_status;
  const deliveryGate = info?.delivery_gate;
  const shouldRead = typeof deliveryGate === "string" && hubStatus === undefined;
  const requestKey = shouldRead ? JSON.stringify([manager, deliveryGate]) : "";
  const [fallback, setFallback] = useState<{ key: string; status: GitHubAuthStatus | null } | null>(null);

  useEffect(() => {
    if (!shouldRead) return;
    const controller = new AbortController();
    let live = true;
    scopedApi<GitHubAuth>("/connectors/github/auth", { signal: controller.signal, dedupe: false }).then(
      (auth) => {
        if (live && !controller.signal.aborted) {
          setFallback({ key: requestKey, status: githubAuthStatusFromConnector(auth) });
        }
      },
      () => {
        // Missing routes, offline Hubs, and transient failures are not evidence of missing authentication.
        if (live && !controller.signal.aborted) setFallback({ key: requestKey, status: null });
      },
    );
    return () => {
      live = false;
      controller.abort();
    };
  }, [requestKey, scopedApi, shouldRead]);

  if (hubStatus !== undefined) return hubStatus;
  if (!shouldRead || fallback?.key !== requestKey) return undefined;
  return fallback.status ?? undefined;
}
