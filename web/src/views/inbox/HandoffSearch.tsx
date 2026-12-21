import { useLayoutEffect, useRef } from "react";
import { t } from "../../i18n";
import { composing } from "../../lib/send-history";
import { IconButton } from "../../ui/atoms";
import { SEARCH_FOCUS } from "../../ui/SearchField";
import { Icon } from "../../ui/icons";
import type { useHandoffPicker } from "./handoff-conversations";

export function HandoffSearch({ picker }: { picker: ReturnType<typeof useHandoffPicker> }) {
  const box = useRef<HTMLDivElement>(null);
  const current = useRef(picker);
  current.current = picker;
  // Menu handles Escape in the capture phase. Spend it first on the search, then on this level.
  useLayoutEffect(() => {
    const key = (e: KeyboardEvent) => {
      const picker = current.current;
      if (!(e.target instanceof Node) || !box.current?.contains(e.target) || composing(e)) return;
      if (e.key !== "Escape" && !(e.key === "ArrowLeft" && !picker.query)) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      if (picker.query) picker.setQuery("");
      else picker.collapse();
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, []);
  const label = t(picker.group === "agents" ? "inbox-quick.search_agents" : "inbox-quick.search_chats");
  return (
    <div ref={box} className="flex items-center gap-1">
      <IconButton icon="chevronLeft" label={t("inbox-quick.back")} onClick={picker.collapse} />
      <label className={`flex h-8 min-w-0 flex-1 items-center gap-2 rounded-control bg-inset px-2.5 shadow-hairline ${SEARCH_FOCUS}`}>
        <Icon name="search" size={13} className="shrink-0 text-ink-3" />
        <input type="search" autoFocus value={picker.query} onChange={(e) => picker.setQuery(e.currentTarget.value)}
          aria-label={label} placeholder={label} className="min-w-0 flex-1 bg-transparent text-meta text-ink outline-none placeholder:text-ink-3" />
      </label>
    </div>
  );
}
