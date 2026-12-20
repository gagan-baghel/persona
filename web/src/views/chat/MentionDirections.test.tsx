// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { searchFields } from "../../lib/chat-search-match";
import { setComposerImages } from "../../lib/composer-images";
import { applyLeadersEvent, resetDirectionNames } from "../../lib/direction-names";
import { readInlineBody } from "../../lib/inline-message";
import { loadPages } from "../../lib/lazy-page";
import { applyCompleteSessions, reset } from "../../lib/store";
import { parseUserText } from "../../lib/turns";
import type { Session } from "../../lib/types";
import { Composer, type Outgoing } from "../shell/chat/Composer";
import type { MentionSource } from "../shell/chat/ComposerPanel";
import { changeComposerField, composerField, composerFieldText } from "./composer-test-field";

const row = (session_id: string, title: string, rest: Partial<Session> = {}): Session => ({
  machine_id: "example-hub", session_id, title, cwd: "", assistant: true, status: "idle", ...rest,
});
const MAIN = row("main", "Assistant");
const RELEASE = row("release-direction", "Release planning", {
  last_text: "The preview is ready.",
});
const REVIEW = row("review-direction", "Review planning");
const TRIP = row("trip", "Weekend trip");
const AGENT = row("agent", "Weather app", { assistant: false, agent: "claude" });
const ARCHIVED = row("archived", "Archived direction", { archived: true });
const RELEASE_NAME = "Release Review";
const REVIEW_NAME = "设计评审"; // i18n-ignore: fixture direction name received from the hub
const IMAGE = { mime: "image/png", data: btoa("example screenshot") };
const api = vi.fn(async (path: string) => {
  if (path === "/workspaces") return { workspaces: [] };
  throw new Error(`Unexpected request ${path}`);
});
vi.mock("../../lib/api", async (original) => ({
  ...(await original<typeof import("../../lib/api")>()),
  api: (path: string) => api(path),
}));
vi.mock("../../lib/image-scale", () => ({ fitPicture: async () => IMAGE }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let draftKey: string;
const defaultKey = `${MAIN.machine_id}/${MAIN.session_id}`;
const input = () => composerField(host);
const options = () => [...host.querySelectorAll<HTMLButtonElement>('[role="option"]:not([data-panel-action])')];
const headings = () => [...host.querySelectorAll("[data-picker-group]")].map((group) => group.textContent);
const choose = (key: string) =>
  act(async () => {
    input().dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
    await vi.dynamicImportSettled();
  });

beforeAll(() => loadPages());

beforeEach(async () => {
  await initI18n("en");
  api.mockClear();
  Element.prototype.scrollIntoView ??= () => {};
  localStorage.clear();
  reset();
  resetDirectionNames();
  applyCompleteSessions([AGENT, TRIP], [], {
    assistant: {
      machine_id: MAIN.machine_id,
      main: MAIN.session_id,
      leaders: [MAIN.session_id, RELEASE.session_id, REVIEW.session_id, ARCHIVED.session_id, "external-direction", "unlinked-direction"],
      conversations: [MAIN, RELEASE, REVIEW, TRIP, ARCHIVED],
    },
  });
  applyLeadersEvent([
    { id: RELEASE.session_id, name: RELEASE_NAME },
    { id: REVIEW.session_id, name: REVIEW_NAME },
    { id: "external-direction", name: "External Review", external: true, machine_id: AGENT.machine_id, session_id: AGENT.session_id },
    { id: "unlinked-direction", name: "Unlinked direction", external: true },
  ]);
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = () => "blob:example-image";
    static revokeObjectURL = () => {};
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  setComposerImages(draftKey, []);
  host.remove();
  reset();
  resetDirectionNames();
  vi.unstubAllGlobals();
});

function render(source: Partial<MentionSource> = {}, onSend?: (m: Outgoing) => Promise<boolean>) {
  draftKey = source.self ?? defaultKey;
  const mention: MentionSource = { self: draftKey, files: () => [], workspaces: true, directions: true, ...source };
  act(() => root.render(<Composer draftKey={draftKey} placeholder="" mention={mention} onSend={onSend} />));
}

async function type(text: string, append = false) {
  await act(async () => {
    changeComposerField(input(), text, { append });
    await vi.dynamicImportSettled();
  });
}

describe("Direction references in the composer", () => {
  it.each([
    ["en", "Directions"],
    ["zh-Hans", "方向"],
    ["ja", "方向"],
  ] as const)("groups directions with friendly names for an empty query in %s", async (lang, group) => {
    await initI18n(lang);
    render();
    await type("@");

    expect(headings()).toContain(group);
    expect(headings()).toContain(t("chat-composerpanel.sessions"));
    expect(options().map((option) => option.textContent)).toEqual([
      expect.stringContaining(RELEASE_NAME), expect.stringContaining(REVIEW_NAME),
      expect.stringContaining("External Review"), expect.stringContaining("Weather app"),
    ]);
    expect(host.querySelector('[title^="Weekend trip"]')).toBeNull();
  });

  it("matches friendly names in English and Chinese and the opaque conversation ID", async () => {
    render();

    for (const [query, label] of [["rElEaSe", RELEASE_NAME], ["设计", REVIEW_NAME], ["review-direction", REVIEW_NAME]]) {
      await type(`@${query}`);
      expect(options().map((option) => option.textContent)).toEqual([expect.stringContaining(label)]);
    }
    expect(api.mock.calls).toEqual([["/workspaces"]]);
  });

  it("shows other directions but omits the current direction", async () => {
    render({ self: `${RELEASE.machine_id}/${RELEASE.session_id}` });
    await type("@");
    expect(options().some((option) => option.textContent?.includes(REVIEW_NAME))).toBe(true);
    expect(options().some((option) => option.textContent?.includes(RELEASE_NAME))).toBe(false);
  });

  it.each([
    { label: "an Agent chat", source: { workspaces: false, directions: undefined, self: "example-hub/other-agent" } },
    { label: "another manager's chat", source: { directions: "other-assistant" } },
  ])("keeps direction rows out of $label", async ({ source }) => {
    render(source);
    await type("@");
    expect(headings()).not.toContain("Directions");
    expect(options().map((option) => option.textContent)).toEqual([expect.stringContaining("Weather app")]);
  });

  it("inserts a direction chip from the + panel", async () => {
    render();
    await act(async () => {
      host.querySelector<HTMLButtonElement>("[data-composer-plus]")!.click();
      await vi.dynamicImportSettled();
    });
    expect(headings()).toContain("Directions");
    const search = host.querySelector<HTMLInputElement>("[data-composer-panel-search]")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(search, RELEASE_NAME);
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(options().map((option) => option.textContent)).toEqual([expect.stringContaining(RELEASE_NAME)]);
    await act(async () => { options()[0].click(); await vi.dynamicImportSettled(); });

    expect(host.querySelector('[data-composer-panel="plus"]')).toBeNull();
    expect(input().querySelector("[data-inline-mention]")?.textContent).toBe(RELEASE_NAME);
  });

  it.each(["", "Please ask "])("sends the direction in the current draft with text and a pasted image after %j", async (prefix) => {
    const sendHere = vi.fn(async (_out: Outgoing) => true);
    render({}, sendHere);
    await type(`${prefix}@release`);
    await choose("Enter");
    expect(input().querySelector("[data-inline-mention]")?.textContent).toBe(RELEASE_NAME);
    expect(composerFieldText(host)).toBe(`${prefix}${RELEASE_NAME} `);

    await type("about this screenshot.", true);
    await act(async () => {
      const paste = new Event("paste", { bubbles: true, cancelable: true });
      Object.defineProperty(paste, "clipboardData", { value: { files: [new File(["screenshot"], "preview.png", { type: "image/png" })] } });
      input().dispatchEvent(paste);
      await vi.dynamicImportSettled();
    });
    expect(host.querySelector("[data-composer-attachments] img")).not.toBeNull();
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!.click());
    expect(sendHere).toHaveBeenCalledOnce();
    const sent = sendHere.mock.calls[0][0];
    expect(sent.images).toEqual([IMAGE]);
    expect(sent.text).toMatch(/^<persona-context kind="context" title="Release Review" url="persona:\/\/session\/example-hub\/release-direction"/);
    const parsed = parseUserText(sent.text);
    expect(parsed.text).toBe(`${prefix}${RELEASE_NAME} about this screenshot.`);
    expect(parsed.contexts).toEqual([{
      kind: "context", title: RELEASE_NAME, url: "persona://session/example-hub/release-direction",
      attrs: { direction_id: RELEASE.session_id, conversation_id: RELEASE.session_id, session_id: RELEASE.session_id, machine_id: RELEASE.machine_id },
      text: expect.stringContaining("The preview is ready."),
    }]);
    const restored = readInlineBody(parsed.text + parsed.inlineTrailer, parsed.contexts);
    expect(restored.document.filter((part) => typeof part !== "string")).toEqual([
      expect.objectContaining({ title: RELEASE_NAME, attrs: parsed.contexts[0].attrs }),
    ]);
    const fields = searchFields({ id: "user-message", seq: 1, role: "user", kind: "text", text: sent.text });
    expect(fields).toContainEqual(["text", parsed.text]);
    expect(fields).toContainEqual(["quoted", expect.stringContaining("The preview is ready.")]);
    expect(fields.flat().join("\n")).not.toContain("direction_id");
  });

  it("keeps a direction and its linked Agent as distinct references", async () => {
    const sendHere = vi.fn(async (_out: Outgoing) => true);
    render({}, sendHere);
    await type("@external");
    await choose("Enter");
    await type("and @weather", true);
    await choose("Enter");
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!.click());

    expect(sendHere).toHaveBeenCalledOnce();
    const parsed = parseUserText(sendHere.mock.calls[0][0].text);
    expect(parsed.text).toBe("External Review and Weather app");
    expect(parsed.contexts.map(({ title, attrs }) => [title, attrs?.direction_id])).toEqual([
      ["External Review", "external-direction"], ["Weather app", undefined],
    ]);
    expect(readInlineBody(parsed.text + parsed.inlineTrailer, parsed.contexts).used.size).toBe(2);
  });
});
