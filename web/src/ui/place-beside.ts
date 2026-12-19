// Where a chip's card goes (ui/useHoverPopover.ts): its own module, so only the lazily loaded cards carry it and the
// first screen, which draws the chips, does not.

/** Where a card goes beside its chip: on the `prefer` side while `minRoom` fits there, else on the side with more room;
 *  its left edge under the chip's, kept `edge` inside the window, and at most `maxHeight` tall. */
export function placeBeside(anchor: DOMRect, width: number, { prefer = "below", minRoom = 200, maxHeight = 420, edge = 8, gap = 6 }: {
  prefer?: "below" | "above"; minRoom?: number; maxHeight?: number; edge?: number; gap?: number;
} = {}): { left: number; top?: number; bottom?: number; maxHeight: number } {
  const w = Math.min(width, Math.max(200, window.innerWidth - edge * 2));
  const left = Math.round(Math.min(Math.max(anchor.left, edge), Math.max(edge, window.innerWidth - w - edge)));
  const below = window.innerHeight - anchor.bottom - gap - edge;
  const above = anchor.top - gap - edge;
  const goBelow = prefer === "below" ? below >= minRoom || below >= above : !(above >= minRoom || above >= below);
  return goBelow
    ? { left, top: Math.round(anchor.bottom + gap), maxHeight: Math.round(Math.min(maxHeight, below)) }
    : { left, bottom: Math.round(window.innerHeight - anchor.top + gap), maxHeight: Math.round(Math.min(maxHeight, above)) };
}
