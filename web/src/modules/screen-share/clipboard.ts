// The clipboard between this browser and the live screen (#34991). noVNC carries it on the wire both ways: ServerCutText
// (and the Extended Clipboard pseudo-encoding, UTF-8) arrives as its `clipboard` event, and `clipboardPasteFrom` sends
// ClientCutText. Both work only while the user is in control (noVNC drops them view only). What the browser lets the
// page do with its own clipboard decides the rest:
//
// - Remote → here: each text the remote desktop copies is written to this clipboard (Async Clipboard API). A browser
//   that refuses (no recent key press or click, as Safari asks) writes it on the next click or key press on the
//   screen (`gesture`), within GESTURE_RETRY_MS: later, it could overwrite something copied here since.
// - Here → remote: Ctrl/Cmd+V while in control lets the browser paste natively into a hidden box (`catchPaste`): its
//   `paste` event carries the text with no permission and no prompt in any browser (Guacamole's and xterm.js's way).
//   Where no paste comes, the Async Clipboard read is tried (the key press is the gesture it asks for). The text goes
//   over, then V is pressed on the remote so its app pastes it. Coming back to the page sends what changed, but only
//   where reading is already allowed: it never asks for permission or shows a paste prompt by itself.
// A manual clipboard panel (noVNC's, Guacamole's and KasmVNC's way) waits on the screen page's UI-governance audit
// (#34991's follow-up); everything here works without a control.

/** The part of noVNC's RFB this uses. */
export type ClipboardRFB = Pick<EventTarget, "addEventListener" | "removeEventListener"> & {
  clipboardPasteFrom(text: string): void;
  sendKey(keysym: number, code: string | null, down?: boolean): void;
};

/** This browser's clipboard, as far as it lets the page at it. */
export type LocalClipboard = {
  read?: () => Promise<string>;
  write?: (text: string) => Promise<void>;
  /** Whether reading is allowed without asking: "granted", or anything else (asked, refused, or no way to tell). */
  readAllowed?: () => Promise<boolean>;
};

export function browserClipboard(nav: Navigator | undefined = typeof navigator === "undefined" ? undefined : navigator): LocalClipboard {
  const c = nav?.clipboard;
  return {
    read: c?.readText ? () => c.readText() : undefined,
    write: c?.writeText ? (text) => c.writeText(text) : undefined,
    readAllowed: async () => {
      try {
        const s = await nav?.permissions?.query({ name: "clipboard-read" as PermissionName });
        return s?.state === "granted";
      } catch {
        return false; // Firefox and Safari know no such permission: they ask on every read
      }
    },
  };
}

export type ClipboardState = {
  /** The remote desktop's last copied text, and whether it is on this clipboard too. */
  remote: string | null;
  copied: boolean;
  /** The last text sent to the remote clipboard. */
  sent: string | null;
};

export const emptyClipboard: ClipboardState = { remote: null, copied: false, sent: null };

const XK_v = 0x76;
const XK_V = 0x56;
/** How long the remote gets to take the text before V is pressed there. With the Extended Clipboard the server asks
 *  for the text after a notify, a round trip; pressed at once, the remote app could paste what was there before. */
export const PASTE_DELAY_MS = 120;
/** How long after the remote copied a refused text the next gesture on the screen still writes it here. */
export const GESTURE_RETRY_MS = 30_000;

/** Whether a key press is the paste shortcut: Ctrl+V or Cmd+V (Shift too, a terminal's paste), not with Alt. */
export function isPasteKey(e: Pick<KeyboardEvent, "code" | "key" | "ctrlKey" | "metaKey" | "altKey">): boolean {
  if (e.altKey || !(e.ctrlKey || e.metaKey)) return false;
  return e.code === "KeyV" || e.key === "v" || e.key === "V";
}

export type ClipboardSync = {
  /** A click or key press on the screen: a remote text the browser refused to write goes now, inside the gesture. */
  gesture(): void;
  /** Coming back to the page: what this clipboard holds now goes over when reading needs no prompt and it changed. */
  pull(): Promise<void>;
  /** A key press on the screen. "native": the paste shortcut, left to the browser to paste into the hidden box (the
   *  caller stops it reaching noVNC, but not its default); "taken": the paste shortcut, handled here (the caller stops
   *  it and its default); false: not for the clipboard. */
  key(e: KeyboardEvent): "native" | "taken" | false;
  stop(): void;
};

export function clipboardSync({
  rfb,
  local,
  inControl,
  onState,
  catchPaste,
  wait = (ms) => new Promise((r) => setTimeout(r, ms)),
  now = () => Date.now(),
}: {
  rfb: ClipboardRFB;
  local: LocalClipboard;
  inControl: () => boolean;
  /** What the sync knows, after each change (tests read it; the page shows nothing of it). */
  onState?: (s: ClipboardState) => void;
  /** Called during the paste shortcut's keydown: moves focus where the browser's own paste lands and resolves with
   *  its text, or null when none came (an empty or non-text clipboard). */
  catchPaste?: () => Promise<string | null>;
  wait?: (ms: number) => Promise<void>;
  now?: () => number;
}): ClipboardSync {
  let state = emptyClipboard;
  let stopped = false;
  let remoteHas: string | null = null; // what the remote clipboard holds as far as this page knows: copied there, or sent
  let pending: { text: string; at: number } | null = null; // a remote text the browser refused to write, for the next gesture

  const set = (s: Partial<ClipboardState>) => {
    if (stopped) return;
    state = { ...state, ...s };
    onState?.(state);
  };
  const write = async (text: string): Promise<boolean> => {
    if (!local.write) return false;
    try {
      await local.write(text);
      return true;
    } catch {
      return false;
    }
  };
  const read = async (): Promise<string | null> => {
    if (!local.read) return null;
    try {
      return await local.read();
    } catch {
      return null;
    }
  };
  const send = (text: string) => {
    if (stopped || !inControl()) return;
    rfb.clipboardPasteFrom(text);
    remoteHas = text;
    set({ sent: text });
  };
  // What the remote already holds needs no trip (and a text it just copied is not sent back to it).
  const fresh = (text: string) => text !== "" && text !== remoteHas;

  const onClipboard = (e: Event) => {
    const text = (e as CustomEvent<{ text?: string }>).detail?.text;
    if (typeof text !== "string") return;
    remoteHas = text;
    pending = null;
    set({ remote: text, copied: false });
    const at = now();
    void write(text).then((ok) => {
      if (state.remote !== text) return;
      if (ok) set({ copied: true });
      else pending = { text, at };
    });
  };
  rfb.addEventListener("clipboard", onClipboard);

  return {
    gesture() {
      const p = pending;
      if (!p || stopped || !inControl()) return;
      pending = null;
      if (now() - p.at > GESTURE_RETRY_MS) return;
      // called inside the event handler: the write starts while the gesture counts
      void write(p.text).then((ok) => {
        if (ok && state.remote === p.text) set({ copied: true });
      });
    },
    async pull() {
      if (stopped || !inControl() || !local.read || !local.readAllowed || !(await local.readAllowed())) return;
      const text = await read();
      if (text !== null && fresh(text)) send(text);
    },
    key(e) {
      if (stopped || !inControl() || e.type !== "keydown" || !isPasteKey(e)) return false;
      // nothing to read: the key goes on as it is, and pastes the remote's own clipboard
      if (!catchPaste && !local.read) return false;
      const keysym = e.shiftKey ? XK_V : XK_v;
      const caught = catchPaste?.(); // now, while the key is down: the browser pastes after this handler
      void (async () => {
        let text = caught ? await caught : null;
        if (text === null) text = await read();
        // nothing to send (refused, empty or not text): V alone pastes what the remote holds
        if (text !== null && fresh(text)) {
          send(text);
          await wait(PASTE_DELAY_MS);
        }
        // The modifier went to the remote with its own key press: V there now, down and up (its release here is one
        // noVNC never saw go down, so it drops it).
        if (!stopped && inControl()) rfb.sendKey(keysym, "KeyV");
      })();
      return caught ? "native" : "taken";
    },
    stop() {
      stopped = true;
      rfb.removeEventListener("clipboard", onClipboard);
    },
  };
}

/** How long the hidden box waits for the browser's paste before the Async Clipboard read is tried. */
export const PASTE_WAIT_MS = 300;

/** The hidden box the browser's own paste lands in (`catchPaste`): focused at once, resolved with the pasted text (or
 *  null after PASTE_WAIT_MS), then removed and `refocus` called so the screen takes the keys again. */
export function pasteCatcher(doc: Document, refocus: () => void): () => Promise<string | null> {
  return () => {
    const box = doc.createElement("textarea");
    box.setAttribute("aria-hidden", "true");
    box.tabIndex = -1;
    box.style.cssText = "position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;pointer-events:none";
    doc.body.append(box);
    box.focus({ preventScroll: true });
    return new Promise((resolve) => {
      let done = false;
      const finish = (text: string | null) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        box.remove();
        refocus();
        resolve(text);
      };
      const timer = setTimeout(() => finish(null), PASTE_WAIT_MS);
      box.addEventListener("paste", (e) => {
        const text = e.clipboardData?.getData("text/plain") ?? "";
        e.preventDefault();
        finish(text === "" ? null : text);
      });
    });
  };
}
