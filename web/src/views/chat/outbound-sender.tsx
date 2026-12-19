import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { currentLanguage, t } from "../../i18n";
import { api, ApiError, errorText, isAbort } from "../../lib/api";
import { ownerHeaders } from "../../lib/manager-choice";
import type { SenderOption } from "../../lib/types";
import { Button, cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { placeMenu, type MenuPlace } from "../../ui/overlay";

export interface OutboundSenderSelectionParams {
  /** Stable identity for this card/dialog scope so changing items/versions resets explicit picks. */
  scopeKey: string;
  options?: readonly SenderOption[];
  defaultSender?: string;
  busy?: boolean;
  /** True while `/senders` is initially loading or refreshing; locks picker and disables send until resolved. */
  loading?: boolean;
}

export interface OutboundSenderSelection {
  options: readonly SenderOption[];
  hasOptions: boolean;
  defaultKey: string;
  selectedKey: string;
  selectedIndex: number;
  selected: SenderOption | undefined;
  hasEnabled: boolean;
  /** True when not loading and either there are no prepared options (legacy/non-IM) or an enabled option with a non-empty key is selected. */
  canSend: boolean;
  /** Non-empty selected sender key when not loading, options exist, and the selection is enabled; undefined otherwise. */
  effectiveSelected: string | undefined;
  focusIndex: number;
  busy: boolean;
  loading: boolean;
  hintText: string;
  unavailableReason: string;
  reviewToken: string;
  select: (key: string) => void;
  onGroupKeyDown: (e: KeyboardEvent<HTMLDivElement>) => void;
  payload: () => { selected_sender?: string } | null;
}

export interface OutboundSenderPickerProps {
  selection: OutboundSenderSelection;
  /** "cards" renders the accessible radio list; "chip" renders a compact composer pill with an anchored radiogroup popover. */
  variant?: "cards" | "chip";
  /** Copy tone: "allow" for approval cards, "send" for direct/suggestion send surfaces. */
  actionTone?: "allow" | "send";
  /** When true, a single enabled option matching defaultSender with no hint renders as a quiet non-interactive indicator/pill. */
  compactSingle?: boolean;
  /** Wrapper spacing/layout class. Defaults to "mt-2" for "cards" and "" for "chip". */
  className?: string;
  /** Adds data-permission-sender on the fieldset for PermissionCard compatibility. */
  permissionMarker?: boolean;
  /** External lock (e.g. while a composer submit is in flight) combined with selection.busy || selection.loading. */
  disabled?: boolean;
  /** Optional cross-identity tone adaptation banner state (from useOutboundToneAdapt). */
  tone?: OutboundToneAdaptState;
}

export interface OutboundToneAdaptParams {
  /** Stable card/dialog identity; changing it aborts in-flight conversions and clears restore state. */
  scopeKey: string;
  /** Whether tone adaptation is active on this surface (default true). */
  enabled?: boolean;
  /** Current draft text; conversion is offered only when non-empty after trimming. */
  text: string;
  /** Explicit drafted identity override (defaults to the identity of `selection.defaultKey`). */
  draftedIdentity?: "bot" | "user";
  /** Writes adapted or restored text into the visible editable text area (opening edit mode if needed). */
  onApplyText: (nextText: string) => void;
  /** Optional owning manager ID or precomputed routing headers for multi-manager setups. */
  manager?: string;
  headers?: Record<string, string>;
  /** External disable flag (e.g. while sending, drafting, or confirming approval). */
  disabled?: boolean;
}

export interface OutboundToneAdaptState {
  visible: boolean;
  fromIdentity: "bot" | "user" | undefined;
  toIdentity: "bot" | "user" | undefined;
  convertedTo: "bot" | "user" | null;
  unchanged: boolean;
  converting: boolean;
  error: string;
  disabled: boolean;
  convert: () => void;
  restore: () => void;
  reset: () => void;
}

function senderOptionsSignature(options: readonly SenderOption[]): string {
  if (!options.length) return "";
  return JSON.stringify(
    options.map((o) => [
      o.key,
      o.label,
      o.detail ?? "",
      o.connector,
      o.identity,
      o.chat_scope ?? "",
      Boolean(o.disabled),
      o.unavailable_reason ?? "",
      o.hint ?? "",
    ]),
  );
}

function scopeCueLabel(scope: SenderOption["chat_scope"]): string {
  if (scope === "owner_dm") return t("chat-interactions.outbound_scope_owner_dm");
  if (scope === "bot_dm") return t("chat-interactions.outbound_scope_bot_dm");
  return "";
}

/** Shared lazy single-select outbound sender state hook.
 *  Strictly honors server `defaultSender` (never auto-promotes an empty, disabled, or unmatched default to a user option),
 *  clears stale picks across option refreshes (including R1 -> R2 -> R1 jitter), keeps disabled options inspectable so
 *  their `unavailable_reason` is shown while blocking send/allow, and exposes roving tabIndex keyboard navigation. */
export function useOutboundSenderSelection({
  scopeKey,
  options,
  defaultSender,
  busy = false,
  loading = false,
}: OutboundSenderSelectionParams): OutboundSenderSelection {
  const list = options ?? [];
  const hasOptions = list.length > 0;
  const defaultKey = hasOptions && defaultSender && list.some((o) => Boolean(o.key) && o.key === defaultSender)
    ? defaultSender
    : "";
  const resetKey = hasOptions
    ? `${scopeKey}\0${defaultKey}\0${senderOptionsSignature(list)}`
    : "";
  const [picked, setPicked] = useState<{ resetKey: string; key: string; version: number } | null>(null);
  if (picked && picked.resetKey !== resetKey) {
    setPicked(null);
  }

  const activePick = picked && picked.resetKey === resetKey ? picked : null;
  const selectedKey = !hasOptions
    ? ""
    : activePick && activePick.key && list.some((o) => Boolean(o.key) && o.key === activePick.key)
      ? activePick.key
      : defaultKey;
  const selectedIndex = hasOptions && selectedKey ? list.findIndex((o) => o.key === selectedKey) : -1;
  const selected = selectedIndex >= 0 ? list[selectedIndex] : undefined;
  const hasEnabled = hasOptions && list.some((o) => Boolean(o.key) && !o.disabled);
  const locked = busy || loading;
  const canSend = !loading && (!hasOptions || Boolean(selected && selected.key && !selected.disabled));
  const effectiveSelected = !loading && hasOptions && canSend && selected?.key ? selected.key : undefined;
  const focusIndex = selectedIndex >= 0 ? selectedIndex : 0;

  const select = (key: string) => {
    if (locked || !hasOptions || !key || !list.some((o) => Boolean(o.key) && o.key === key)) return;
    if (key === selectedKey) return;
    setPicked((prev) => ({
      resetKey,
      key,
      version: (prev && prev.resetKey === resetKey ? prev.version : 0) + 1,
    }));
  };

  const onGroupKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (locked || !hasOptions || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    if (e.currentTarget.closest("fieldset[disabled]")) return;
    const count = list.length;
    const focusedAttr = (e.target instanceof Element ? e.target.closest<HTMLElement>("[data-sender-option]") : null)?.getAttribute("data-sender-option");
    const focusedIdx = focusedAttr !== null && focusedAttr !== undefined ? Number(focusedAttr) : -1;
    const anchor = selectedIndex >= 0
      ? (Number.isInteger(focusedIdx) && focusedIdx >= 0 && focusedIdx < count ? focusedIdx : selectedIndex)
      : -1;
    let next: number | undefined;
    if (e.key === "ArrowDown" || e.key === "ArrowRight") {
      next = anchor < 0 ? 0 : (anchor + 1) % count;
    } else if (e.key === "ArrowUp" || e.key === "ArrowLeft") {
      next = anchor < 0 ? count - 1 : (anchor - 1 + count) % count;
    } else if (e.key === "Home") {
      next = 0;
    } else if (e.key === "End") {
      next = count - 1;
    }
    if (next === undefined) return;
    e.preventDefault();
    e.stopPropagation();
    select(list[next].key);
    e.currentTarget.querySelector<HTMLElement>(`[data-sender-option="${next}"]`)?.focus();
  };

  const payload = (): { selected_sender?: string } | null => {
    if (loading) return null;
    if (!hasOptions) return {};
    if (!canSend || !selected || !selected.key) return null;
    return { selected_sender: selected.key };
  };

  const hintText = selected?.hint?.trim() ?? "";
  const unavailableReason = selected?.unavailable_reason?.trim() ?? "";

  return {
    options: list,
    hasOptions,
    defaultKey,
    selectedKey,
    selectedIndex,
    selected,
    hasEnabled,
    canSend,
    effectiveSelected,
    focusIndex,
    busy,
    loading,
    hintText,
    unavailableReason,
    reviewToken: hasOptions ? `${selectedKey}\0${activePick?.version ?? 0}` : "",
    select,
    onGroupKeyDown,
    payload,
  };
}

/** Lazy cross-identity (`bot <-> user`) tone adaptation state hook.
 *  Zero extra network calls and zero extra UI when the selected sender matches the drafted identity.
 *  Never sends silently: converted text is always written via `onApplyText` into the visible editable field,
 *  preserving any prior manual edits for 1-click restore and aborting cleanly on sender switch or unmount. */
export function useOutboundToneAdapt(
  selection: OutboundSenderSelection,
  {
    scopeKey,
    enabled = true,
    text,
    draftedIdentity: draftedIdentityOverride,
    onApplyText,
    manager,
    headers,
    disabled = false,
  }: OutboundToneAdaptParams,
): OutboundToneAdaptState {
  const defaultOption = selection.defaultKey
    ? selection.options.find((o) => Boolean(o.key) && o.key === selection.defaultKey)
    : undefined;
  const draftedIdentity = draftedIdentityOverride ?? defaultOption?.identity;
  const selectedIdentity = selection.selected && !selection.selected.disabled
    ? selection.selected.identity
    : undefined;
  const crossIdentity = Boolean(
    enabled
    && !selection.loading
    && draftedIdentity
    && selectedIdentity
    && draftedIdentity !== selectedIdentity,
  );

  const [converting, setConverting] = useState(false);
  const [error, setError] = useState("");
  const [converted, setConverted] = useState<{
    scopeKey: string;
    targetIdentity: "bot" | "user";
    originalText: string;
  } | null>(null);
  const [unchangedNote, setUnchangedNote] = useState<{
    scopeKey: string;
    targetIdentity: "bot" | "user";
    text: string;
  } | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const inFlightTextRef = useRef<string | null>(null);
  const seqRef = useRef(0);
  const textRef = useRef(text);
  textRef.current = text;
  const onApplyTextRef = useRef(onApplyText);
  onApplyTextRef.current = onApplyText;
  const headersRef = useRef(headers);
  headersRef.current = headers;

  const locked = disabled || selection.busy || selection.loading;

  // Reset restore and unchanged state whenever the item/version scope or unchanged context changes.
  if (converted && converted.scopeKey !== scopeKey) {
    setConverted(null);
  }
  if (
    unchangedNote
    && (unchangedNote.scopeKey !== scopeKey || unchangedNote.text !== text || unchangedNote.targetIdentity !== selectedIdentity)
  ) {
    setUnchangedNote(null);
  }

  // Clear restore state once the user manually edits the text back to the pre-conversion baseline,
  // preventing a later edit from resurrecting a stale "Restore original" banner.
  useEffect(() => {
    if (converted && (converted.scopeKey !== scopeKey || text === converted.originalText)) {
      setConverted(null);
    }
  }, [converted, scopeKey, text]);

  // Abort any in-flight conversion and clear transient errors on sender switch, scope change, lock, disable, or unmount.
  useEffect(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    inFlightTextRef.current = null;
    seqRef.current += 1;
    setConverting(false);
    setError("");
    return () => {
      abortRef.current?.abort();
      abortRef.current = null;
      inFlightTextRef.current = null;
      seqRef.current += 1;
    };
  }, [scopeKey, enabled, locked, selection.selectedKey, selectedIdentity, draftedIdentity]);

  // Abort any in-flight conversion immediately if the user edits the draft while waiting.
  useEffect(() => {
    if (abortRef.current && inFlightTextRef.current !== null && text !== inFlightTextRef.current) {
      abortRef.current.abort();
      abortRef.current = null;
      inFlightTextRef.current = null;
      seqRef.current += 1;
      setConverting(false);
      setError("");
    }
  }, [text]);

  const activeConverted = converted && converted.scopeKey === scopeKey && text !== converted.originalText
    ? converted
    : null;
  const activeUnchanged = Boolean(
    crossIdentity
    && unchangedNote
    && unchangedNote.scopeKey === scopeKey
    && unchangedNote.targetIdentity === selectedIdentity
    && unchangedNote.text === text,
  );
  const visible = Boolean(
    enabled
    && !selection.loading
    && (activeConverted !== null || activeUnchanged || (crossIdentity && text.trim().length > 0)),
  );

  const convert = useCallback(() => {
    if (abortRef.current || locked || converting || !crossIdentity || !draftedIdentity || !selectedIdentity || !text.trim()) {
      return;
    }
    const controller = new AbortController();
    abortRef.current = controller;
    const seq = ++seqRef.current;
    const preText = text;
    inFlightTextRef.current = preText;
    const fromId = draftedIdentity;
    const toId = selectedIdentity;
    const reqHeaders = headersRef.current ?? ownerHeaders(manager);

    setConverting(true);
    setError("");
    setUnchangedNote(null);

    void api<{ text?: string }>("/assistant/outbound/adapt-tone", {
      method: "POST",
      json: {
        text: preText,
        from_identity: fromId,
        to_identity: toId,
        locale: currentLanguage(),
      },
      headers: reqHeaders,
      signal: controller.signal,
    })
      .then((res) => {
        if (controller.signal.aborted || seqRef.current !== seq || textRef.current !== preText) return;
        const adapted = typeof res?.text === "string" ? res.text : "";
        if (!adapted.trim()) {
          setError(t("chat-interactions.outbound_tone_failed"));
          return;
        }
        if (adapted === preText || adapted.trim() === preText.trim()) {
          setConverted(null);
          setUnchangedNote({ scopeKey, targetIdentity: toId, text: preText });
          setError("");
          return;
        }
        setUnchangedNote(null);
        setConverted({ scopeKey, targetIdentity: toId, originalText: preText });
        setError("");
        onApplyTextRef.current(adapted);
      })
      .catch((err) => {
        if (controller.signal.aborted || seqRef.current !== seq || isAbort(err)) return;
        const serverMessage = err instanceof ApiError && err.code?.startsWith("tone_adapt_") && err.message.trim()
          ? err.message.trim()
          : "";
        setError(serverMessage || errorText(err) || t("chat-interactions.outbound_tone_failed"));
      })
      .finally(() => {
        if (seqRef.current === seq) {
          setConverting(false);
          if (abortRef.current === controller) {
            abortRef.current = null;
            inFlightTextRef.current = null;
          }
        }
      });
  }, [locked, converting, crossIdentity, draftedIdentity, selectedIdentity, text, manager, scopeKey]);

  const restore = useCallback(() => {
    if (locked || converting || !activeConverted) return;
    const originalText = activeConverted.originalText;
    setConverted(null);
    setUnchangedNote(null);
    setError("");
    onApplyTextRef.current(originalText);
  }, [locked, converting, activeConverted]);

  const reset = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    inFlightTextRef.current = null;
    seqRef.current += 1;
    setConverting(false);
    setError("");
    setConverted(null);
    setUnchangedNote(null);
  }, []);

  return {
    visible,
    fromIdentity: draftedIdentity,
    toIdentity: selectedIdentity,
    convertedTo: activeConverted?.targetIdentity ?? null,
    unchanged: activeUnchanged,
    converting,
    error,
    disabled: locked,
    convert,
    restore,
    reset,
  };
}

export function OutboundToneBanner({ tone, className }: { tone?: OutboundToneAdaptState; className?: string }) {
  if (!tone || !tone.visible) return null;
  const isConverted = tone.convertedTo !== null;
  const isUnchanged = !isConverted && tone.unchanged;
  const promptKey = isConverted
    ? tone.convertedTo === "user"
      ? "chat-interactions.outbound_tone_converted_user"
      : "chat-interactions.outbound_tone_converted_bot"
    : isUnchanged
      ? "chat-interactions.outbound_tone_unchanged"
      : tone.fromIdentity === "bot"
        ? "chat-interactions.outbound_tone_drafted_bot"
        : "chat-interactions.outbound_tone_drafted_user";
  const actionKey = isConverted
    ? "chat-interactions.outbound_tone_restore"
    : tone.converting
      ? "chat-interactions.outbound_tone_converting"
      : tone.error
        ? "chat-interactions.outbound_tone_retry"
        : tone.toIdentity === "user"
          ? "chat-interactions.outbound_tone_to_user"
          : "chat-interactions.outbound_tone_to_bot";

  return (
    <div
      role="status"
      data-outbound-tone-banner={isConverted ? "converted" : isUnchanged ? "unchanged" : "prompt"}
      className={cx("flex flex-col gap-1 rounded-control bg-inset px-2.5 py-1.5 text-xs leading-snug text-ink-2 shadow-hairline", className)}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="min-w-0 flex-1">{t(promptKey)}</span>
        {!isUnchanged && (
          <Button
            size="sm"
            tone={isConverted ? "quiet" : "secondary"}
            busy={!isConverted && tone.converting}
            disabled={tone.disabled || tone.converting}
            testId={isConverted ? "outbound-tone-restore" : "outbound-tone-convert"}
            onClick={isConverted ? tone.restore : tone.convert}
          >
            {t(actionKey)}
          </Button>
        )}
      </div>
      {tone.error && (
        <span role="alert" data-outbound-tone-error className="text-attention">
          {tone.error}
        </span>
      )}
    </div>
  );
}

const CHIP_POPOVER_WIDTH = 288;
const CHIP_POPOVER_MAX_HEIGHT = 288;
const CHIP_POPOVER_GAP = 6;

function isFocusableOutsideTarget(target: EventTarget | null): boolean {
  return target instanceof HTMLElement
    && Boolean(target.closest('a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"]),[contenteditable="true"]'));
}

/** Shared lazy outbound sender picker with progressive disclosure:
 *  - 0 options -> null
 *  - 1 enabled option matching default with no hint (when compactSingle is true) -> compact single-line indicator ("cards") or quiet static pill ("chip")
 *  - multiple options, disabled option, missing default, or hint -> full accessible role="radiogroup" cards, either inline ("cards") or in an anchored popover ("chip") */
export function OutboundSenderPicker({
  selection,
  variant = "cards",
  actionTone = "send",
  compactSingle = true,
  className,
  permissionMarker = false,
  disabled = false,
  tone,
}: OutboundSenderPickerProps) {
  const labelId = useId();
  const popoverId = useId();
  const [open, setOpen] = useState(false);
  const [place, setPlace] = useState<MenuPlace | null>(null);
  const containerRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const didFocusOpenRef = useRef(false);

  const {
    options: list,
    hasOptions,
    defaultKey,
    selectedKey,
    selected,
    hasEnabled,
    focusIndex,
    busy,
    loading,
    hintText,
    unavailableReason,
    select,
    onGroupKeyDown,
  } = selection;

  const locked = busy || loading || disabled;
  const singleCompact = compactSingle
    && hasOptions
    && list.length === 1
    && Boolean(selected && selected.key && selected.key === defaultKey && !selected.disabled && !hintText);

  if (open && (variant !== "chip" || !hasOptions || singleCompact || locked)) {
    setOpen(false);
  }
  const isOpen = variant === "chip" && open && hasOptions && !singleCompact && !locked;

  const focusIndexRef = useRef(focusIndex);
  focusIndexRef.current = focusIndex;

  const closePopover = useCallback((restoreFocus: boolean) => {
    setOpen(false);
    if (restoreFocus) {
      triggerRef.current?.focus();
    }
  }, []);

  useLayoutEffect(() => {
    if (!isOpen) {
      setPlace(null);
      return;
    }
    const measure = () => {
      const anchor = triggerRef.current;
      const box = popoverRef.current;
      if (!anchor || !box) return;
      const rect = anchor.getBoundingClientRect();
      const screenW = document.documentElement.clientWidth || window.innerWidth;
      const screenH = window.innerHeight;
      const naturalH = Math.min(CHIP_POPOVER_MAX_HEIGHT, box.scrollHeight || box.offsetHeight || 200);
      const roomAbove = rect.top - CHIP_POPOVER_GAP - 8;
      const roomBelow = screenH - 8 - rect.bottom - CHIP_POPOVER_GAP;
      const side: "top" | "bottom" = roomAbove >= naturalH || roomAbove >= roomBelow ? "top" : "bottom";
      const sideRoom = side === "top" ? roomAbove : roomBelow;
      const fittedH = sideRoom >= 120 ? Math.min(naturalH, sideRoom) : Math.min(naturalH, Math.max(0, screenH - 16));
      const at = placeMenu(rect, fittedH, {
        width: CHIP_POPOVER_WIDTH,
        align: "left",
        side,
        screenW,
        screenH,
        gap: CHIP_POPOVER_GAP,
        beside: true,
      });
      const maxHeight = Math.max(
        80,
        Math.min(
          CHIP_POPOVER_MAX_HEIGHT,
          at.maxHeight ?? (sideRoom >= 120 ? sideRoom : Math.max(80, screenH - 16)),
        ),
      );
      const next: MenuPlace = { left: at.left, top: at.top, width: at.width, maxHeight };
      setPlace((prev) => (
        prev && prev.left === next.left && prev.top === next.top && prev.width === next.width && prev.maxHeight === next.maxHeight
          ? prev
          : next
      ));
    };
    measure();
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, { capture: true, passive: true });
    return () => {
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure, { capture: true });
    };
  }, [isOpen, list.length, selectedKey, hintText, unavailableReason]);

  useEffect(() => {
    if (!isOpen) {
      didFocusOpenRef.current = false;
      return;
    }
    if (!place || didFocusOpenRef.current) return;
    didFocusOpenRef.current = true;
    popoverRef.current?.querySelector<HTMLElement>(`[data-sender-option="${focusIndexRef.current}"]`)?.focus();
  }, [isOpen, place]);

  useEffect(() => {
    if (!isOpen) return;
    const containsTarget = (target: EventTarget | null) =>
      target instanceof Node && Boolean(containerRef.current?.contains(target) || popoverRef.current?.contains(target));
    const onKeyDown = (e: globalThis.KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
      e.preventDefault();
      e.stopPropagation();
      closePopover(true);
    };
    const onOutside = (e: Event) => {
      if (containsTarget(e.target)) return;
      closePopover(!isFocusableOutsideTarget(e.target));
    };
    const onFocusIn = (e: FocusEvent) => {
      if (containsTarget(e.target)) return;
      closePopover(false);
    };
    document.addEventListener("keydown", onKeyDown, true);
    document.addEventListener("pointerdown", onOutside, true);
    document.addEventListener("mousedown", onOutside, true);
    document.addEventListener("click", onOutside, true);
    document.addEventListener("focusin", onFocusIn, true);
    return () => {
      document.removeEventListener("keydown", onKeyDown, true);
      document.removeEventListener("pointerdown", onOutside, true);
      document.removeEventListener("mousedown", onOutside, true);
      document.removeEventListener("click", onOutside, true);
      document.removeEventListener("focusin", onFocusIn, true);
    };
  }, [isOpen, closePopover]);

  if (!hasOptions) return null;

  const resolvedClass = className ?? (variant === "chip" ? "" : "mt-2");

  if (singleCompact && selected) {
    const scopeCue = scopeCueLabel(selected.chat_scope);
    if (variant === "chip") {
      const chipEl = (
        <div
          data-outbound-sender="chip-static"
          data-sender-key={selected.key}
          className={cx(
            "inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-chip bg-inset px-2 py-0.5 text-xs text-ink-3 shadow-hairline",
            tone?.visible ? undefined : resolvedClass,
          )}
        >
          <span className="shrink-0">{t("chat-interactions.outbound_sender_label")}</span>
          <span className="min-w-0 truncate font-medium text-ink-2">{selected.label}</span>
          {scopeCue && (
            <span
              data-sender-scope={selected.chat_scope}
              className={cx(
                "rounded-chip px-1.5 py-0.5 text-submeta font-medium whitespace-nowrap",
                selected.chat_scope === "owner_dm"
                  ? "bg-accent-tint text-accent-ink"
                  : "bg-inset text-ink-2 shadow-hairline",
              )}
            >
              {scopeCue}
            </span>
          )}
        </div>
      );
      if (!tone?.visible) return chipEl;
      return (
        <div className={cx("inline-flex max-w-full flex-wrap items-center gap-1.5", resolvedClass)}>
          {chipEl}
          <OutboundToneBanner tone={tone} className="w-full" />
        </div>
      );
    }
    const compactEl = (
      <div
        data-outbound-sender="compact"
        data-sender-key={selected.key}
        className={cx(
          "flex min-w-0 flex-wrap items-center gap-1.5 text-xs text-ink-3",
          tone?.visible ? undefined : resolvedClass,
        )}
      >
        <span className="shrink-0">{t("chat-interactions.outbound_sender_label")}</span>
        <span className="min-w-0 truncate font-medium text-ink-2">{selected.label}</span>
        {scopeCue && (
          <span
            data-sender-scope={selected.chat_scope}
            className={cx(
              "rounded-chip px-1.5 py-0.5 text-submeta font-medium whitespace-nowrap",
              selected.chat_scope === "owner_dm"
                ? "bg-accent-tint text-accent-ink"
                : "bg-inset text-ink-2 shadow-hairline",
            )}
          >
            {scopeCue}
          </span>
        )}
        {selected.detail && (
          <span className="min-w-0 truncate text-label text-ink-3">· {selected.detail}</span>
        )}
      </div>
    );
    if (!tone?.visible) return compactEl;
    return (
      <div className={cx("flex min-w-0 flex-col gap-1.5", resolvedClass)}>
        {compactEl}
        <OutboundToneBanner tone={tone} />
      </div>
    );
  }

  const pickRequiredKey = actionTone === "allow"
    ? "chat-interactions.outbound_sender_pick_required"
    : "chat-interactions.outbound_sender_pick_send";
  const pickAvailableKey = actionTone === "allow"
    ? "chat-interactions.outbound_sender_pick_available"
    : "chat-interactions.outbound_sender_pick_available_send";
  const noneAvailableKey = actionTone === "allow"
    ? "chat-interactions.outbound_sender_none_available"
    : "chat-interactions.outbound_sender_none_available_send";

  const radioCards = (fieldsetClassName?: string, includeTone = true) => (
    <fieldset
      disabled={locked}
      className={cx("flex min-w-0 flex-col gap-1.5", fieldsetClassName)}
      data-outbound-sender="cards"
      data-permission-sender={permissionMarker ? "" : undefined}
    >
      <div id={labelId} className="text-xs font-medium text-ink-3">
        {t("chat-interactions.outbound_sender_label")}
      </div>
      <div
        role="radiogroup"
        aria-labelledby={labelId}
        onKeyDown={onGroupKeyDown}
        className="flex flex-col gap-1"
      >
        {list.map((opt, i) => {
          const isSelected = Boolean(opt.key) && opt.key === selectedKey;
          const isDisabled = Boolean(opt.disabled);
          const scopeCue = scopeCueLabel(opt.chat_scope);
          return (
            <button
              key={opt.key || i}
              type="button"
              role="radio"
              aria-checked={isSelected}
              aria-disabled={isDisabled || undefined}
              tabIndex={i === focusIndex ? 0 : -1}
              data-sender-option={i}
              data-sender-key={opt.key}
              onClick={() => {
                select(opt.key);
                if (variant === "chip" && !locked && !isDisabled && Boolean(opt.key)) {
                  closePopover(true);
                }
              }}
              className={cx(
                "touch-hit flex w-full items-start gap-2 rounded-control px-2.5 py-1.5 text-left transition-colors",
                isSelected
                  ? isDisabled
                    ? "bg-inset text-ink-2 shadow-hairline ring-1 ring-line-strong"
                    : "bg-field text-ink shadow-hairline ring-1 ring-accent"
                  : isDisabled
                    ? "bg-inset text-ink-3 opacity-70 hover:bg-hover"
                    : "bg-surface text-ink-2 shadow-hairline hover:bg-hover",
              )}
            >
              <span
                aria-hidden
                className={cx(
                  "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full transition-colors",
                  isSelected
                    ? isDisabled
                      ? "bg-ink-3 text-surface"
                      : "bg-ink text-canvas"
                    : "shadow-btn",
                )}
              >
                {isSelected && <span className="size-1.5 rounded-full bg-current" />}
              </span>
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-center gap-1.5">
                  <span className={cx("text-meta leading-snug font-medium", isDisabled ? "text-ink-3" : isSelected ? "text-ink" : "text-ink-2")}>
                    {opt.label}
                  </span>
                  {scopeCue && (
                    <span
                      data-sender-scope={opt.chat_scope}
                      className={cx(
                        "rounded-chip px-1.5 py-0.5 text-submeta font-medium whitespace-nowrap",
                        opt.chat_scope === "owner_dm"
                          ? "bg-accent-tint text-accent-ink"
                          : "bg-inset text-ink-2 shadow-hairline",
                      )}
                    >
                      {scopeCue}
                    </span>
                  )}
                  {isDisabled && (
                    <span
                      data-sender-unavailable-badge
                      className="rounded-chip bg-inset px-1.5 py-0.5 text-submeta font-medium whitespace-nowrap text-attention shadow-hairline"
                    >
                      {t("chat-interactions.outbound_sender_unavailable")}
                    </span>
                  )}
                </span>
                {opt.detail && (
                  <span className={cx("mt-0.5 block text-label leading-snug", isDisabled ? "text-ink-3" : "text-ink-2")}>
                    {opt.detail}
                  </span>
                )}
              </span>
            </button>
          );
        })}
      </div>
      {!selected && (
        <div role="status" data-sender-status className="rounded-control bg-inset px-2.5 py-1.5 text-xs leading-snug text-attention shadow-hairline">
          {t(hasEnabled ? pickRequiredKey : noneAvailableKey)}
        </div>
      )}
      {selected?.disabled && (
        <div role="status" data-sender-status className="flex flex-col gap-0.5 rounded-control bg-inset px-2.5 py-1.5 text-xs leading-snug text-attention shadow-hairline">
          {unavailableReason && <span data-sender-unavailable-reason className="font-medium">{unavailableReason}</span>}
          <span className="text-ink-2">
            {t(hasEnabled ? pickAvailableKey : noneAvailableKey)}
          </span>
        </div>
      )}
      {hintText && (
        <div role="status" data-sender-hint className="rounded-control bg-inset px-2.5 py-1.5 text-xs leading-snug text-ink-2 shadow-hairline">
          {hintText}
        </div>
      )}
      {includeTone && <OutboundToneBanner tone={tone} />}
    </fieldset>
  );

  if (variant === "chip") {
    const selectedScopeCue = selected ? scopeCueLabel(selected.chat_scope) : "";
    const attention = !selected || Boolean(selected.disabled);
    return (
      <div ref={containerRef} className={cx("relative inline-flex max-w-full flex-wrap items-center gap-1.5", resolvedClass)}>
        <button
          ref={triggerRef}
          type="button"
          disabled={locked}
          data-outbound-sender="chip"
          data-sender-key={selectedKey || undefined}
          aria-haspopup="dialog"
          aria-expanded={isOpen}
          aria-controls={isOpen ? popoverId : undefined}
          onClick={() => {
            if (!locked) setOpen((v) => !v);
          }}
          onKeyDown={(e) => {
            if (locked) return;
            if ((e.key === "ArrowDown" || e.key === "ArrowUp") && !isOpen) {
              e.preventDefault();
              setOpen(true);
            }
          }}
          className={cx(
            "touch-hit inline-flex max-w-full min-w-0 items-center gap-1.5 rounded-chip px-2 py-1 text-xs transition-colors disabled:opacity-50",
            attention
              ? "bg-inset text-attention shadow-hairline ring-1 ring-line-strong hover:bg-hover"
              : isOpen
                ? "bg-field text-ink shadow-hairline ring-1 ring-accent"
                : "bg-surface text-ink-2 shadow-hairline hover:bg-hover",
          )}
        >
          <span className="shrink-0 text-ink-3">{t("chat-interactions.outbound_sender_label")}</span>
          <span className={cx("min-w-0 truncate font-medium", attention ? "text-attention" : "text-ink")}>
            {selected
              ? selected.label
              : t(hasEnabled ? "chat-interactions.outbound_sender_choose" : "chat-interactions.outbound_sender_unavailable")}
          </span>
          {selected && selectedScopeCue && (
            <span
              data-sender-scope={selected.chat_scope}
              className={cx(
                "rounded-chip px-1.5 py-0.5 text-submeta font-medium whitespace-nowrap",
                selected.chat_scope === "owner_dm"
                  ? "bg-accent-tint text-accent-ink"
                  : "bg-inset text-ink-2 shadow-hairline",
              )}
            >
              {selectedScopeCue}
            </span>
          )}
          {selected?.disabled && (
            <span
              data-sender-unavailable-badge
              className="rounded-chip bg-inset px-1.5 py-0.5 text-submeta font-medium whitespace-nowrap text-attention shadow-hairline"
            >
              {t("chat-interactions.outbound_sender_unavailable")}
            </span>
          )}
          <Icon name="chevron" size={12} className="shrink-0 text-ink-3" />
        </button>
        {!isOpen && !selected && (
          <span role="status" data-sender-status className="min-w-0 text-xs leading-snug text-attention">
            {t(hasEnabled ? pickRequiredKey : noneAvailableKey)}
          </span>
        )}
        {!isOpen && selected?.disabled && (
          <span role="status" data-sender-status className="min-w-0 text-xs leading-snug text-attention">
            {unavailableReason
              ? <span data-sender-unavailable-reason>{unavailableReason}</span>
              : t(hasEnabled ? pickAvailableKey : noneAvailableKey)}
          </span>
        )}
        {!isOpen && selected && !selected.disabled && hintText && (
          <span role="status" data-sender-hint className="min-w-0 text-xs leading-snug text-ink-3">
            {hintText}
          </span>
        )}
        {tone?.visible && <OutboundToneBanner tone={tone} className="w-full" />}
        {isOpen && typeof document !== "undefined" && createPortal(
          <div
            ref={popoverRef}
            id={popoverId}
            role="dialog"
            aria-labelledby={labelId}
            data-outbound-sender-popover=""
            className="fixed z-50 overflow-y-auto rounded-[16px] border border-line bg-surface p-2 shadow-raised"
            style={place
              ? { left: place.left, top: place.top, width: place.width, maxHeight: place.maxHeight } satisfies CSSProperties
              : { left: 0, top: 0, width: CHIP_POPOVER_WIDTH, maxHeight: CHIP_POPOVER_MAX_HEIGHT, visibility: "hidden" } satisfies CSSProperties}
          >
            {radioCards(undefined, false)}
          </div>,
          document.body,
        )}
      </div>
    );
  }

  return radioCards(resolvedClass);
}
