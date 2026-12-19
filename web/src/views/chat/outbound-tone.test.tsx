// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

interface RecordedCall {
  path: string;
  method?: string;
  json?: Record<string, unknown>;
  headers?: Record<string, string>;
  signal?: AbortSignal;
}

const apiMock = vi.hoisted(() => {
  const calls: RecordedCall[] = [];
  let handler: ((path: string, init?: { method?: string; json?: Record<string, unknown>; headers?: Record<string, string>; signal?: AbortSignal }) => Promise<unknown>) | null = null;
  const fn = vi.fn(async (path: string, init?: { method?: string; json?: Record<string, unknown>; headers?: Record<string, string>; signal?: AbortSignal }) => {
    calls.push({ path, method: init?.method, json: init?.json, headers: init?.headers, signal: init?.signal });
    if (handler) return handler(path, init);
    return { text: "adapted" };
  });
  return {
    calls,
    fn,
    setHandler(next: typeof handler) {
      handler = next;
    },
  };
});

vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: apiMock.fn,
}));

import { t } from "../../i18n";
import { ApiError } from "../../lib/api";
import type { SenderOption } from "../../lib/types";
import {
  OutboundSenderPicker,
  useOutboundSenderSelection,
  useOutboundToneAdapt,
} from "./outbound-sender";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const botOption: SenderOption = {
  key: "larkcli:bot",
  label: "Bot",
  detail: "Group: Example Team",
  connector: "larkcli",
  identity: "bot",
  chat_scope: "group",
};

const userOption: SenderOption = {
  key: "ext_personal:user",
  label: "Personal (Example User)",
  detail: "Group: Example Team",
  connector: "ext_personal",
  identity: "user",
  chat_scope: "group",
};

const userOption2: SenderOption = {
  key: "larkcli:user",
  label: "Me (lark-cli)",
  detail: "Group: Example Team",
  connector: "larkcli",
  identity: "user",
  chat_scope: "group",
};

const disabledUserOption: SenderOption = {
  ...userOption,
  disabled: true,
  unavailable_reason: "Personal sender is signed out.",
};

let host: HTMLDivElement;
let root: Root;
let latestText = "";

function Harness({
  scopeKey = "scope-1",
  options = [botOption, userOption],
  defaultSender = botOption.key,
  initialText = "Example Owner will follow up at 14:30.",
  enabled = true,
  disabled = false,
  variant = "cards",
}: {
  scopeKey?: string;
  options?: readonly SenderOption[];
  defaultSender?: string;
  initialText?: string;
  enabled?: boolean;
  disabled?: boolean;
  variant?: "cards" | "chip";
}) {
  const [text, setText] = useState(initialText);
  latestText = text;
  const selection = useOutboundSenderSelection({ scopeKey, options, defaultSender });
  const tone = useOutboundToneAdapt(selection, {
    scopeKey,
    enabled,
    text,
    onApplyText: setText,
    disabled,
  });
  return (
    <div>
      <textarea
        data-testid="draft-box"
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
      <OutboundSenderPicker selection={selection} variant={variant} tone={tone} />
    </div>
  );
}

beforeEach(() => {
  apiMock.calls.length = 0;
  apiMock.setHandler(null);
  apiMock.fn.mockClear();
  latestText = "";
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const flush = async () => {
  for (let i = 0; i < 4; i++) await act(async () => { await Promise.resolve(); });
};

const radioByKey = (key: string) => host.querySelector<HTMLButtonElement>(`[role="radio"][data-sender-key="${key}"]`)!;
const banner = () => host.querySelector<HTMLElement>("[data-outbound-tone-banner]");
const convertBtn = () => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-convert"]');
const restoreBtn = () => host.querySelector<HTMLButtonElement>('[data-testid="outbound-tone-restore"]');
const errorEl = () => host.querySelector<HTMLElement>("[data-outbound-tone-error]");
const textarea = () => host.querySelector<HTMLTextAreaElement>('[data-testid="draft-box"]')!;

const setTextarea = (value: string) => act(() => {
  const el = textarea();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
});

describe("Cross-identity outbound tone adaptation banner", () => {
  it("renders zero extra UI and makes zero API calls when identity matches or text is blank or target is disabled", () => {
    act(() => root.render(<Harness />));
    expect(banner()).toBeNull();
    expect(apiMock.calls).toHaveLength(0);

    // Same-identity switch (user -> user2) renders zero banner.
    act(() => root.render(<Harness options={[userOption, userOption2]} defaultSender={userOption.key} />));
    act(() => radioByKey(userOption2.key).click());
    expect(banner()).toBeNull();
    expect(apiMock.calls).toHaveLength(0);

    // Blank draft text renders zero banner even across bot -> user.
    act(() => root.render(<Harness key="scope-blank" scopeKey="scope-blank" initialText="   " />));
    act(() => radioByKey(userOption.key).click());
    expect(banner()).toBeNull();
    expect(apiMock.calls).toHaveLength(0);

    // Disabled target sender renders zero banner.
    act(() => root.render(<Harness key="scope-disabled" scopeKey="scope-disabled" options={[botOption, disabledUserOption]} defaultSender={botOption.key} />));
    act(() => radioByKey(disabledUserOption.key).click());
    expect(banner()).toBeNull();
    expect(apiMock.calls).toHaveLength(0);
  });

  it("shows bot->user and user->bot prompts, converts on click, prevents double-click, and restores prior manual edits", async () => {
    let resolveReq!: (value: { text: string }) => void;
    apiMock.setHandler(() => new Promise<{ text: string }>((resolve) => {
      resolveReq = resolve;
    }));

    act(() => root.render(<Harness initialText="Example Owner will follow up at 14:30." />));
    // Owner edits draft manually BEFORE switching sender & converting.
    setTextarea("Example Owner will follow up at 14:30 with PR #42.");
    act(() => radioByKey(userOption.key).click());

    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("prompt");
    expect(banner()?.textContent).toContain(t("chat-interactions.outbound_tone_drafted_bot"));
    expect(convertBtn()?.textContent).toBe(t("chat-interactions.outbound_tone_to_user"));
    expect(apiMock.calls).toHaveLength(0);

    // Click Convert twice quickly — second click must be ignored while in flight.
    act(() => convertBtn()!.click());
    act(() => convertBtn()?.click());
    expect(apiMock.calls).toHaveLength(1);
    expect(apiMock.calls[0].path).toBe("/assistant/outbound/adapt-tone");
    expect(apiMock.calls[0].method).toBe("POST");
    expect(apiMock.calls[0].json).toMatchObject({
      text: "Example Owner will follow up at 14:30 with PR #42.",
      from_identity: "bot",
      to_identity: "user",
    });
    expect(convertBtn()?.disabled).toBe(true);

    // Resolve conversion -> writes adapted text and offers Restore original.
    await act(async () => {
      resolveReq({ text: "I will follow up at 14:30 with PR #42." });
    });
    await flush();
    expect(latestText).toBe("I will follow up at 14:30 with PR #42.");
    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("converted");
    expect(restoreBtn()?.textContent).toBe(t("chat-interactions.outbound_tone_restore"));

    // Restore original brings back the exact manual edit made prior to Convert.
    act(() => restoreBtn()!.click());
    expect(latestText).toBe("Example Owner will follow up at 14:30 with PR #42.");
    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("prompt");

    // Switching back to bot clears the prompt (zero extra UI).
    act(() => radioByKey(botOption.key).click());
    expect(banner()).toBeNull();
  });

  it("supports user -> bot direction copy and keeps restore available if user switches back after converting", async () => {
    apiMock.setHandler(async () => ({ text: "Example Owner has reviewed this." }));
    act(() => root.render(<Harness defaultSender={userOption.key} initialText="I have reviewed this." />));
    act(() => radioByKey(botOption.key).click());

    expect(banner()?.textContent).toContain(t("chat-interactions.outbound_tone_drafted_user"));
    expect(convertBtn()?.textContent).toBe(t("chat-interactions.outbound_tone_to_bot"));

    act(() => convertBtn()!.click());
    await flush();
    expect(latestText).toBe("Example Owner has reviewed this.");
    expect(apiMock.calls[0].json).toMatchObject({ from_identity: "user", to_identity: "bot" });
    expect(restoreBtn()).not.toBeNull();

    // Switching back to user keeps Restore original so the user can revert to their original first-person text.
    act(() => radioByKey(userOption.key).click());
    expect(restoreBtn()).not.toBeNull();
    act(() => restoreBtn()!.click());
    expect(latestText).toBe("I have reviewed this.");
    expect(banner()).toBeNull();
  });

  it("shows a retryable inline error without overwriting existing text on failure", async () => {
    let attempt = 0;
    apiMock.setHandler(async () => {
      attempt += 1;
      if (attempt === 1) {
        throw new ApiError(422, "Could not safely adjust tone.", { code: "tone_adapt_invariant_failed" });
      }
      return { text: "I will check at 15:00." };
    });

    act(() => root.render(<Harness initialText="Example Owner will check at 15:00." />));
    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    await flush();

    expect(latestText).toBe("Example Owner will check at 15:00.");
    expect(errorEl()?.textContent).toContain("Could not safely adjust tone.");
    expect(convertBtn()?.textContent).toBe(t("chat-interactions.outbound_tone_retry"));

    // Retry succeeds and clears error.
    act(() => convertBtn()!.click());
    await flush();
    expect(errorEl()).toBeNull();
    expect(latestText).toBe("I will check at 15:00.");
  });

  it("aborts in-flight conversion cleanly on sender switch and on unmount", async () => {
    let resolveFirst!: (value: { text: string }) => void;
    apiMock.setHandler(() => new Promise<{ text: string }>((resolve) => {
      resolveFirst = resolve;
    }));

    act(() => root.render(<Harness initialText="Example Owner will check." />));
    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    expect(apiMock.calls).toHaveLength(1);
    const firstSignal = apiMock.calls[0].signal!;
    expect(firstSignal.aborted).toBe(false);

    // Switch sender back while request is in flight -> aborts request and ignores late resolution.
    act(() => radioByKey(botOption.key).click());
    expect(firstSignal.aborted).toBe(true);
    await act(async () => {
      resolveFirst({ text: "Stale adapted text" });
    });
    await flush();
    expect(latestText).toBe("Example Owner will check.");
    expect(errorEl()).toBeNull();

    // Start another conversion, then unmount -> aborts signal cleanly.
    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    expect(apiMock.calls).toHaveLength(2);
    const secondSignal = apiMock.calls[1].signal!;
    expect(secondSignal.aborted).toBe(false);
    act(() => root.unmount());
    expect(secondSignal.aborted).toBe(true);
    root = createRoot(host);
  });

  it("blocks same-frame double click, aborts on manual text edit or external lock, and never overwrites user edits", async () => {
    let resolveReq!: (value: { text: string }) => void;
    apiMock.setHandler(() => new Promise<{ text: string }>((resolve) => {
      resolveReq = resolve;
    }));

    act(() => root.render(<Harness initialText="Example Owner will check at 14:30." />));
    act(() => radioByKey(userOption.key).click());

    // Two synchronous clicks in the same React commit frame must still fire only one POST.
    act(() => {
      const btn = convertBtn()!;
      btn.click();
      btn.click();
    });
    expect(apiMock.calls).toHaveLength(1);
    const firstSignal = apiMock.calls[0].signal!;
    expect(firstSignal.aborted).toBe(false);

    // User manually edits text while conversion is in flight -> immediately aborts and ignores late resolution.
    setTextarea("I already rewrote this myself.");
    expect(firstSignal.aborted).toBe(true);
    await act(async () => {
      resolveReq({ text: "Stale model rewrite" });
    });
    await flush();
    expect(latestText).toBe("I already rewrote this myself.");

    // Transitioning external disabled=true while in flight must also abort immediately.
    let resolveLocked!: (value: { text: string }) => void;
    apiMock.setHandler(() => new Promise<{ text: string }>((resolve) => {
      resolveLocked = resolve;
    }));
    act(() => convertBtn()!.click());
    expect(apiMock.calls).toHaveLength(2);
    const secondSignal = apiMock.calls[1].signal!;
    expect(secondSignal.aborted).toBe(false);

    act(() => root.render(<Harness initialText="Example Owner will check at 14:30." disabled />));
    expect(secondSignal.aborted).toBe(true);
    await act(async () => {
      resolveLocked({ text: "Should not overwrite after lock" });
    });
    await flush();
    expect(latestText).toBe("I already rewrote this myself.");
  });

  it("clears converted state permanently when user edits back to original text (no zombie restore)", async () => {
    apiMock.setHandler(async () => ({ text: "I will follow up at 14:30." }));

    act(() => root.render(<Harness initialText="Example Owner will follow up at 14:30." />));
    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    await flush();
    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("converted");
    expect(restoreBtn()).not.toBeNull();

    // User manually edits back to the exact original text -> clears converted state.
    setTextarea("Example Owner will follow up at 14:30.");
    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("prompt");
    expect(restoreBtn()).toBeNull();

    // Subsequent unrelated edit must NOT resurrect the stale Restore original banner.
    setTextarea("Example Owner will follow up at 16:00.");
    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("prompt");
    expect(restoreBtn()).toBeNull();
  });

  it("shows an inline unchanged status without Convert button when a neutral draft needs no edits", async () => {
    apiMock.setHandler(async () => ({ text: "OK, 14:30 works." }));

    act(() => root.render(<Harness initialText="OK, 14:30 works." />));
    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    await flush();

    expect(latestText).toBe("OK, 14:30 works.");
    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("unchanged");
    expect(banner()?.textContent).toContain(t("chat-interactions.outbound_tone_unchanged"));
    expect(convertBtn()).toBeNull();
    expect(restoreBtn()).toBeNull();

    // Editing the draft clears the unchanged notice and re-offers Convert.
    setTextarea("Example Owner says 14:30 works.");
    expect(banner()?.getAttribute("data-outbound-tone-banner")).toBe("prompt");
    expect(convertBtn()).not.toBeNull();
  });

  it("displays backend localized 503 tone_adapt_unavailable message instead of generic hub unavailable", async () => {
    apiMock.setHandler(async () => {
      throw new ApiError(503, "Voice adjustment is temporarily unavailable.", { code: "tone_adapt_unavailable" });
    });

    act(() => root.render(<Harness initialText="Example Owner will check." />));
    act(() => radioByKey(userOption.key).click());
    act(() => convertBtn()!.click());
    await flush();

    expect(errorEl()?.textContent).toBe("Voice adjustment is temporarily unavailable.");
  });

  it("renders OutboundToneBanner outside the popover in chip variant without duplicating inside the popover", () => {
    act(() => root.render(<Harness variant="chip" initialText="Example Owner will check." />));
    expect(banner()).toBeNull();

    // Open chip popover, pick user option (which closes popover), and assert tone banner is visible below the chip.
    const chipTrigger = host.querySelector<HTMLButtonElement>('[data-outbound-sender="chip"]')!;
    act(() => chipTrigger.click());
    act(() => document.querySelector<HTMLButtonElement>(`[role="radio"][data-sender-key="${userOption.key}"]`)!.click());
    expect(host.querySelectorAll("[data-outbound-tone-banner]")).toHaveLength(1);
    expect(convertBtn()).not.toBeNull();

    // Re-opening the popover must NOT render a duplicate tone banner inside document.body.
    act(() => chipTrigger.click());
    expect(document.querySelectorAll("[data-outbound-tone-banner]")).toHaveLength(1);
  });
});
