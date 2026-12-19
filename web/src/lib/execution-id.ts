// Synthetic provider IDs identifying passthrough execution routes (`execution:<channel>:<runtime>`) inside the model
// panel. They exist only as UI picker keys and must never be sent to node launcher endpoints (`/launchers/{name}/...`)
// or stored as a launcher name on the hub.
export const EXECUTION_PROVIDER_PREFIX = "execution:";

export function isExecutionProviderId(id: string | undefined | null): boolean {
  return Boolean(id && id.startsWith(EXECUTION_PROVIDER_PREFIX));
}

export function executionProviderId(channel: string, runtime: string): string {
  return `${EXECUTION_PROVIDER_PREFIX}${encodeURIComponent(channel)}:${encodeURIComponent(runtime)}`;
}

export function parseExecutionProviderId(id: string | undefined | null): { channel: string; runtime: string } | null {
  if (!id || !id.startsWith(EXECUTION_PROVIDER_PREFIX)) return null;
  const rest = id.slice(EXECUTION_PROVIDER_PREFIX.length);
  const sep = rest.indexOf(":");
  if (sep <= 0 || sep === rest.length - 1) return null;
  try {
    const channel = decodeURIComponent(rest.slice(0, sep));
    const runtime = decodeURIComponent(rest.slice(sep + 1));
    return channel && runtime ? { channel, runtime } : null;
  } catch {
    return null;
  }
}
