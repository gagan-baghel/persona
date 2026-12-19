import type { KeyboardEvent } from "react";
import { overlayOpen } from "../../lib/inbox-keys";
import { isShortcutsHeld } from "../../lib/shortcuts";

// The permission chunk may still be loading after the user opens a tray or pages.
// Stop waiting if focus leaves the opener or if this card cannot be approved.
export function focusOpenedPermission(container: HTMLElement, opener: Element, matches: (card: HTMLElement) => boolean) {
  const doc = container.ownerDocument;
  const focus = () => {
    if (doc.activeElement !== opener || !container.isConnected || overlayOpen(doc) ||
      doc.querySelector("dialog[open], [data-shortcut-layer]")) return true;
    const card = container.querySelector<HTMLElement>("[data-card-keys]");
    if (!card) return false;
    if (matches(card) && card.querySelector('button[data-permission-action="allow"]:enabled') &&
      !card.closest("[inert], [hidden], [aria-hidden=true], fieldset[disabled]")) card.focus({ preventScroll: true });
    return true;
  };
  if (focus() || typeof MutationObserver === "undefined") return;
  const observer = new MutationObserver(() => { if (focus()) stop(); });
  const stop = () => {
    observer.disconnect();
    doc.removeEventListener("focusin", stop, true);
  };
  doc.addEventListener("focusin", stop, true);
  observer.observe(container, { childList: true, subtree: true });
  return stop;
}

// Keep approval in the existing handlers. Arrows can only focus one of the
// displayed footer actions. Never turn a missing Allow into a different default.
export function permissionActionKeys(event: KeyboardEvent<Element>, paused: boolean,
  original: (event: KeyboardEvent<Element>) => void) {
  const root = event.currentTarget;
  const target = event.target;
  const step = event.key === "ArrowUp" || event.key === "ArrowLeft" ? -1
    : event.key === "ArrowDown" || event.key === "ArrowRight" ? 1 : 0;
  const activate = event.key === "Enter" || event.key === " ";
  if (window.personaDesktop || (!step && !activate) || !(target instanceof HTMLElement) ||
    (target !== root && !target.matches("button[data-permission-action]"))) {
    original(event);
    return;
  }
  const doc = root.ownerDocument;
  if (event.defaultPrevented || event.repeat || event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229 ||
    event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || isShortcutsHeld() || overlayOpen(doc) ||
    doc.querySelector("dialog[open], [data-shortcut-layer]") ||
    target.closest("[hidden], [aria-hidden=true], [inert], fieldset[disabled]")) {
    if (activate) event.preventDefault();
    return;
  }
  if (paused) return;
  if (activate) {
    original(event);
    return;
  }
  if (target !== doc.activeElement) return;
  const buttons = Array.from(root.querySelectorAll<HTMLButtonElement>("button[data-permission-action]:enabled"))
    .filter(el => !el.closest("[hidden], [aria-hidden=true], [inert]") && el.closest("[data-card-keys]") === root);
  if (!buttons.length) return;
  const index = buttons.findIndex(button => target === root
    ? button.dataset.permissionAction === "allow" : button === target);
  if (index < 0 && target !== root) return;
  const next = index < 0 ? (step < 0 ? buttons.length - 1 : 0) : (index + step + buttons.length) % buttons.length;
  event.preventDefault();
  event.stopPropagation();
  buttons[next].focus();
}
