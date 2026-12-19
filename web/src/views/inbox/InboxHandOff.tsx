// Hand to AI along the bottom of an opened item (the iPhone's InboxHandOffBar, docs/assistant/inbox.md "Item actions"):
// the destination comes first, in the same composer as the field for one's own words (⌘ / Ctrl ↵). The one-tap asks
// sit below it, with Draft reply separate. A chip or a send queues a hand-off with Undo and View for five seconds;
// the page stays. The asks and Agents come from the item's manager (#19151), with a fallback for older hubs.
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type RefObject } from "react";
import { errorText } from "../../lib/api";
import {
  cancelPreparingComposerImage,
  composerImageOrder,
  finishPreparingComposerImage,
  getComposerImages,
  getComposerPreparingImages,
  preparingComposerImageKey,
  setComposerImages,
  startPreparingComposerImage,
  takeComposerImages,
  useComposerImages,
  useComposerPreparingImages,
} from "../../lib/composer-images";
import type { DraftImage } from "../../lib/drafts";
import { imageLimitsFor, MAX_PICTURE_SOURCE, pictureRoom } from "../../lib/image-limits";
import { itemKey, type InboxItem } from "../../lib/inbox";
import { handOffPresets, sessionTargetPath, setTypedAsk, storedHandOffTarget, useTypedAsk, type HandOffJob, type HandOffPreset, type HandOffTarget } from "../../lib/inbox-handoff";
import { browserStartKeys } from "../../lib/new-agent";
import type { OutboxImage } from "../../lib/outbox";
import { useStore } from "../../lib/store";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { t } from "../../i18n";
import { AttachmentTray } from "../../ui/AttachmentTray";
import { cx, EASE, Menu, Spinner, toast, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { PHONE, useMedia } from "../../lib/viewport";
import { HandoffSheet, destinationField } from "./HandoffSheet";
import { HandoffSearch } from "./HandoffSearch";
import type { PickerAgent } from "./handoff-agents";
import { useHandoffPicker, type PickerChat } from "./handoff-conversations";
import { HANDOFF_IMAGES_FEATURE, handOffs, handOffToNewAgent, queueHandOff, recallInboxHandOff, targetName } from "./handoff-send";
import { INBOX_HANDOFF_IMAGES, projectInboxDetailToolbar } from "./inbox-detail-toolbar-placements";

const loadComposerOverlays = () => import("../chat/ComposerOverlays");
const loadImageScale = () => import("../../lib/image-scale");

const PRESET_ICONS: Record<string, IconName> = { summarize: "list", background: "search", handle: "agent" };

/** The single-key shortcut of a chip (lib/inbox-keys.ts), for its title. */
const PRESET_KEYS: Record<string, string> = { background: "B" };

/** "Look into it (B)": a button's name with its key. */
export const withKey = (label: string, key: string) => t("inbox-quick.with_key", { label, key });

// ── how far the toasts sit above the bar ─────────────────

let lift = 0;
const liftListeners = new Set<() => void>();
function setLift(px: number) {
  if (px === lift) return;
  lift = px;
  liftListeners.forEach((l) => l());
}
const subscribeLift = (l: () => void) => {
  liftListeners.add(l);
  return () => void liftListeners.delete(l);
};
const liftNow = () => lift;
const useLift = () => useSyncExternalStore(subscribeLift, liftNow, liftNow);

/** The one-tap ask the B key and a row's Look into it send: the item's "background" ask. */
export function backgroundPreset(presets: HandOffPreset[]): HandOffPreset | undefined {
  return presets.find((p) => p.id === "background");
}

/** What the page's keys do through the bar: B sends an ask to the bar's target. */
export interface BarControl {
  ask: (preset: HandOffPreset) => void;
}

export function InboxHandOffBar({ item, page, handOff, draft, field, control }: {
  item: InboxItem;
  /** The item's page read (GET /inbox/{id}): its `handoff` offers; undefined while it loads or from an older hub. */
  page: InboxItem | undefined;
  /** The asks, the target and the field: not for the assistant's own rows. */
  handOff: boolean;
  /** Draft reply, when the item offers it. */
  draft?: { label: string; open: () => void };
  /** The field, for the A key. */
  field: RefObject<HTMLTextAreaElement | null>;
  control?: RefObject<BarControl | null>;
}) {
  const key = itemKey(item);
  // Prefix avoids colliding with `${mid}/${sid}` keys cleared on onConversationDeleted (itemKey may contain `/`).
  const imageDraftKey = `inbox-handoff:${key}`;
  const box = useRef<HTMLDivElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const mountedRef = useRef(true);
  const [dragging, setDragging] = useState(false);
  const canAttachImages = useStore((s) => s.features.includes(HANDOFF_IMAGES_FEATURE));
  const atts = useComposerImages(handOff ? imageDraftKey : null);
  const preparing = useComposerPreparingImages(handOff ? imageDraftKey : null);
  const preparingImages = preparing.length > 0;
  const presets = useMemo(() => handOffPresets(page?.handoff), [page?.handoff]);
  // This source's last target is preselected once the item's manager has said where it can go.
  const [picked, setPicked] = useState<HandOffTarget>();
  const [remembered] = useState(() => recallInboxHandOff(item));
  const phone = useMedia(PHONE);
  const publicPlacements = usePublicUIPlacements();
  const detailPlacement = useMemo(() => projectInboxDetailToolbar(publicPlacements, phone ? "compact" : "regular"), [publicPlacements, phone]);
  const menu = useMenu();
  const picker = useHandoffPicker(item, page, Boolean(menu.anchor), handOff && !picked ? remembered : null);
  const target = picked ?? picker.start.target;
  const lastTime = !picked && picker.start.resolved?.lastTime;
  const lookupError = !picked && picker.lookupError;
  const choices = destinationField(picker, phone, lookupError || picker.checking ? undefined : target);
  const closeMenu = () => {
    picker.close();
    menu.close();
  };
  const destination = lookupError ? t("inbox-quick.choose_target") : picker.checking ? t("common.loading") : targetName(target);
  const text = useTypedAsk(key);
  const pending = useSyncExternalStore(handOffs.subscribe, () => handOffs.pending(key)?.phase, () => handOffs.pending(key)?.phase);
  const blocked = pending === "sending" || picker.checking || Boolean(lookupError);
  const keys = useMemo(() => browserStartKeys(), []);

  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);
  useEffect(() => { setDragging(false); }, [key]);

  // the toasts sit above the bar: its height, as it changes (the field grows, the gone line comes and goes)
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    setLift(el.offsetHeight);
    const ro = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(() => setLift(el.offsetHeight));
    ro?.observe(el);
    return () => {
      ro?.disconnect();
      setLift(0);
    };
  }, []);

  // the field grows with what is typed, up to a few lines
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 120)}px`;
  }, [text, field]);

  const limits = () => imageLimitsFor();
  const roomForImage = (size: number, excludePreparing = 0, dk = imageDraftKey) => {
    const held = getComposerImages(dk).map((a) => a.data.length);
    const pendingCount = Math.max(0, getComposerPreparingImages(dk).length - excludePreparing);
    return pictureRoom([...held, ...Array<number>(pendingCount).fill(0)], size, limits());
  };
  const addFiles = async (picked: FileList | File[]) => {
    if (!canAttachImages || pending === "sending" || !mountedRef.current) return;
    const files = Array.from(picked);
    if (!files.length) return;
    const targetDraftKey = imageDraftKey;
    const entries: { file: File; preparingId?: string }[] = [];
    let hasPreparing = false;
    for (const file of files) {
      if (file.type.startsWith("image/") && file.size <= MAX_PICTURE_SOURCE && roomForImage(0, 0, targetDraftKey) !== "count") {
        const entry = startPreparingComposerImage(targetDraftKey, file);
        if (entry) {
          hasPreparing = true;
          entries.push({ file, preparingId: entry.id });
          continue;
        }
      }
      entries.push({ file });
    }
    const overlaysPromise = loadComposerOverlays();
    const scalePromise = hasPreparing ? loadImageScale() : undefined;
    if (scalePromise) void scalePromise.catch(() => {});
    let overlays: typeof import("../chat/ComposerOverlays");
    try {
      overlays = await overlaysPromise;
    } catch {
      for (const entry of entries) if (entry.preparingId) cancelPreparingComposerImage(entry.preparingId);
      return;
    }
    await overlays.addPickedFiles(entries, { draftKey: targetDraftKey, machineId: undefined, limits }, {
      current: () => mountedRef.current,
      roomForImage,
      startPreparing: (file, dk = targetDraftKey) => startPreparingComposerImage(dk, file),
      attachPreparing: (id, image, original) => Boolean(finishPreparingComposerImage(id, image, original)),
      cancelPreparing: cancelPreparingComposerImage,
      preparingKey: preparingComposerImageKey,
      resolveKey: () => targetDraftKey,
      imageScale: scalePromise,
    });
  };
  const removeAttachment = (id: string) => {
    if (cancelPreparingComposerImage(id)) return;
    setComposerImages(imageDraftKey, getComposerImages(imageDraftKey).filter((a) => a.id !== id));
  };
  const trayItems = useMemo(() => {
    const tiles: { id: string; name: string; url: string; preparing?: boolean; order: number }[] = [
      ...atts.map((a) => ({ id: a.id, name: a.name, url: a.url, order: composerImageOrder(a.id) })),
      ...preparing.map((p) => ({ id: p.id, name: p.name, url: p.url, preparing: true, order: composerImageOrder(p.id) })),
    ];
    return tiles.sort((a, b) => a.order - b.order);
  }, [atts, preparing]);

  const send = (ask: { preset: HandOffPreset } | { text: string; images?: OutboxImage[] }, settleImages?: (restore: boolean) => void) => {
    if (blocked) return;
    queueHandOff(item, target, ask, { page, settleImages });
  };
  const sendTyped = () => {
    if (preparingImages) {
      toast(t("chat-comments.preparing_images"), "info");
      return;
    }
    const words = text.trim();
    if ((!words && !atts.length) || blocked) return;
    const snapshot = atts;
    const images: OutboxImage[] = snapshot.map(({ mime, data }) => ({ mime, data }));
    const settleImages = snapshot.length ? takeComposerImages(imageDraftKey, snapshot) : undefined;
    setTypedAsk(key, "");
    send(images.length ? { text: words, images } : { text: words }, settleImages);
  };
  useLayoutEffect(() => {
    if (!control) return;
    control.current = { ask: (preset) => send({ preset }) };
    return () => {
      control.current = null;
    };
  });
  const newAgent = () => {
    if (preparingImages) {
      toast(t("chat-comments.preparing_images"), "info");
      return;
    }
    const snapshot = atts;
    const draftImages: DraftImage[] = snapshot.map(({ name, mime, data }) => ({ name, mime, data }));
    const ask = text.trim() || (draftImages.length ? "" : presets[0]?.ask || "");
    handOffToNewAgent(item, ask, (agent) => {
      setTypedAsk(key, "");
      if (snapshot.length) setComposerImages(imageDraftKey, getComposerImages(imageDraftKey).filter((img) => !snapshot.includes(img)));
      setPicked(agent);
    }, draftImages.length ? draftImages : undefined).catch((e) => toast(errorText(e), "error"));
  };

  const choose = (to: HandOffTarget) => setPicked(to);
  const menuItems = (): MenuItem[] => {
    const on = (to: HandOffTarget) => !lookupError && !picker.checking && storedHandOffTarget(target) === storedHandOffTarget(to);
    const last = (to: HandOffTarget) => (lastTime && on(to) ? t("inbox-inboxdialogs.last_time") : undefined);
    const row = (to: HandOffTarget, key: string, label: string, icon: IconName, detail?: string): MenuItem =>
      ({ key, label, detail, icon, radio: true, checked: on(to), tag: last(to), onSelect: () => choose(to) });
    const agentRow = ({ choice: a, pinned, disabledReason }: PickerAgent) => {
      const agent = row({ kind: "agent", ...a }, `agent:${sessionTargetPath(a)}`, a.title || t("inbox-quick.agent"), pinned ? "pin" : "agent", a.machine);
      return disabledReason ? { ...agent, checked: false, disabled: true, tag: undefined, hint: disabledReason } : agent;
    };
    const conversationRow = ({ pinned, snippet, disabledReason, ...c }: PickerChat) => {
      const to = { ...c, kind: "conversation" as const };
      const chat = row(to, storedHandOffTarget(to), targetName(to), pinned ? "pin" : "chat", snippet);
      return disabledReason ? { ...chat, checked: false, disabled: true, tag: undefined, hint: disabledReason } : chat;
    };
    const { chatOverflow, agentOverflow } = picker;
    if (picker.group) return [...picker.named.map(conversationRow), ...picker.agents.map(agentRow)];
    return [
      ...(choices.chats ? [
        row({ kind: "main" }, "main", t("inbox-quick.target_main"), "spark"),
        row({ kind: "new" }, "new", t("inbox-quick.target_new"), "compose"),
        ...picker.named.map(conversationRow),
        { key: "more-conversations", label: t("inbox-quick.more_conversations"), icon: "more" as const,
          submenu: true, expanded: chatOverflow.expanded, onSelect: chatOverflow.expand },
      ] : []),
      ...(choices.agents ? [
        { key: "new-agent", label: t("inbox-inboxdialogs.target_new_agent"), icon: "plus" as const, divider: !phone, onSelect: newAgent },
        ...picker.agents.map(agentRow),
        { key: "more", label: t("inbox-quick.more_agents"), icon: "more" as const,
          submenu: true, expanded: agentOverflow.expanded, onSelect: agentOverflow.expand },
      ] : []),
    ];
  };

  if (!handOff && !draft) return null;
  const destinations = menu.anchor &&
    <Menu key={picker.group ?? "root"} anchor={menu.anchor} onClose={closeMenu} side="top" width={320} items={menuItems()}
      embedded={phone ? t(choices.chats ? "inbox-quick.chats" : "inbox-quick.agent") : undefined} header={phone ? undefined : choices.note || undefined}
      search={!phone && picker.group && <HandoffSearch picker={picker} />} />;
  return (
    <div ref={box} data-handoff-bar className="shrink-0 border-t border-line px-4 pt-3 pb-4 sm:px-6">
      <div className="mx-auto flex max-w-[760px] flex-col gap-2">
        {handOff && lookupError && <p role="alert" className="text-label text-orange">{lookupError}</p>}
        {handOff && (
          <div data-handoff-composer
            onDragOver={(e) => {
              if (canAttachImages && pending !== "sending" && Array.from(e.dataTransfer?.types ?? []).includes("Files")) {
                e.preventDefault();
                setDragging(true);
              }
            }}
            onDragLeave={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false);
            }}
            onDrop={(e) => {
              if (!canAttachImages || pending === "sending" || !e.dataTransfer?.files?.length) return;
              e.preventDefault();
              e.stopPropagation();
              setDragging(false);
              void addFiles(e.dataTransfer.files);
            }}
            className={cx("min-w-0 rounded-control border border-line bg-surface focus-within:border-accent", dragging && "border-accent bg-accent-tint/30")}>
            <div className="flex p-1">
              {/* selects the destination conversation or Agent for the hand-off composer */}
              <button type="button" onClick={(e) => {
                if (phone) {
                  e.currentTarget.focus({ preventScroll: true });
                  picker.expand(choices.group);
                }
                menu.open(e);
              }} aria-haspopup={phone ? "dialog" : "menu"} aria-expanded={Boolean(menu.anchor)} data-handoff-target
                title={destination} aria-label={t("inbox-quick.target_label", { target: destination })}
                className="inline-flex min-h-8 min-w-11 max-w-full items-center gap-1.5 rounded-control px-2 text-meta font-medium whitespace-nowrap text-ink transition-colors duration-150 hover:bg-hover pointer-coarse:min-h-11">
                <Icon name={target.kind === "main" ? "spark" : target.kind === "new" ? "compose" : target.kind === "conversation" ? "chat" : "agent"} size={13} className="shrink-0 text-ink-2" />
                <span className="min-w-0 truncate">{t("inbox-quick.hand_to", { target: destination })}</span>
                {lastTime && <span className="shrink-0 rounded-full bg-field px-1.5 text-submeta leading-5 font-medium text-ink-2">{t("inbox-inboxdialogs.last_time")}</span>}
                <Icon name="chevron" size={11} className="shrink-0 text-ink-2" />
              </button>
            </div>
            {trayItems.length > 0 && (
              <div className="border-t border-line px-3 pt-2 pb-1">
                <AttachmentTray attachments={trayItems} onRemove={pending === "sending" ? undefined : removeAttachment} keepFocus />
              </div>
            )}
            <div className="flex min-w-0 items-end border-t border-line" data-ui-protected="true" data-inbox-reply-delivery>
              {canAttachImages && detailPlacement.showHandoffImages && (
                <>
                  <input ref={fileInput} type="file" accept="image/*" multiple hidden data-handoff-file-input
                    onChange={(e) => {
                      if (e.target.files) void addFiles(e.target.files);
                      e.target.value = "";
                    }} />
                  {/* picks image attachments for the Inbox hand-off composer (core/inbox.handoff-images) */}
                  <button type="button" data-ui-placement={INBOX_HANDOFF_IMAGES} onClick={() => fileInput.current?.click()} disabled={pending === "sending"}
                    aria-label={t("inbox-quick.add_images")} title={t("inbox-quick.add_images")} data-handoff-attach
                    className="flex size-11 shrink-0 items-center justify-center text-ink-3 transition-colors duration-150 enabled:hover:text-ink disabled:opacity-45">
                    <Icon name="clip" size={16} />
                  </button>
                </>
              )}
              <textarea ref={field} rows={1} value={text} data-handoff-field
                onChange={(e) => setTypedAsk(key, e.target.value)}
                onPaste={(e) => {
                  if (!canAttachImages || pending === "sending") return;
                  const files = Array.from(e.clipboardData?.files ?? []);
                  if (!files.length) {
                    for (const entry of Array.from(e.clipboardData?.items ?? [])) {
                      if (entry.kind !== "file") continue;
                      const file = entry.getAsFile();
                      if (file) files.push(file);
                    }
                  }
                  if (files.length) {
                    e.preventDefault();
                    void addFiles(files);
                  }
                }}
                onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                  if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                    e.preventDefault();
                    sendTyped();
                  } else if (e.key === "Escape" && !e.defaultPrevented) {
                    // the single keys again
                    e.preventDefault();
                    e.currentTarget.blur();
                  }
                }}
                placeholder={t("inbox-quick.field_placeholder")}
                aria-label={t("inbox-quick.field_label")}
                className="block max-h-[120px] min-h-11 min-w-0 flex-1 resize-none bg-transparent px-3 py-3 text-meta leading-5 text-ink outline-none placeholder:text-ink-3" />
              {text.trim() ? (
                // host-protected Inbox hand-off composer send path (core/inbox.reply-delivery)
                <button type="button" onClick={sendTyped} disabled={blocked || preparingImages} aria-label={t("inbox-inboxdialogs.send")} title={keys ? withKey(t("inbox-inboxdialogs.send"), keys) : t("inbox-inboxdialogs.send")}
                  className="flex size-11 shrink-0 items-center justify-center transition-[filter] duration-150 enabled:hover:brightness-105 disabled:opacity-45">
                  <span className="flex size-7 items-center justify-center rounded-full bg-accent-ink text-surface">
                    <Icon name="arrowUp" size={14} stroke={2.4} />
                  </span>
                </button>
              ) : (atts.length > 0 || preparingImages) && detailPlacement.showHandoffImages ? (
                // image-only send button when no text is typed (core/inbox.handoff-images)
                <button type="button" data-ui-placement={INBOX_HANDOFF_IMAGES} data-handoff-image-send onClick={sendTyped} disabled={blocked || preparingImages} aria-label={t("inbox-inboxdialogs.send")} title={keys ? withKey(t("inbox-inboxdialogs.send"), keys) : t("inbox-inboxdialogs.send")}
                  className="flex size-11 shrink-0 items-center justify-center transition-[filter] duration-150 enabled:hover:brightness-105 disabled:opacity-45">
                  <span className="flex size-7 items-center justify-center rounded-full bg-accent-ink text-surface">
                    <Icon name="arrowUp" size={14} stroke={2.4} />
                  </span>
                </button>
              ) : keys ? (
                <span aria-hidden className="mr-2 shrink-0 self-center rounded-control bg-field px-1.5 text-submeta leading-5 text-ink-2 pointer-coarse:hidden">{keys}</span>
              ) : null}
            </div>
          </div>
        )}
        {((handOff && presets.length > 0) || draft) && (
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
            {handOff && presets.length > 0 && (
              <div role="group" aria-label={t("inbox-quick.quick_actions")} className="flex min-w-0 max-w-full flex-wrap gap-1.5">
                {presets.map((p) => (
                  // sends a quick hand-off preset from the host-owned hand-off bar
                  <button key={p.id} type="button" disabled={blocked} data-handoff-chip={p.id} onClick={() => send({ preset: p })}
                    title={PRESET_KEYS[p.id] ? withKey(p.ask, PRESET_KEYS[p.id]) : p.ask} aria-keyshortcuts={PRESET_KEYS[p.id]}
                    className="inline-flex min-h-8 min-w-11 max-w-full items-center gap-1.5 rounded-full bg-surface px-3 text-tree-row font-medium whitespace-nowrap text-ink shadow-btn transition-colors duration-150 enabled:hover:bg-hover disabled:opacity-45 pointer-coarse:min-h-11">
                    <Icon name={PRESET_ICONS[p.id] ?? "spark"} size={12} stroke={2.1} className="shrink-0" />
                    <span className="min-w-0 truncate">{p.title}</span>
                  </button>
                ))}
              </div>
            )}
            {draft && (
              // opens the host-protected reply draft dialog (core/inbox.reply-delivery)
              <button type="button" data-handoff-chip="draft" onClick={draft.open} title={withKey(draft.label, "R")} aria-keyshortcuts="R"
                className="inline-flex min-h-8 min-w-11 max-w-full items-center gap-1.5 rounded-control border border-line px-2.5 text-tree-row font-medium whitespace-nowrap text-ink-2 transition-colors duration-150 hover:bg-hover hover:text-ink pointer-coarse:min-h-11">
                <Icon name="pencil" size={12} stroke={2.1} className="shrink-0" />
                <span className="min-w-0 truncate">{draft.label}</span>
              </button>
            )}
          </div>
        )}
      </div>
      {phone && destinations
        ? <HandoffSheet field={choices} onClose={closeMenu}>{destinations}</HandoffSheet>
        : destinations}
    </div>
  );
}

/** What a hand-off's toast says. */
function toastText(job: HandOffJob<InboxItem>): string {
  const to = targetName(job.target);
  const what = job.label.length > 40 ? `${job.label.slice(0, 40)}…` : job.label;
  switch (job.phase) {
    case "queued":
      return t("inbox-quick.handing", { target: to, what });
    case "sending":
      return t("inbox-quick.sending", { target: to });
    case "sent":
      return t("inbox-quick.handed", { target: to });
    default:
      return t("inbox-quick.failed", { target: to, error: job.error || t("inbox-quick.not_sent") });
  }
}

/** A word on a toast that does something. */
function ToastButton({ children, onClick }: { children: React.ReactNode; onClick: () => void }) {
  return (
    // performs Undo, View, or Retry on an active hand-off toast
    <button type="button" onClick={onClick} className="touch-hit ml-1 shrink-0 font-semibold whitespace-nowrap text-accent hover:underline">
      {children}
    </button>
  );
}

/** The hand-offs' toasts, over the bottom of the pane they are in: above the item's bar when one is drawn. */
export function HandOffToasts({ className }: { className?: string }) {
  const jobs = useSyncExternalStore(handOffs.subscribe, handOffs.snapshot, handOffs.snapshot);
  const above = useLift();
  if (!jobs.length) return null;
  return (
    <div aria-live="polite" className={cx("pointer-events-none absolute inset-x-0 flex flex-col items-center gap-2 px-4", className)} style={{ bottom: above + 12 }}>
      {jobs.map((job) => (
        <div key={job.id} data-handoff-toast={job.phase}
          onPointerEnter={(e) => e.pointerType === "mouse" && handOffs.hold(job.id, true)}
          onPointerLeave={(e) => e.pointerType === "mouse" && handOffs.hold(job.id, false)}
          onFocus={() => handOffs.hold(job.id, true)}
          onBlur={(e) => !e.currentTarget.contains(e.relatedTarget as Node | null) && handOffs.hold(job.id, false)}
          className="pointer-events-auto flex max-w-[min(100%,var(--container-md))] items-center gap-2 rounded-[10px] border border-tooltip-border bg-tooltip-bg px-3 py-2 text-tree-row text-tooltip-fg shadow-overlay [&>.busy-motion]:border-tooltip-fg/30 [&>.busy-motion]:border-t-tooltip-fg"
          style={{ animation: `slide-up 220ms ${EASE} both` }}>
          {job.phase === "sending" && <Spinner />}
          {job.phase === "failed" && <Icon name="warning" size={13} stroke={2.2} className="shrink-0 text-red" />}
          {job.phase === "sent" && <Icon name="check" size={13} stroke={2.6} className="shrink-0 text-green" />}
          <span className="min-w-0 wrap-anywhere">{toastText(job)}</span>
          {job.phase === "queued" && <ToastButton onClick={() => handOffs.undo(job.id)}>{t("lib-inbox.undo")}</ToastButton>}
          {(job.phase === "queued" || job.phase === "sent") && <ToastButton onClick={() => handOffs.view(job.id)}>{t("inbox-quick.view")}</ToastButton>}
          {job.phase === "failed" && <ToastButton onClick={() => handOffs.retry(job.id)}>{t("inbox-quick.retry")}</ToastButton>}
          {(job.phase === "sent" || job.phase === "failed") && (
            // dismisses a settled hand-off toast
            <button type="button" aria-label={t("ui-atoms.close")} title={t("ui-atoms.close")} onClick={() => handOffs.dismiss(job.id)}
              className="touch-hit -mr-1.5 ml-0.5 flex size-5 shrink-0 items-center justify-center rounded-[5px] text-tooltip-muted transition-colors duration-150 hover:bg-tooltip-border hover:text-tooltip-fg">
              <Icon name="x" size={12} stroke={2.2} />
            </button>
          )}
        </div>
      ))}
    </div>
  );
}
