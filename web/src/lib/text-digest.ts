/** The hex SHA-256 of a text's UTF-8; empty when Web Crypto is unavailable on this origin. */
export async function sha256Hex(text: string): Promise<string> {
  if (!globalThis.crypto?.subtle) return "";
  const sum = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
  return [...new Uint8Array(sum)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

/** A revision of the snapshot we read, not a revision reported by its source. */
export async function snapshotRevision(text: string): Promise<string | undefined> {
  const digest = await sha256Hex(text).catch(() => "");
  return digest ? `sha256:${digest}` : undefined;
}
