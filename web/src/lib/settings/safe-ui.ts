const FLAG = "safe_ui";

export function isSafeUiMode(search: string): boolean {
  return new URLSearchParams(search).getAll(FLAG).includes("1");
}

// Keep recovery active for this document, including after an in-app route replacement.
export const safeUiPage = typeof location !== "undefined" && isSafeUiMode(location.search);

/** Carries recovery to a new path within the same SPA. */
export function preserveSafeUi(to: string, from: Pick<Location, "href" | "search">): string {
  if (!isSafeUiMode(from.search)) return to;
  const url = new URL(to, from.href);
  url.searchParams.set(FLAG, "1");
  return url.pathname + url.search + url.hash;
}
