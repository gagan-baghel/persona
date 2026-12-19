/** Where an outward link or picture really goes, in a few words (#24195): an address's host, any other kind as written. */
export function outwardPlace(href: string | undefined): string {
  if (!href) return "";
  try {
    const url = new URL(href);
    return url.protocol === "http:" || url.protocol === "https:" ? url.host : href;
  } catch {
    return href;
  }
}
