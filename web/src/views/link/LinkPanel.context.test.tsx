// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { getContexts, registerComposer, removeContext, withContexts } from "../../lib/links";
import { LinkPanel } from "./LinkPanel";
import { readDoc } from "./feishu-doc";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const URL = "https://example.feishu.cn/docx/Reading1?from=share";
const KEY = "test-machine/document-reader";
const paragraph = (id?: string) => ({ type: "paragraph", attrs: { id }, content: [{ type: "text", text: "Read this passage." }] });
const documentFixture = {
  title: "Reading notes", revision: 42,
  content: { type: "doc", content: [paragraph("block1"), paragraph("block2"), paragraph(), paragraph("invalid id")] },
};
let host: HTMLDivElement;
let root: ReturnType<typeof createRoot>;
let unregister: () => void;
let requests: { url: string; method?: string }[];
let response: unknown;

beforeEach(() => {
  requests = [];
  response = documentFixture;
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    requests.push({ url, method: init?.method });
    return Response.json(url.includes("/documents/read?") ? response : {});
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  unregister = registerComposer({ key: KEY, send: async () => true, focus() {} });
});

afterEach(() => {
  act(() => root.unmount());
  document.getSelection()?.removeAllRanges();
  unregister();
  for (const ref of getContexts(KEY)) removeContext(KEY, ref.id);
  host.remove();
  vi.unstubAllGlobals();
});

const contextButton = () => [...host.querySelectorAll<HTMLButtonElement>("[data-pickbar] button")].find((el) => el.textContent === t("link-linkpanel.as_context"));

async function select(from: number, to: number) {
  const blocks = host.querySelectorAll("[data-doc-body] p");
  const range = document.createRange();
  range.setStart(blocks[from].firstChild!, 0);
  range.setEnd(blocks[to].firstChild!, 9);
  Object.defineProperty(range, "getBoundingClientRect", { value: () => ({ top: 100, bottom: 120, left: 10, width: 80 }) });
  vi.useFakeTimers();
  try {
    await act(async () => {
      document.getSelection()!.removeAllRanges();
      document.getSelection()!.addRange(range);
      document.dispatchEvent(new Event("pointerup"));
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(contextButton()).toBeDefined();
  } finally {
    vi.useRealTimers();
  }
}

async function pick(from: number, to: number) {
  await select(from, to);
  await act(async () => contextButton()!.click());
}

describe("Feishu selection sent as private context", () => {
  it.each([[0, 0, "block1"], [0, 1, undefined], [1, 2, undefined], [2, 2, undefined], [3, 3, undefined]] as const)(
    "uses only a shared valid block for endpoints %s and %s",
    async (from, to, blockId) => {
      await act(async () => root.render(<LinkPanel url={URL} onClose={() => {}} />));
      await vi.waitFor(() => expect(host.querySelectorAll("[data-doc-body] p")).toHaveLength(4));
      await pick(from, to);
      const refs = getContexts(KEY);
      expect(refs).toHaveLength(1);
      expect(refs[0].attrs).toEqual({ document_id: "https://example.feishu.cn/docx/Reading1", revision: "42", ...(blockId ? { block_id: blockId } : {}) });
      const sent = withContexts(refs, "Review this.");
      expect(sent).toContain('revision="42"');
      if (blockId) expect(sent).toContain(`block_id="${blockId}"`);
      else expect(sent).not.toContain("block_id=");
      expect(requests.every(({ method }) => !method || method === "GET")).toBe(true);
    },
  );

  it("keeps identical excerpts from distinct blocks separate", async () => {
    await act(async () => root.render(<LinkPanel url={URL} onClose={() => {}} />));
    await vi.waitFor(() => expect(host.querySelectorAll("[data-doc-body] p")).toHaveLength(4));
    await pick(0, 0);
    await pick(1, 1);
    await pick(0, 0);
    expect(getContexts(KEY).map((ref) => ref.attrs?.block_id)).toEqual(["block1", "block2"]);
  });

  it("does not attach an old selection to a refreshed revision of the same document", async () => {
    await act(async () => root.render(<LinkPanel url={URL} onClose={() => {}} />));
    await vi.waitFor(() => expect(host.querySelectorAll("[data-doc-body] p")).toHaveLength(4));
    await select(0, 0);
    response = { ...documentFixture, revision: 43, content: { type: "doc", content: [paragraph("new-block")] } };
    const button = (label: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find((el) => el.getAttribute("aria-label") === label || el.textContent === label);
    await act(async () => button(t("link-linkpanel.more"))!.click());
    await act(async () => button(t("link-linkpanel.reload"))!.click());
    await vi.waitFor(() => expect(host.querySelector('[data-doc-body] [data-block="new-block"]')).not.toBeNull());
    expect(contextButton()).toBeUndefined();
    expect(getContexts(KEY)).toHaveLength(0);
    await pick(0, 0);
    expect(getContexts(KEY)[0].attrs).toMatchObject({ revision: "43", block_id: "new-block" });
  });

  it("fingerprints the returned snapshot if Feishu does not provide a revision", async () => {
    const { webcrypto } = await import("node:crypto");
    vi.stubGlobal("crypto", webcrypto);
    const read = (markdown: string) => readDoc(URL, undefined, async () => ({ markdown }));
    const revision = (content: Awaited<ReturnType<typeof read>>) => content.kind === "markdown" ? content.revision : undefined;
    const first = revision(await read("First passage."));
    expect(first).toMatch(/^sha256:[a-f0-9]{64}$/);
    expect(revision(await read("First passage."))).toBe(first);
    expect(revision(await read("Changed passage."))).not.toBe(first);
  });
});
