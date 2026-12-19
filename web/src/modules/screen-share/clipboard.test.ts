// @vitest-environment jsdom
// The clipboard between the browser and the live screen (#34991): what the remote copies lands here, Ctrl/Cmd+V sends
// this clipboard before V reaches the remote, and a refused write waits for the next gesture.
import { describe, expect, it, vi } from "vitest";
import { clipboardSync, GESTURE_RETRY_MS, isPasteKey, PASTE_DELAY_MS, PASTE_WAIT_MS, pasteCatcher, type ClipboardRFB, type ClipboardState, type LocalClipboard } from "./clipboard";

class FakeRFB extends EventTarget implements ClipboardRFB {
  pasted: string[] = [];
  keys: [number, string | null, boolean | undefined][] = [];
  log: string[] = [];
  clipboardPasteFrom(text: string) {
    this.pasted.push(text);
    this.log.push(`paste:${text}`);
  }
  sendKey(keysym: number, code: string | null, down?: boolean) {
    this.keys.push([keysym, code, down]);
    this.log.push(`key:${keysym.toString(16)}`);
  }
  copy(text: string) {
    this.dispatchEvent(new CustomEvent("clipboard", { detail: { text } }));
  }
}

const flush = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve();
};
const keydown = (init: KeyboardEventInit) => new KeyboardEvent("keydown", { code: "KeyV", key: "v", ...init });

function setup(local: LocalClipboard, opts: { control?: boolean; catchPaste?: () => Promise<string | null> } = {}) {
  const rfb = new FakeRFB();
  const states: ClipboardState[] = [];
  let control = opts.control ?? true;
  const waits: number[] = [];
  const sync = clipboardSync({
    rfb,
    local,
    inControl: () => control,
    onState: (s) => states.push(s),
    catchPaste: opts.catchPaste,
    wait: async (ms) => void waits.push(ms),
  });
  return { rfb, sync, states, waits, last: () => states.at(-1)!, setControl: (on: boolean) => (control = on) };
}

describe("isPasteKey", () => {
  it("is Ctrl+V or Cmd+V, with Shift too, never with Alt or bare", () => {
    expect(isPasteKey({ code: "KeyV", key: "v", ctrlKey: true, metaKey: false, altKey: false })).toBe(true);
    expect(isPasteKey({ code: "KeyV", key: "v", ctrlKey: false, metaKey: true, altKey: false })).toBe(true);
    expect(isPasteKey({ code: "KeyV", key: "V", ctrlKey: true, metaKey: false, altKey: false })).toBe(true);
    // a layout where V sits elsewhere still says key "v"
    expect(isPasteKey({ code: "Period", key: "v", ctrlKey: true, metaKey: false, altKey: false })).toBe(true);
    expect(isPasteKey({ code: "KeyV", key: "v", ctrlKey: false, metaKey: false, altKey: false })).toBe(false);
    expect(isPasteKey({ code: "KeyV", key: "v", ctrlKey: true, metaKey: false, altKey: true })).toBe(false);
    expect(isPasteKey({ code: "KeyC", key: "c", ctrlKey: true, metaKey: false, altKey: false })).toBe(false);
  });
});

describe("remote → this clipboard", () => {
  it("writes what the remote copies, UTF-8 included, and says it is here", async () => {
    const write = vi.fn(async () => {});
    const { rfb, last } = setup({ write });
    rfb.copy("héllo 中文 🙂");
    expect(last()).toMatchObject({ remote: "héllo 中文 🙂", copied: false });
    await flush();
    expect(write).toHaveBeenCalledWith("héllo 中文 🙂");
    expect(last()).toMatchObject({ remote: "héllo 中文 🙂", copied: true });
  });

  it("writes a refused text on the next gesture on the screen, once, and not after GESTURE_RETRY_MS", async () => {
    let allowed = false;
    const write = vi.fn(async () => {
      if (!allowed) throw new DOMException("no gesture", "NotAllowedError");
    });
    let t = 1000;
    const rfb = new FakeRFB();
    const states: ClipboardState[] = [];
    const sync = clipboardSync({ rfb, local: { write }, inControl: () => true, onState: (s) => states.push(s), now: () => t });
    rfb.copy("late write");
    await flush();
    expect(states.at(-1)?.copied).toBe(false);
    allowed = true; // a click: the browser lets the page write now
    sync.gesture();
    await flush();
    expect(write).toHaveBeenLastCalledWith("late write");
    expect(states.at(-1)?.copied).toBe(true);
    sync.gesture();
    expect(write).toHaveBeenCalledTimes(2); // once only

    allowed = false;
    rfb.copy("too old");
    await flush();
    t += GESTURE_RETRY_MS + 1;
    allowed = true;
    sync.gesture();
    await flush();
    expect(write).toHaveBeenCalledTimes(3); // the refused try only: something may have been copied here since
    expect(states.at(-1)?.copied).toBe(false);
  });

  it("a browser with no Async Clipboard keeps the text, not copied", async () => {
    const { rfb, sync, last } = setup({});
    rfb.copy("x");
    await flush();
    sync.gesture();
    await flush();
    expect(last()).toMatchObject({ remote: "x", copied: false });
  });

  it("stops listening when stopped", async () => {
    const { rfb, sync, states } = setup({ write: async () => {} });
    sync.stop();
    rfb.copy("late");
    await flush();
    expect(states).toEqual([]);
  });
});

describe("this clipboard → remote", () => {
  it("Ctrl+V reads this clipboard, sends it, waits, then presses V on the remote", async () => {
    const { rfb, sync, waits } = setup({ read: async () => "from here" });
    expect(sync.key(keydown({ ctrlKey: true }))).toBe("taken");
    await flush();
    expect(rfb.log).toEqual(["paste:from here", "key:76"]);
    expect(rfb.keys).toEqual([[0x76, "KeyV", undefined]]);
    expect(waits).toEqual([PASTE_DELAY_MS]);
  });

  it("Ctrl+Shift+V presses Shift's V, and text the remote already holds is not sent again", async () => {
    const { rfb, sync, waits } = setup({ read: async () => "same", write: async () => {} });
    rfb.copy("same");
    expect(sync.key(keydown({ ctrlKey: true, shiftKey: true, key: "V" }))).toBe("taken");
    await flush();
    expect(rfb.pasted).toEqual([]);
    expect(rfb.keys).toEqual([[0x56, "KeyV", undefined]]);
    expect(waits).toEqual([]);
  });

  it("sends local text again after the remote copied something else", async () => {
    let local = "A";
    const { rfb, sync } = setup({ read: async () => local, write: async () => {} });
    sync.key(keydown({ ctrlKey: true }));
    await flush();
    rfb.copy("B");
    local = "A";
    sync.key(keydown({ ctrlKey: true }));
    await flush();
    expect(rfb.pasted).toEqual(["A", "A"]);
  });

  it("a refused read still presses V (the remote pastes its own clipboard)", async () => {
    const { rfb, sync } = setup({
      read: async () => {
        throw new DOMException("denied", "NotAllowedError");
      },
    });
    expect(sync.key(keydown({ metaKey: true }))).toBe("taken");
    await flush();
    expect(rfb.pasted).toEqual([]);
    expect(rfb.keys).toEqual([[0x76, "KeyV", undefined]]);
  });

  it("leaves the key alone view only, for other keys, and where nothing can be read", () => {
    const viewOnly = setup({ read: async () => "x" }, { control: false });
    expect(viewOnly.sync.key(keydown({ ctrlKey: true }))).toBe(false);
    const other = setup({ read: async () => "x" });
    expect(other.sync.key(keydown({ ctrlKey: true, code: "KeyC", key: "c" }))).toBe(false);
    expect(other.sync.key(new KeyboardEvent("keyup", { code: "KeyV", key: "v", ctrlKey: true }))).toBe(false);
    const none = setup({});
    expect(none.sync.key(keydown({ ctrlKey: true }))).toBe(false);
  });

});

describe("the browser's own paste", () => {
  it("takes the text the native paste carries, with no read and no prompt, and leaves the key's default to the browser", async () => {
    const read = vi.fn(async () => "never asked");
    const { rfb, sync } = setup({ read }, { catchPaste: async () => "pasted natively" });
    expect(sync.key(keydown({ ctrlKey: true }))).toBe("native");
    await flush();
    expect(read).not.toHaveBeenCalled();
    expect(rfb.log).toEqual(["paste:pasted natively", "key:76"]);
  });

  it("falls back to the Async Clipboard read when no paste came", async () => {
    const { rfb, sync } = setup({ read: async () => "read instead" }, { catchPaste: async () => null });
    expect(sync.key(keydown({ ctrlKey: true }))).toBe("native");
    await flush();
    expect(rfb.pasted).toEqual(["read instead"]);
  });
});

describe("pasteCatcher", () => {
  it("focuses a hidden box at once, resolves with the pasted text, removes it and gives focus back", async () => {
    const refocus = vi.fn();
    const caught = pasteCatcher(document, refocus)();
    const box = document.activeElement as HTMLTextAreaElement;
    expect(box.tagName).toBe("TEXTAREA");
    const paste = new Event("paste", { cancelable: true }) as Event & { clipboardData: { getData: (t: string) => string } };
    paste.clipboardData = { getData: (t) => (t === "text/plain" ? "native text" : "") };
    box.dispatchEvent(paste);
    expect(await caught).toBe("native text");
    expect(paste.defaultPrevented).toBe(true);
    expect(box.isConnected).toBe(false);
    expect(refocus).toHaveBeenCalledOnce();
  });

  it("resolves null when no paste comes in time", async () => {
    vi.useFakeTimers();
    try {
      const refocus = vi.fn();
      const caught = pasteCatcher(document, refocus)();
      vi.advanceTimersByTime(PASTE_WAIT_MS);
      expect(await caught).toBeNull();
      expect(refocus).toHaveBeenCalledOnce();
      expect(document.querySelector("textarea")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("pull on coming back", () => {
  it("sends changed text only where reading needs no prompt", async () => {
    const read = vi.fn(async () => "copied elsewhere");
    const granted = setup({ read, readAllowed: async () => true });
    await granted.sync.pull();
    expect(granted.rfb.pasted).toEqual(["copied elsewhere"]);
    await granted.sync.pull();
    expect(granted.rfb.pasted).toEqual(["copied elsewhere"]); // unchanged: not sent twice

    const read2 = vi.fn(async () => "x");
    const prompt = setup({ read: read2, readAllowed: async () => false });
    await prompt.sync.pull();
    expect(read2).not.toHaveBeenCalled(); // never a permission prompt or paste popup by itself
    expect(prompt.rfb.pasted).toEqual([]);
  });

  it("does nothing view only, and never echoes the remote's own text back", async () => {
    const viewOnly = setup({ read: async () => "x", readAllowed: async () => true }, { control: false });
    await viewOnly.sync.pull();
    expect(viewOnly.rfb.pasted).toEqual([]);

    const echo = setup({ read: async () => "remote text", readAllowed: async () => true, write: async () => {} });
    echo.rfb.copy("remote text");
    await flush();
    await echo.sync.pull();
    expect(echo.rfb.pasted).toEqual([]);
  });
});
