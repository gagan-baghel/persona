/** Marks the conversation's `[data-chat-call]` with `data-chat-covered` while its stage cover holds anything, which
 *  styles.css keys the cover's rules on (#35633). A module that draws into the cover runs it while it can (in a layout
 *  effect, so the mark lands before the paint); only the cover's own children are watched, and `:empty` decides, as the
 *  rule's `:has()` did. */
export function watchStageCover(cover: HTMLDivElement | null): (() => void) | undefined {
  const call = cover?.closest("[data-chat-call]");
  if (!cover || !call) return undefined;
  const sync = () => call.toggleAttribute("data-chat-covered", !cover.matches(":empty"));
  sync();
  const observer = new MutationObserver(sync);
  observer.observe(cover, { childList: true });
  return () => {
    observer.disconnect();
    call.removeAttribute("data-chat-covered");
  };
}
