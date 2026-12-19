// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("../../lib/use-fs-live", () => ({ useFsLive: () => {} }));
import { setToken } from "../../lib/api";
import { getState } from "../../lib/store";
import { t } from "../../i18n";
import { FilesPanel, WORKBENCH_TREE_KEY } from "./FilesPanel";
import { FileViewerPanel } from "./FileViewer";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
HTMLElement.prototype.scrollTo ??= () => {};
HTMLElement.prototype.scrollIntoView ??= () => {};
globalThis.CSS ??= { escape: (s: string) => s } as unknown as typeof CSS;
if (!globalThis.PointerEvent) {
  (globalThis as { PointerEvent?: typeof MouseEvent }).PointerEvent = MouseEvent;
}

let narrowViewport = false;
window.matchMedia = ((media: string) => ({
  get matches() {
    return narrowViewport && media.includes("max-width");
  },
  media,
  addEventListener() {},
  removeEventListener() {},
})) as unknown as typeof window.matchMedia;

const LISTINGS: Record<string, unknown[]> = {
  "/work/app": [
    { name: "src", dir: true, size: 0 },
    { name: "README.md", dir: false, size: 12 },
  ],
  "/work/app/src": [
    { name: "views", dir: true, size: 0 },
    { name: "index.ts", dir: false, size: 24 },
  ],
  "/work/app/src/views": [
    { name: "Alpha.tsx", dir: false, size: 42 },
    { name: "Beta.tsx", dir: false, size: 38 },
  ],
};

const FILES: Record<string, { name: string; text: string; mime?: string }> = {
  "/work/app/src/views/Alpha.tsx": { name: "Alpha.tsx", text: "export const alpha = 1;\n" },
  "/work/app/src/views/Beta.tsx": { name: "Beta.tsx", text: "export const beta = true;\n" },
  "/work/app/src/index.ts": { name: "index.ts", text: "export * from './views/Alpha';\n" },
  "/work/app/README.md": { name: "README.md", text: "# App Guide\n", mime: "text/markdown" },
};

let host: HTMLDivElement;
let root: Root;
const original = { features: getState().features, machines: getState().machines };

const flush = async () => {
  for (let i = 0; i < 16; i++) await act(async () => { await Promise.resolve(); });
};

const button = (label: string) =>
  [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === label || b.getAttribute("aria-label") === label);

const trigger = () => host.querySelector<HTMLButtonElement>('[data-testid="file-header-tree-trigger"]');
const popover = () => host.querySelector<HTMLElement>('[data-testid="file-header-tree-popover"]');
const splitTree = () => host.querySelector<HTMLElement>('[data-testid="file-workbench-tree"]');

beforeEach(() => {
  localStorage.clear();
  setToken("synthetic-A");
  narrowViewport = false;
  Object.assign(getState(), {
    features: ["file_edit", "file_write", "file_info"],
    machines: [{ id: "m1", name: "Work computer", online: true, home: "/work", os: "linux" }],
  });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const u = new URL(String(input), "http://local.invalid");
    if (u.pathname.endsWith("/git/status")) return Response.json({ is_repo: false, files: [], commits: [] });
    if (u.pathname.endsWith("/fs/find")) {
      return Response.json({ cwd: u.searchParams.get("cwd"), files: ["src/views/Alpha.tsx", "src/views/Beta.tsx", "src/index.ts", "README.md"], truncated: false });
    }
    if (u.pathname.endsWith("/fs")) {
      const path = u.searchParams.get("path")!;
      return Response.json({ path, entries: LISTINGS[path] ?? [], truncated: false });
    }
    if (u.pathname.endsWith("/file")) {
      const path = u.searchParams.get("path")!;
      const f = FILES[path];
      if (!f) return new Response("not found", { status: 404 });
      return Response.json({ path, name: f.name, size: f.text.length, mime: f.mime ?? "text/plain", text: f.text, next: 0, revision: "r1", truncated: false, is_dir: false });
    }
    return Response.json({});
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  Object.assign(getState(), original);
  setToken("");
  vi.unstubAllGlobals();
});

describe("FileView header file-tree popover (#26130)", () => {
  it("opens from the header title trigger, auto-reveals the active file, switches files and auto-closes without altering WORKBENCH_TREE_KEY", async () => {
    await act(async () =>
      root.render(<FileViewerPanel mid="m1" sid="s1" path="/work/app/src/views/Alpha.tsx" cwd="/work/app" onClose={() => {}} />),
    );
    await flush();

    // Collapse the left split tree first to read full width.
    await act(async () => button(t("files-tree.hideTree"))!.click());
    await flush();
    expect(splitTree()).toBeNull();
    expect(localStorage.getItem(WORKBENCH_TREE_KEY)).toBe("0");

    const btn = trigger()!;
    expect(btn).toBeTruthy();
    expect(btn.type).toBe("button");
    expect(btn.closest("[data-header-title]")).toBeTruthy();
    expect(btn.getAttribute("aria-haspopup")).toBe("dialog");
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    expect(btn.getAttribute("aria-label")).toContain("Alpha.tsx");

    // Click header title to open anchored popover.
    await act(async () => btn.click());
    await flush();

    const pop = popover()!;
    expect(pop).toBeTruthy();
    expect(pop.getAttribute("role")).toBe("dialog");
    expect(btn.getAttribute("aria-expanded")).toBe("true");
    expect(btn.getAttribute("aria-controls")).toBe(pop.id);

    // Active file auto-revealed and highlighted inside the popover tree.
    const activeRow = pop.querySelector<HTMLElement>('[role="treeitem"][aria-selected="true"]');
    expect(activeRow?.textContent).toContain("Alpha.tsx");

    // Clicking another file switches in place and auto-closes the popover while keeping split tree collapsed and WORKBENCH_TREE_KEY intact.
    const betaButton = pop.querySelector<HTMLButtonElement>('button[title="/work/app/src/views/Beta.tsx"]')!;
    expect(betaButton).toBeTruthy();
    await act(async () => betaButton.click());
    await flush();

    expect(popover()).toBeNull();
    expect(splitTree()).toBeNull();
    expect(localStorage.getItem(WORKBENCH_TREE_KEY)).toBe("0");
    expect(host.textContent).toContain("export const beta = true;");
    expect(trigger()?.getAttribute("aria-expanded")).toBe("false");
    expect(trigger()?.getAttribute("aria-label")).toContain("Beta.tsx");
  });

  it("supports live filename search inside the header popover and auto-closes on selecting a search result", async () => {
    await act(async () =>
      root.render(<FileViewerPanel mid="m1" sid="s1" path="/work/app/src/views/Alpha.tsx" cwd="/work/app" onClose={() => {}} />),
    );
    await flush();
    await act(async () => button(t("files-tree.hideTree"))!.click());
    await flush();

    await act(async () => trigger()!.click());
    await flush();

    const pop = popover()!;
    const input = pop.querySelector<HTMLInputElement>("input")!;
    expect(input).toBeTruthy();
    await act(async () => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      set.call(input, "readme");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();

    const found = pop.querySelector('[data-testid="files-find"]')!;
    expect(found).toBeTruthy();
    const hit = found.querySelector<HTMLButtonElement>('button[title="README.md"]')!;
    expect(hit).toBeTruthy();

    await act(async () => hit.click());
    await flush();

    expect(popover()).toBeNull();
    expect(host.textContent).toContain("App Guide");
  });

  it("dismisses on outside pointerdown, re-clicking trigger, and Escape without closing an enclosing panel or open row menu", async () => {
    const outerPanelEsc = vi.fn();
    await act(async () =>
      root.render(
        <div
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            if ([...document.querySelectorAll("[role=menu],[role=dialog],[role=alertdialog]")].some((el) => !el.closest("[data-closing],[inert]"))) return;
            outerPanelEsc();
          }}
        >
          <FileViewerPanel mid="m1" sid="s1" path="/work/app/src/views/Alpha.tsx" cwd="/work/app" onClose={() => {}} />
        </div>,
      ),
    );
    await flush();
    await act(async () => button(t("files-tree.hideTree"))!.click());
    await flush();

    // Open and re-click trigger to close (pointerdown on trigger must not cause open-close bounce).
    await act(async () => trigger()!.click());
    await flush();
    expect(popover()).toBeTruthy();
    await act(async () => {
      trigger()!.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
      trigger()!.click();
    });
    await flush();
    expect(popover()).toBeNull();

    // Open and dismiss via outside pointerdown on the code viewer.
    await act(async () => trigger()!.click());
    await flush();
    expect(popover()).toBeTruthy();
    const code = host.querySelector<HTMLElement>('[data-testid="file-code"]')!;
    await act(async () => code.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
    await flush();
    expect(popover()).toBeNull();

    // Open, type in search field: first Escape clears query, second Escape closes popover without triggering outer panel Escape.
    await act(async () => trigger()!.click());
    await flush();
    const input = popover()!.querySelector<HTMLInputElement>("input")!;
    input.focus();
    await act(async () => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      set.call(input, "beta");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    await act(async () => input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(popover()).toBeTruthy();
    expect(input.value).toBe("");
    expect(outerPanelEsc).not.toHaveBeenCalled();

    // Open a row context menu inside popover: Escape closes only the menu, popover stays open.
    const betaRow = popover()!.querySelector<HTMLButtonElement>('button[title="/work/app/src/views/Beta.tsx"]')!;
    await act(async () => betaRow.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 120 })));
    await flush();
    expect(document.querySelector('[role="menu"]')).toBeTruthy();

    await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(popover()).toBeTruthy();

    // Next Escape closes the popover and restores focus to the trigger without closing enclosing panel.
    input.focus();
    await act(async () => input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(popover()).toBeNull();
    expect(outerPanelEsc).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(trigger());
  });

  it("stays mutually exclusive with the left split sidebar and supports pinning to the left split pane", async () => {
    await act(async () =>
      root.render(<FileViewerPanel mid="m1" sid="s1" path="/work/app/src/views/Alpha.tsx" cwd="/work/app" onClose={() => {}} />),
    );
    await flush();

    // Initially split tree is open on wide viewport.
    expect(splitTree()).toBeTruthy();
    expect(popover()).toBeNull();

    // Opening header trigger while split tree is open temporarily yields to a single popover tree without clobbering WORKBENCH_TREE_KEY.
    await act(async () => trigger()!.click());
    await flush();
    expect(splitTree()).toBeNull();
    expect(popover()).toBeTruthy();
    expect(host.querySelectorAll('[role="tree"]').length).toBe(1);
    expect(localStorage.getItem(WORKBENCH_TREE_KEY)).toBeNull();

    // Closing popover restores the open split tree.
    await act(async () => trigger()!.click());
    await flush();
    expect(popover()).toBeNull();
    expect(splitTree()).toBeTruthy();

    // Now explicitly collapse split tree, open popover -> Pin to left sidebar button is shown and docks it back.
    await act(async () => button(t("files-tree.hideTree"))!.click());
    await flush();
    expect(localStorage.getItem(WORKBENCH_TREE_KEY)).toBe("0");

    await act(async () => trigger()!.click());
    await flush();
    const pinBtn = button(t("files-tree.pinToSide"));
    expect(pinBtn).toBeTruthy();
    await act(async () => pinBtn!.click());
    await flush();
    expect(popover()).toBeNull();
    expect(splitTree()).toBeTruthy();
    expect(localStorage.getItem(WORKBENCH_TREE_KEY)).toBe("1");

    // Collapse split tree, open popover, then click the left sidebar toggle -> closes popover and opens split tree.
    await act(async () => button(t("files-tree.hideTree"))!.click());
    await flush();
    await act(async () => trigger()!.click());
    await flush();
    expect(popover()).toBeTruthy();

    await act(async () => button(t("files-tree.showTree"))!.click());
    await flush();
    expect(popover()).toBeNull();
    expect(splitTree()).toBeTruthy();
  });

  it("omits the pin-to-side button on narrow viewports while still allowing file switching from the header popover", async () => {
    narrowViewport = true;
    await act(async () =>
      root.render(<FileViewerPanel mid="m1" sid="s1" path="/work/app/src/views/Alpha.tsx" cwd="/work/app" onClose={() => {}} />),
    );
    await flush();

    expect(splitTree()).toBeNull();
    await act(async () => trigger()!.click());
    await flush();

    expect(popover()).toBeTruthy();
    expect(button(t("files-tree.pinToSide"))).toBeUndefined();

    const readmeBtn = popover()!.querySelector<HTMLButtonElement>('button[title="/work/app/README.md"]')!;
    await act(async () => readmeBtn.click());
    await flush();
    expect(popover()).toBeNull();
    expect(host.textContent).toContain("App Guide");
  });

  it("works in BackHeader mode when opened from FilesPanel and omits the trigger in readOnly mode", async () => {
    await act(async () => root.render(<FilesPanel mid="m1" sid="s1" cwd="/work/app" onClose={() => {}} />));
    await flush();

    const readme = host.querySelector<HTMLButtonElement>('button[title="/work/app/README.md"]')!;
    await act(async () => readme.click());
    await flush();

    // BackHeader is shown; collapse split tree and open header popover.
    await act(async () => button(t("files-tree.hideTree"))!.click());
    await flush();
    expect(trigger()).toBeTruthy();
    expect(trigger()!.closest("[data-header-title]")).toBeTruthy();
    await act(async () => trigger()!.click());
    await flush();
    expect(popover()).toBeTruthy();

    // Read-only mode omits the header trigger completely.
    await act(async () =>
      root.render(<FileViewerPanel mid="m1" sid="s1" path="/work/app/src/views/Alpha.tsx" cwd="/work/app" readOnly onClose={() => {}} />),
    );
    await flush();
    expect(trigger()).toBeNull();
    expect(popover()).toBeNull();
  });
});
