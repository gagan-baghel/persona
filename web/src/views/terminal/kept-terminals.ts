// The terminals a page keeps attached behind the one on screen (lib/terminals.ts keepRecent): going back to one is
// instant, and they are let go when the page is hidden. The standalone terminal (/terminal/<mid>/<id>) and the Terminal
// page (/shell) keep theirs the same way.
import { useCallback, useEffect, useRef, useState } from "react";
import { keepOnlyShown, keepRecent, sameTerminal, type OpenTerminal } from "../../lib/terminals";

/** The kept terminals, in the order they were first opened (a layer never moves in the page, so none is mounted again),
 *  and `drop` to let one go. */
export function useKeptTerminals(shown: OpenTerminal | undefined): { kept: OpenTerminal[]; drop: (item: OpenTerminal) => void } {
  const [open, setOpen] = useState<OpenTerminal[]>([]);
  const shownKey = shown ? `${shown.mid}\n${shown.id}` : "";
  useEffect(() => {
    if (shown) setOpen((list) => keepRecent(list, shown));
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the key describes the open terminal
  }, [shownKey]);
  const current = useRef(shown);
  current.current = shown;
  useEffect(() => {
    const hide = () => document.visibilityState === "hidden" && setOpen((list) => keepOnlyShown(list, current.current));
    document.addEventListener("visibilitychange", hide);
    return () => document.removeEventListener("visibilitychange", hide);
  }, []);
  const opened = useRef(new Map<string, number>());
  const kept = [...open].sort((a, b) => {
    for (const item of [a, b]) if (!opened.current.has(`${item.mid}\n${item.id}`)) opened.current.set(`${item.mid}\n${item.id}`, opened.current.size);
    return opened.current.get(`${a.mid}\n${a.id}`)! - opened.current.get(`${b.mid}\n${b.id}`)!;
  });
  const drop = useCallback((item: OpenTerminal) => setOpen((list) => list.filter((x) => !sameTerminal(x, item))), []);
  return { kept, drop };
}
