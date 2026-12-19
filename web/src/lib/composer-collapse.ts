// Pure guard logic and React context for automatic composer collapsing on compact/mobile viewports,
// split panes, and side panels. Desktop single-chat view stays always expanded to preserve native UX.
import { createContext, useContext } from "react";

export type ComposerSurfaceMode = "normal" | "split" | "side-panel";

export const COMPOSER_IDLE_AUTO_COLLAPSE_MS = 15_000;

export const ComposerSurfaceContext = createContext<ComposerSurfaceMode>("normal");

export function useComposerSurfaceMode(): ComposerSurfaceMode {
  return useContext(ComposerSurfaceContext);
}

/** Only compact/mobile viewports, split panes, and side panels use collapsible composer behavior. */
export function isComposerCollapsibleSurface(surfaceMode: ComposerSurfaceMode, isNarrowViewport: boolean): boolean {
  return isNarrowViewport || surfaceMode === "split" || surfaceMode === "side-panel";
}

export interface ComposerDefaultCollapseInput {
  surfaceMode: ComposerSurfaceMode;
  isNarrowViewport: boolean;
  isEmptyWelcome: boolean;
  hasDraftContent: boolean;
  needsImmediateInput: boolean;
}

/** Collapse by default on narrow/phone viewports, side panels, and multi-pane split views unless draft/welcome needs input. */
export function shouldDefaultCollapseComposer(input: ComposerDefaultCollapseInput): boolean {
  if (input.hasDraftContent || input.needsImmediateInput) {
    return false;
  }
  if (input.surfaceMode === "split" || input.surfaceMode === "side-panel") {
    return true;
  }
  if (input.isEmptyWelcome) {
    return false;
  }
  return input.isNarrowViewport;
}

export interface ComposerIdleGuardState {
  hasDraftText: boolean;
  hasAttachmentsOrQuotes: boolean;
  isSubmittingOrLoading: boolean;
  isComposing: boolean;
  isDictating: boolean;
  hasOpenPopover: boolean;
  hasUnsyncedNativeValue: boolean;
  isDomFocused: boolean;
  allowIdleEmptyFocus?: boolean;
}

/** Decide whether an expanded composer may auto-collapse after idle timeout without losing user work or state. */
export function canAutoCollapseComposer(state: ComposerIdleGuardState): boolean {
  if (state.hasDraftText) return false;
  if (state.hasAttachmentsOrQuotes) return false;
  if (state.isSubmittingOrLoading) return false;
  if (state.isComposing) return false;
  if (state.isDictating) return false;
  if (state.hasOpenPopover) return false;
  if (state.hasUnsyncedNativeValue) return false;
  if (state.isDomFocused && state.allowIdleEmptyFocus === false) return false;
  return true;
}

export interface ComposerDomGuardSnapshot {
  isDomFocused: boolean;
  hasOpenPopover: boolean;
  isDictating: boolean;
  hasUnsyncedNativeValue: boolean;
  hasStagedContent: boolean;
}

function isElementVisible(el: Element): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const rect = el.getBoundingClientRect();
  if (rect.width <= 0 || rect.height <= 0) return false;
  const style = window.getComputedStyle(el);
  return style.display !== "none" && style.visibility !== "hidden" && style.opacity !== "0";
}

/** Inspect the live DOM around a composer shell to guard against collapsing over active text, attachments, quotes, dictation, or open menus. */
export function probeComposerDomGuard(container: HTMLElement | null): ComposerDomGuardSnapshot {
  if (typeof document === "undefined" || !container) {
    return {
      isDomFocused: false,
      hasOpenPopover: false,
      isDictating: false,
      hasUnsyncedNativeValue: false,
      hasStagedContent: false,
    };
  }
  const active = document.activeElement;
  const isDomFocused = Boolean(active && container.contains(active));

  let hasUnsyncedNativeValue = false;
  const textareas = container.querySelectorAll("textarea");
  for (const ta of textareas) {
    if (ta.value.trim().length > 0) {
      hasUnsyncedNativeValue = true;
      break;
    }
  }
  if (!hasUnsyncedNativeValue) {
    const editables = container.querySelectorAll('[contenteditable="true"]');
    for (const ed of editables) {
      if ((ed.textContent ?? "").trim().length > 0) {
        hasUnsyncedNativeValue = true;
        break;
      }
    }
  }

  // Match real Composer staged-content markers: populated attachments/files, quote bars, forwards, pasted blocks, and skill/context chips.
  const hasStagedContent = Boolean(
    container.querySelector(
      "[data-composer-attachments] > *, [data-quotes], [data-forwards], [data-composer-staged], [data-composer-image-expanded]",
    ),
  );

  const isDictating = Boolean(container.querySelector('[data-dictating="true"], [aria-pressed="true"][data-composer-mic]'));

  // Only treat menus/listboxes as blocking this composer when owned by or anchored from inside this composer
  // (or when a modal dialog is open over the workspace), so another split pane's menu never blocks this pane.
  let hasOpenPopover = false;
  const hasOwnExpandedTrigger = Boolean(container.querySelector('[aria-expanded="true"][aria-haspopup]'));
  const localPopovers = container.querySelectorAll('[role="menu"], [role="listbox"], [role="dialog"]');
  for (const pop of localPopovers) {
    if (isElementVisible(pop)) {
      hasOpenPopover = true;
      break;
    }
  }
  if (!hasOpenPopover && (hasOwnExpandedTrigger || isDomFocused)) {
    const portalPopovers = document.querySelectorAll('[role="menu"], [role="listbox"]');
    for (const pop of portalPopovers) {
      if (isElementVisible(pop)) {
        hasOpenPopover = true;
        break;
      }
    }
  }
  if (!hasOpenPopover) {
    const dialogs = document.querySelectorAll('[role="dialog"][aria-modal="true"]');
    for (const dlg of dialogs) {
      if (isElementVisible(dlg)) {
        hasOpenPopover = true;
        break;
      }
    }
  }

  return {
    isDomFocused,
    hasOpenPopover,
    isDictating,
    hasUnsyncedNativeValue,
    hasStagedContent,
  };
}
