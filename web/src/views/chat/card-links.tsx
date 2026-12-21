// Web addresses in a waiting card's own plain words: its title, a question's body, an option's name and description
// are links (#30228). The reading and the links themselves (card-link-parts.tsx, with the chat's short-links.ts) load
// with the first card words that may hold an address: imported here, short-links.ts became a chunk of its own that the
// first screen's code named for each lazy page drawing cards, over its budget (src/startup-preload.ts FIRST_SCREEN_BUDGET).
import { lazy, Suspense, type ReactNode } from "react";

/** `whole`: always the address as written, never its short label (words that will be sent for others to read show
 *  where every link goes). `inverse`: the words lie on an ink-filled (chosen) row, so a link keeps the row's colour. */
export type CardLinkOptions = { whole?: boolean; inverse?: boolean };

const CardLinkParts = lazy(() => import("./card-link-parts"));

/** Whether `text` may hold a web address: only words with "http://" or "https://" in them load the links' reading
 *  (an option with one lays its button under its words, Choice.tsx). */
export function mayHoldLinks(text: string | undefined): text is string {
  return !!text && /https?:\/\//.test(text);
}

/** `text` with each web address in it a link, the words as they are until the reading loads. Text with no address
 *  comes back as it is. */
export function cardLinkWords(text: string, options: CardLinkOptions = {}): ReactNode {
  if (!mayHoldLinks(text)) return text;
  return (
    <Suspense fallback={text}>
      <CardLinkParts text={text} {...options} />
    </Suspense>
  );
}
