import type { KeyboardEvent } from "react";
import { overlayOpen, typingIn } from "../../lib/inbox-keys";
import { isShortcutsHeld } from "../../lib/shortcuts";

// Numbers and arrows move focus. Only the existing button activates a choice,
// including its second confirmation when an answer affects someone else.
export function moveDecisionFocus(event: KeyboardEvent<HTMLElement>) {
  const root = event.currentTarget;
  const doc = root.ownerDocument;
  const target = event.target;
  if (!(target instanceof HTMLElement) || doc.activeElement !== target || !root.contains(target) ||
    event.defaultPrevented || typingIn(target) || window.personaDesktop) return;
  const option = target.matches("button[data-choice-index]");
  const list = root.matches("[data-choice-list]");
  if (list ? !option : target !== root && !target.matches("[data-needs-title], [data-needs-toggle]")) return;

  const activate = option && (event.key === "Enter" || event.key === " ");
  if (event.repeat || event.altKey || event.metaKey || event.ctrlKey || event.shiftKey ||
    event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229 ||
    target.closest("[inert], [hidden], [aria-hidden=true], fieldset[disabled]") ||
    isShortcutsHeld() || overlayOpen(doc) || doc.querySelector("dialog[open], [data-shortcut-layer]")) {
    if (activate) event.preventDefault();
    return;
  }
  if (activate) return;
  const step = event.key === "ArrowUp" || event.key === "ArrowLeft" ? -1
    : event.key === "ArrowDown" || event.key === "ArrowRight" ? 1 : 0;
  const useDefault = target === root && !list && event.key === "Enter";
  if (!useDefault && !step && !/^[1-4]$/.test(event.key)) return;
  // An expanded task can contain several decisions. Without an active option,
  // don't guess which one the owner meant.
  if (!list && root.querySelectorAll("[data-choice-list]").length !== 1) return;
  const buttons = Array.from(root.querySelectorAll<HTMLButtonElement>("button[data-choice-index]"));
  const count = buttons.length;
  const current = buttons.findIndex((button) => button === target);
  // Only an explicitly recommended, visible option is a default. A focused
  // header control still owns its Enter. The button retains its confirmation.
  const arrow = event.key === "ArrowUp" ? "↑" : event.key === "ArrowDown" ? "↓" : undefined;
  const assigned = arrow ? buttons.findIndex(button => button.dataset.choiceArrow === arrow) : -1;
  let index: number;
  if (useDefault) index = buttons.findIndex(button => button.hasAttribute("data-choice-default"));
  else if (!step) index = Number(event.key) - 1;
  else if (assigned >= 0) index = assigned;
  else if (current >= 0) index = (current + step + count) % count;
  else index = count === 2 ? (step < 0 ? 0 : 1) : (step < 0 ? count - 1 : 0);
  const next = buttons[index];
  if (!next || next.disabled || next.closest("[inert], [hidden], [aria-hidden=true], fieldset[disabled]")) return;
  event.preventDefault();
  event.stopPropagation();
  next.focus({ preventScroll: true });
  next.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  if (useDefault && doc.activeElement === next && next.isConnected) next.click();
}

// For two choices each row owns its direction. With more choices, only
// exchange Enter and the destination's key. A number-only row can trade too.
export function decisionKeys(count: number, selected: number, previous?: readonly string[]) {
  if (count < 3) return Array.from({ length: count }, (_, i) =>
    i === selected ? "↵" : count === 1 ? "" : i === 0 ? "↑" : "↓");
  const keys = previous?.length === count && previous.includes("↵")
    ? [...previous] : ["↑", "↵", "↓", ""].slice(0, count);
  const from = keys.indexOf("↵");
  if (selected < 0 || selected >= count) keys[from] = "";
  else [keys[from], keys[selected]] = [keys[selected], keys[from]];
  return keys;
}
