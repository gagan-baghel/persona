// Direct block-to-image share entry (#27075): chat message views (SegmentView and PinnedMessagePanel) provide a
// callback so rich blocks (Mermaid diagrams/source, fenced code blocks, and Markdown tables) can open Share-Image
// Studio in one click without dragging across SVG or code chrome. Kept tiny with zero heavy imports so every
// non-chat Markdown surface (including ExportImage itself and public share pages) sees null and renders no button.
import { createContext, useContext } from "react";

export type BlockShareHandler = (element: HTMLElement) => void;

export const BlockShareContext = createContext<BlockShareHandler | null>(null);

export function useBlockShare(): BlockShareHandler | null {
  return useContext(BlockShareContext);
}
