// Inside the progress summary the hub pins (#23000; since #25535 in the Summary entry's tray,
// views/shell/overlays/AssistantTrayContents.tsx), the shared renderer draws a few things as the owner chose for that card
// (option B): a section's title in its icon's color, smaller rows whose badge leads a line of theirs, no hairlines between
// rows, a button as a tinted capsule the card's width, and a mark under each block. Everywhere else (an extension's
// page) the renderer draws as it always has.
import { createContext, useContext } from "react";
import { colorOf } from "../../lib/extension-ui-colors";

/** Whether the card drawn here is the conversation's pinned summary (the Summary entry's tray, #25535). */
export const PinnedCardLook = createContext(false);

/** Whether the card drawn here is the conversation's pinned card. */
export const usePinnedCardLook = () => useContext(PinnedCardLook);

/** The attribute under each block of an open pinned card: its height ends at one of them, never through a row. */
export const PINNED_BREAK = "data-pinned-break";

/**
 * Words (a count, a section's title, a badge) in a named color on the pinned card's gray: the color taken 30% toward the
 * ink, darker in light and lighter in dark, so they hold 4.5:1 where the color itself is for marks (3:1); gray and a
 * name the web does not know read as the secondary ink. The iPhone's darker text hues (`pinnedInk`) do the same.
 */
export function pinnedInk(name?: string): string {
  const c = colorOf(name);
  return c && c !== "gray" ? `color-mix(in srgb, var(--hue-${c}) 70%, var(--ink))` : "var(--ink-2)";
}

/** A badge's words in the pinned card: its tone's text color (caution: the caution text's orange), else its named
 *  color's (`pinnedInk`). */
export function pinnedBadgeInk(badge: { tone?: string; color?: string }): string {
  if (badge.tone === "positive") return "var(--green)";
  if (badge.tone === "caution") return "var(--orange)";
  if (badge.tone === "danger") return "var(--red)";
  return pinnedInk(badge.color);
}
