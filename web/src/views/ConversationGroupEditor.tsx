// New group / Edit group (#25940): a name and one of eight colors, in a small card beside what opened it (a chat row, a
// group's ✎) and in a bottom sheet on a phone (Dialog). A new group is created with Enter or Create; an edit applies a
// color at once and a name with Enter or on closing (Escape drops the typed name). Loaded on the first group action.
import { useCallback, useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import { GROUP_COLORS, nextGroupColor } from "../lib/conversation-groups";
import { groupOf, moveGroupTo } from "../lib/conversation-group-actions";
import { captureGroupWrite, groupWriteCurrent, scopeCurrent } from "../lib/conversation-groups-scope";
import { moveToGroup, renameGroup, saveGroups, ungroup } from "../lib/conversation-groups-save";
import type { GroupEditorSource } from "./use-sidebar-groups";
import { hue } from "../lib/extension-ui-colors";
import { composing } from "../lib/send-history";
import type { ConversationGroup, ConversationGroupColor, Session } from "../lib/types";
import { Button, cx, Dialog } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { placeMenu, SHEET_QUERY, useEscapeClose, useMedia, type MenuPlace } from "../ui/overlay";
import { SEARCH_FOCUS } from "../ui/SearchField";
import { dismissRowHover } from "./SidebarRowHover";

/** The most characters a group's name (a tag) keeps: the hub's convtags.TagMaxRunes. */
const NAME_MAX = 32;
const WIDTH = 264;

const colorName = (c: ConversationGroupColor): string => ({
  gray: t("conversation-groups.color_gray"), blue: t("conversation-groups.color_blue"), green: t("conversation-groups.color_green"),
  amber: t("conversation-groups.color_amber"), orange: t("conversation-groups.color_orange"), pink: t("conversation-groups.color_pink"),
  purple: t("conversation-groups.color_purple"), teal: t("conversation-groups.color_teal"),
})[c];

export interface ConversationGroupEditorProps {
  mode: "new" | "edit";
  anchor: HTMLElement;
  /** Edit: the group being edited. */
  group?: ConversationGroup;
  groups: readonly ConversationGroup[];
  /** New: the sidebar's chats and the one being grouped: the tags in use that are not groups yet are offered as names,
   *  and a name other chats already carry says they join too. */
  conversations?: readonly Pick<Session, "session_id" | "tags">[];
  chatId?: string;
  pending?: boolean;
  onCreate?: (name: string, color: ConversationGroupColor) => void;
  onRename?: (name: string) => void;
  onColor?: (color: ConversationGroupColor) => void;
  onMove?: (by: -1 | 1) => void;
  onUngroup?: () => void;
  onClose: () => void;
}

export function ConversationGroupEditor(p: ConversationGroupEditorProps) {
  const sheet = useMedia(SHEET_QUERY);
  const editing = p.mode === "edit";
  const [name, setName] = useState(p.group?.tag ?? "");
  const [color, setColor] = useState<ConversationGroupColor>(p.group?.color ?? nextGroupColor(p.groups));
  const panel = useRef<HTMLDivElement>(null);
  const [place, setPlace] = useState<MenuPlace | null>(null);

  const trimmed = name.trim();
  const tooLong = Array.from(trimmed).length > NAME_MAX;
  const taken = editing && trimmed !== p.group?.tag && p.groups.some((g) => g.tag === trimmed);
  const error = tooLong ? t("conversation-groups.too_long", { max: NAME_MAX }) : taken ? t("conversation-groups.name_taken") : "";
  const offered = useMemo(() => (editing ? [] : tagsNotGrouped(p.conversations ?? [], p.groups)), [editing, p.conversations, p.groups]);
  const joining = !editing && trimmed && !p.groups.some((g) => g.tag === trimmed)
    // a chat already in another group stays there (one group per chat): only the ungrouped ones join
    ? (p.conversations ?? []).filter((c) => c.session_id !== p.chatId && c.tags?.includes(trimmed) && !groupOf(c.tags, p.groups)).length
    : 0;
  const canSubmit = !p.pending && trimmed !== "" && !error;

  // Enter, Create / Done, or closing an edit: a changed, valid name is saved; nothing else is.
  const finish = useCallback((save: boolean) => {
    if (save && p.pending) return;
    if (save && canSubmit) {
      if (!editing) p.onCreate?.(trimmed, color);
      else if (trimmed !== p.group?.tag) p.onRename?.(trimmed);
    }
    p.onClose();
  }, [canSubmit, editing, trimmed, color, p]);

  useEscapeClose(!sheet, () => finish(false));
  useLayoutEffect(() => {
    dismissRowHover(); // a row's hover card would cover the editor
    if (sheet) return;
    const measure = () => setPlace(placeMenu(p.anchor.getBoundingClientRect(), panel.current?.offsetHeight ?? 200, {
      width: WIDTH, align: "left", side: "bottom", screenW: window.innerWidth, screenH: window.innerHeight, beside: true,
    }));
    measure();
    const outside = (e: PointerEvent) => {
      if (panel.current?.contains(e.target as Node) || p.anchor.contains(e.target as Node)) return;
      finish(editing); // an edit keeps what was typed; a new group needs Enter or Create
    };
    window.addEventListener("resize", measure);
    document.addEventListener("pointerdown", outside);
    return () => {
      window.removeEventListener("resize", measure);
      document.removeEventListener("pointerdown", outside);
    };
  }, [sheet, p.anchor, finish, editing]);

  const pick = (c: ConversationGroupColor) => {
    setColor(c);
    if (editing && c !== p.group?.color) p.onColor?.(c);
  };

  const field = (
    <label className={cx("flex h-8 shrink-0 items-center gap-2 bg-inset px-2.5 shadow-hairline", sheet ? "rounded-control" : "rounded-chip", SEARCH_FOCUS)}>
      <Icon name="tag" size={13} stroke={2} className="shrink-0 text-ink-3" />
      <input
        value={name}
        autoFocus={!sheet}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Enter" || composing(e.nativeEvent)) return;
          e.preventDefault();
          if (canSubmit) finish(true);
        }}
        placeholder={t("conversation-groups.name_placeholder")}
        aria-label={t("conversation-groups.name_placeholder")}
        aria-invalid={error ? true : undefined}
        className="min-w-0 flex-1 bg-transparent text-tree-row text-ink outline-none placeholder:text-ink-3"
      />
    </label>
  );
  const swatches = (
    <div role="radiogroup" aria-label={t("conversation-groups.color")} className="flex flex-wrap gap-2 px-1 py-1">
      {GROUP_COLORS.map((c) => {
        const on = c === color;
        const style: CSSProperties = { background: hue(c), boxShadow: on ? `0 0 0 2px var(--surface), 0 0 0 4px ${hue(c)}` : undefined };
        return (
          <button key={c} type="button" role="radio" disabled={p.pending} aria-checked={on} aria-label={colorName(c)} title={colorName(c)}
            onClick={() => pick(c)} style={style} className="touch-hit flex size-5 shrink-0 items-center justify-center rounded-full text-white">
            {on && <Icon name="check" size={12} stroke={3} />}
          </button>
        );
      })}
    </div>
  );
  const suggestions = !trimmed && offered.length > 0 && (
    <div className="flex flex-wrap gap-1">
      {offered.map((tag) => (
        <button key={tag} type="button" onClick={() => setName(tag)}
          className="touch-hit inline-flex h-6 max-w-full items-center gap-1 rounded-full bg-field px-2 text-submeta text-ink-2 transition-colors hover:bg-hover hover:text-ink">
          <Icon name="tag" size={10} stroke={2.2} className="shrink-0" />
          <span className="truncate">{tag}</span>
        </button>
      ))}
    </div>
  );
  const note = error ? <p role="alert" className="px-1 text-submeta text-red">{error}</p>
    : joining > 0 ? <p className="flex gap-1 px-1 text-submeta leading-snug text-ink-2"><Icon name="info" size={12} stroke={2} className="mt-0.5 shrink-0 text-ink-3" />{t("conversation-groups.others_join", { count: joining, name: trimmed })}</p>
      : null;
  const row = (label: string, icon: "arrowUp" | "arrowDown" | "x", run: () => void, disabled = false) => (
    <button type="button" disabled={disabled || p.pending} onClick={run}
      className="flex min-h-9 w-full items-center gap-2 rounded-chip px-2 text-left text-meta text-ink transition-colors hover:bg-hover disabled:opacity-40 pointer-coarse:min-h-11">
      <Icon name={icon} size={14} className="shrink-0 text-ink-3" />
      <span className="min-w-0 flex-1 truncate">{label}</span>
    </button>
  );
  const index = p.group ? p.groups.findIndex((g) => g.tag === p.group!.tag) : -1;
  const close = () => { p.onUngroup?.(); p.onClose(); };

  if (sheet) {
    return (
      <Dialog open onClose={() => finish(editing)} width={380} title={t(editing ? "conversation-groups.edit_title" : "conversation-groups.new_title")}
        footer={<Button tone="primary" disabled={!canSubmit} onClick={() => finish(true)}>{t(editing ? "conversation-groups.done" : "conversation-groups.create")}</Button>}>
        <div className="flex flex-col gap-2.5">
          {field}
          {suggestions}
          {swatches}
          {note}
          {editing && (
            <div className="flex flex-col border-t border-line pt-1">
              {row(t("conversation-groups.move_up"), "arrowUp", () => p.onMove?.(-1), index <= 0)}
              {row(t("conversation-groups.move_down"), "arrowDown", () => p.onMove?.(1), index < 0 || index >= p.groups.length - 1)}
              {row(t("conversation-groups.ungroup"), "x", close)}
            </div>
          )}
        </div>
      </Dialog>
    );
  }
  return createPortal(
    <div
      ref={panel}
      role="dialog"
      aria-label={t(editing ? "conversation-groups.edit_title" : "conversation-groups.new_title")}
      data-conversation-group-editor={p.mode}
      className="fixed z-50 flex flex-col gap-2 rounded-card bg-surface p-2 shadow-overlay"
      style={{ left: place?.left ?? -9999, top: place?.top ?? 0, width: place?.width ?? WIDTH, animation: "pop-in 160ms var(--ease-spring) both" }}
    >
      {field}
      {suggestions}
      {swatches}
      {note}
      {editing ? (
        <div className="border-t border-line pt-1">{row(t("conversation-groups.ungroup"), "x", close)}</div>
      ) : (
        <div className="flex justify-end gap-1.5">
          <Button size="sm" tone="quiet" onClick={() => finish(false)}>{t("conversation-groups.cancel")}</Button>
          <Button size="sm" tone="primary" disabled={!canSubmit} onClick={() => finish(true)}>{t("conversation-groups.create")}</Button>
        </div>
      )}
    </div>,
    document.body,
  );
}

// Recolor and move leave an editor open. Only their own confirmed read may supply the next CAS / operation ID.
// While a change is outstanding there is no successor yet; never reuse the first action for different input.
export default function ScopedGroupEditor({ source, conversations, onClose }: {
  source: GroupEditorSource; conversations: readonly Session[]; onClose: () => void;
}) {
  const { chat, tag, anchor } = source;
  const [action, setAction] = useState(source.action);
  const [pending, setPending] = useState(false);
  const index = action.expected.findIndex(g => g.tag === tag);
  const available = scopeCurrent(action.scope) && (pending || groupWriteCurrent(action));
  useLayoutEffect(() => { if (!available) onClose(); }, [available, onClose]);
  if (!available) return null;
  const update = async (next: ConversationGroup[]) => {
    setPending(true);
    const confirmed = await saveGroups(action, next);
    const successor = confirmed && captureGroupWrite(confirmed, next, action.scope);
    if (successor) setAction(successor);
    else onClose();
    setPending(false);
  };
  return <ConversationGroupEditor mode={chat ? "new" : "edit"} anchor={anchor} group={action.expected[index]} groups={action.expected}
    conversations={conversations} chatId={chat?.session_id} pending={pending} onClose={onClose}
    onCreate={(name, color) => { if (chat) void moveToGroup(action, chat, name, color); }}
    onRename={to => { if (tag) void renameGroup(action, tag, to); }}
    onColor={color => void update(action.expected.map(g => g.tag === tag ? { ...g, color } : g))}
    onMove={by => { if (tag) void update(moveGroupTo(action.expected, tag, index + by)); }}
    onUngroup={() => { if (tag) void ungroup(action, tag); }} />;
}

/** Tags in use that are not groups yet, sorted: a new group can be named after one with a click. */
function tagsNotGrouped(conversations: readonly Pick<Session, "tags">[], groups: readonly Pick<ConversationGroup, "tag">[]): string[] {
  const seen = new Set<string>();
  for (const conv of conversations) for (const raw of conv.tags ?? []) if (raw.trim()) seen.add(raw.trim());
  for (const g of groups) seen.delete(g.tag);
  return [...seen].sort((a, b) => a.localeCompare(b));
}
