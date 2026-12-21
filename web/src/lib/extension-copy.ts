// UI v18 local clipboard copy action (docs/extensions/extensions.md "UI version 18: local forms, copy and sheet navigation").
// Runs strictly on the client after a user gesture, never initiates an RPC, never persists or logs copied text, and
// clears the clipboard after clear_after_seconds only when the clipboard still holds the exact copied value.
import type { CopyAction } from "./extension-wire";
import type { WebBundleCopyRefConsumeResponse } from "./extension-web-bundle";
import { t } from "../i18n";
import { toast } from "../ui/atoms";

const MIN_CLEAR_SECONDS = 5;
const MAX_CLEAR_SECONDS = 300;

interface PendingClear {
  timer: ReturnType<typeof setTimeout>;
  clearSecret: () => void;
}

let pendingClear: PendingClear | null = null;
let pageHideWired = false;

function cancelPendingClear() {
  if (!pendingClear) return;
  clearTimeout(pendingClear.timer);
  pendingClear.clearSecret();
  pendingClear = null;
}

function wirePageHide() {
  if (pageHideWired || typeof window === "undefined") return;
  pageHideWired = true;
  window.addEventListener("pagehide", () => cancelPendingClear());
}

/** Writes text to the clipboard with a safe non-secure-context fallback that scrubs its temporary DOM node. */
async function writeCopyText(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && typeof navigator.clipboard?.writeText === "function") {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through to execCommand fallback when clipboard API is unavailable or blocked in non-secure contexts.
    }
  }
  if (typeof document === "undefined" || !document.body) return false;
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.setAttribute("readonly", "");
  ta.style.position = "fixed";
  ta.style.opacity = "0";
  ta.style.pointerEvents = "none";
  document.body.appendChild(ta);
  try {
    ta.select();
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    // Scrub before detaching so sensitive values do not linger in DOM memory.
    ta.value = "";
    ta.remove();
  }
}

function validClearSeconds(seconds: number | undefined): number | undefined {
  if (typeof seconds !== "number" || !Number.isSafeInteger(seconds)) return undefined;
  if (seconds < MIN_CLEAR_SECONDS || seconds > MAX_CLEAR_SECONDS) return undefined;
  return seconds;
}

/** Schedules a best-effort clipboard clear after `seconds` if and only if the clipboard still equals `text`. */
function scheduleClipboardClear(text: string, seconds: number) {
  cancelPendingClear();
  wirePageHide();
  let expected: string | null = text;
  const entry: PendingClear = {
    clearSecret: () => {
      expected = null;
    },
    timer: setTimeout(() => {
      const target = expected;
      expected = null;
      if (pendingClear === entry) pendingClear = null;
      if (target === null) return;
      if (typeof navigator === "undefined" || typeof navigator.clipboard?.readText !== "function" || typeof navigator.clipboard?.writeText !== "function") {
        return;
      }
      void navigator.clipboard.readText().then(
        (current) => {
          if (current === target) return navigator.clipboard.writeText("").catch(() => {});
        },
        () => {
          // Clipboard read permission denied or unfocused: never overwrite unknown clipboard content.
        },
      );
    }, seconds * 1000),
  };
  pendingClear = entry;
}

/** Builds the honest user-facing toast message for a completed UI v18 copy action. */
export function copyToastMessage(copy: CopyAction): string {
  if (copy.toast) return copy.toast;
  const clearSeconds = validClearSeconds(copy.clear_after_seconds);
  if (copy.sensitive && clearSeconds !== undefined) {
    return copy.label
      ? t("settings-extensionview.copied_label_clear", { label: copy.label, seconds: clearSeconds })
      : t("settings-extensionview.copied_clear", { seconds: clearSeconds });
  }
  return copy.label
    ? t("settings-extensionview.copied_label", { label: copy.label })
    : t("ui-atoms.copied");
}

/** Executes a UI v18 local clipboard copy action with feedback and optional guarded auto-clear. */
export async function runCopyAction(copy: CopyAction): Promise<boolean> {
  if (!copy.text) return false;
  const ok = await writeCopyText(copy.text);
  if (!ok) {
    toast(t("ui-atoms.copy_failed"), "error");
    return false;
  }
  const clearSeconds = validClearSeconds(copy.clear_after_seconds);
  if (clearSeconds !== undefined) {
    scheduleClipboardClear(copy.text, clearSeconds);
  }
  toast(copyToastMessage(copy), "ok");
  return true;
}

export async function runProtectedCopy(copy: WebBundleCopyRefConsumeResponse): Promise<void> {
  const seconds = validClearSeconds(copy.clear_after_seconds);
  if (!seconds || copy.sensitive !== true || !copy.text) throw new Error("Invalid protected copy");
  await navigator.clipboard.writeText(copy.text);
  scheduleClipboardClear(copy.text, seconds);
  toast(t("extensions-webbundle.protected_copied", { seconds }), "ok");
}

/** Cancels any pending clipboard clear timer and drops its in-memory reference (for tests/reset). */
export function resetPendingClipboardClear(): void {
  cancelPendingClear();
}
