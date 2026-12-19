// ⌘K's ways to the Terminal page on one computer (docs/web/web.md "Terminal"): "Open terminal on <computer>" for each
// online one that can keep My terminals, found only by what is typed (an empty jump lists the page once, as the Terminal
// place), and listed in ⌘⇧P's commands. Search-only code: it arrives with the opened palette (SearchSupport.ts), outside
// its idle chunk.
import { t } from "../../i18n";
import { machineWithHub } from "../../lib/mesh";
import type { MachinePanes, PaletteCommand, PlaceInput } from "../../lib/palette";
import type { Route } from "../../lib/router";
import type { Machine } from "../../lib/types";
import { placeWords } from "./PlaceWords";

/** The computers offered: the online ones, less any whose terminals ⌘K has read and no host there keeps a home space (the
 *  page lists those disabled, with why; offered here, they would open on that refusal). One not read (yet, or it could
 *  not be) is offered: the page says what it finds there. */
function offered(machines: readonly Machine[], panes: readonly MachinePanes[]): Machine[] {
  const read = new Map(panes.map((p) => [p.mid, p.homeSpace]));
  return machines.filter((m) => m.online && read.get(m.id) !== false);
}

/** One place a computer: only with something typed (placeHits then keeps the ones it matches). */
export function terminalPlaces(machines: readonly Machine[], panes: readonly MachinePanes[], text: string): PlaceInput[] {
  if (!text.trim()) return [];
  const words = placeWords("shell");
  return offered(machines, panes).map((m) => ({
    key: `shell:${m.id}`,
    title: t("palette.open_terminal_on", { computer: machineWithHub(m.id, machines as Machine[]) }),
    icon: "terminal" as const,
    to: { name: "shell", mid: m.id } as Route,
    words,
  }));
}

/** The same as commands, under `section` (the global commands'). */
export function terminalCommands(machines: readonly Machine[], panes: readonly MachinePanes[], section: string, go: (to: Route) => void): PaletteCommand[] {
  const words = placeWords("shell");
  return offered(machines, panes).map((m) => ({
    id: `app:open-terminal:${m.id}`,
    title: t("palette.open_terminal_on", { computer: machineWithHub(m.id, machines as Machine[]) }),
    section,
    icon: "terminal" as const,
    keywords: words,
    run: () => go({ name: "shell", mid: m.id }),
  }));
}
