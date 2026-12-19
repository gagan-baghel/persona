// Lazy ⋯ menu item for opening the Important turns drawer when timeline_highlights is enabled (#18867).
import { useLayoutEffect, useMemo } from "react";
import { t } from "../../i18n";
import type { HeaderMenuItem } from "./fixed-chat-placements";

type HighlightsItem = HeaderMenuItem<"important-turns">;

function highlightsMenuItems(onOpen: () => void) {
  const items: HighlightsItem[] = [{
    key: "important-turns",
    label: t("chat-navrail.important_turns"),
    icon: "list",
    onSelect: onOpen,
  }];
  return items;
}

export default function TimelineHighlightsMenuItem({ onItem, onOpen }: {
  onItem: (items: HighlightsItem[]) => void;
  onOpen: () => void;
}) {
  const items = useMemo(() => highlightsMenuItems(onOpen), [onOpen]);
  useLayoutEffect(() => {
    onItem(items);
    return () => onItem([]);
  }, [items, onItem]);
  return null;
}
