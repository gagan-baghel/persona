// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { ArtifactDTO } from "../../lib/artifacts";
import { ArtifactStateDialog } from "./ArtifactStateDialog";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json", ...headers },
    }),
  );
}

const SAMPLE_ARTIFACT: ArtifactDTO = {
  artifact_id: "art_data_1",
  title: "Habit Tracker",
  status: "active",
  expired: false,
  current_version: 2,
  revision: 4,
  network_level: "standard",
  allow_downloads: false,
  entry_path: "index.html",
  content_sha256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  total_bytes: 12000,
  file_count: 3,
  auto_update_enabled: false,
  can_toggle_auto_update: false,
  view_count: 10,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-08T10:00:00Z",
  state_bytes: 512,
  state_key_count: 3,
  owner_state_locked: false,
};

let host: HTMLDivElement;
let root: Root;

async function flush() {
  for (let i = 0; i < 10; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

beforeEach(() => {
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("ArtifactStateDialog", () => {
  it("renders quotas, switches mine/public scopes, filters by prefix, pages, inspects JSON, deletes a key, exports, clears, and toggles read-only lock", async () => {
    const calls: { method: string; path: string; search: string; headers?: HeadersInit; body?: unknown }[] = [];
    let mineItems = [
      { key: "habits/today", scope: "mine", rev: 3, bytes: 120, updated_at: "2026-12-08T12:00:00Z", updated_by: "owner_page" },
      { key: "prefs/theme", scope: "mine", rev: 1, bytes: 80, updated_at: "2026-12-07T10:00:00Z", updated_by: "assistant" },
    ];
    let publicItems = [
      { key: "public/status", scope: "public-read", rev: 2, bytes: 96, updated_at: "2026-12-08T11:00:00Z", updated_by: "owner_app" },
    ];
    let locked = false;
    let revision = 4;

    const createObjUrl = vi.fn(() => "blob:mock-export");
    const revokeObjUrl = vi.fn();
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: createObjUrl, revokeObjectURL: revokeObjUrl }));

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      calls.push({ method, path: url.pathname, search: url.search, headers: init?.headers, body });

      if (url.pathname === "/api/v1/artifacts/art_data_1/state" && method === "GET") {
        const sc = url.searchParams.get("scope") || "mine";
        const prefix = url.searchParams.get("prefix") || "";
        const cursor = url.searchParams.get("cursor") || "";
        const source = sc === "public-read" ? publicItems : mineItems;
        const matched = source.filter((it) => it.key.startsWith(prefix));
        const pageItems = sc === "mine" && !prefix
          ? (cursor ? matched.slice(1) : matched.slice(0, 1))
          : matched;
        const nextCursor = sc === "mine" && !prefix && !cursor && matched.length > 1 ? "cGFnZTI" : null;
        return jsonResponse({
          items: pageItems,
          next_cursor: nextCursor,
          usage: {
            mine_bytes: mineItems.reduce((sum, x) => sum + x.bytes, 0),
            mine_keys: mineItems.length,
            public_read_bytes: publicItems.reduce((sum, x) => sum + x.bytes, 0),
            public_read_keys: publicItems.length,
          },
          owner_bytes: 2048,
          limits: {
            max_value_bytes: 262_144,
            max_page_bytes: 10_485_760,
            max_page_keys: 5000,
            max_owner_bytes: 104_857_600,
          },
          locked,
        });
      }

      if (url.pathname === "/api/v1/artifacts/art_data_1/state/item" && method === "GET") {
        const key = url.searchParams.get("key");
        const sc = url.searchParams.get("scope");
        const found = (sc === "public-read" ? publicItems : mineItems).find((it) => it.key === key);
        return jsonResponse({
          item: { ...found, value: { streak: 14, done: true } },
        });
      }

      if (url.pathname === "/api/v1/artifacts/art_data_1/state/item" && method === "DELETE") {
        const key = url.searchParams.get("key");
        const sc = url.searchParams.get("scope");
        if (sc === "public-read") publicItems = publicItems.filter((it) => it.key !== key);
        else mineItems = mineItems.filter((it) => it.key !== key);
        return jsonResponse({ deleted: true });
      }

      if (url.pathname === "/api/v1/artifacts/art_data_1/state" && method === "DELETE") {
        const sc = url.searchParams.get("scope");
        if (sc === "mine") mineItems = [];
        else if (sc === "public-read") publicItems = [];
        else { mineItems = []; publicItems = []; }
        return jsonResponse({ deleted: 1 });
      }

      if (url.pathname === "/api/v1/artifacts/art_data_1/state/export" && method === "GET") {
        return jsonResponse(
          { format: "persona.artifact.state.v1", artifact_id: "art_data_1", scopes: {} },
          200,
          { "Content-Disposition": 'attachment; filename="page-data-art_data_1.json"' },
        );
      }

      if (url.pathname === "/api/v1/artifacts/art_data_1" && method === "PATCH") {
        locked = Boolean((body as { owner_state_locked?: boolean })?.owner_state_locked);
        revision += 1;
        return jsonResponse({
          artifact: { ...SAMPLE_ARTIFACT, revision, owner_state_locked: locked },
        });
      }

      return jsonResponse({});
    }));

    const onArtifactUpdated = vi.fn();
    const onUsageChanged = vi.fn();
    const onClose = vi.fn();

    act(() =>
      root.render(
        <ArtifactStateDialog
          artifact={SAMPLE_ARTIFACT}
          onClose={onClose}
          onArtifactUpdated={onArtifactUpdated}
          onUsageChanged={onUsageChanged}
        />,
      ),
    );
    await flush();

    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog.textContent).toContain("habits/today");
    expect(dialog.textContent).toContain(t("artifacts.state_writer_page"));
    expect(dialog.querySelectorAll('[role="progressbar"]').length).toBe(2);

    // Paging: click Load more to append second mine item (updated_by = assistant)
    const loadMoreBtn = dialog.querySelector<HTMLButtonElement>('[data-action="state-load-more"]')!;
    act(() => loadMoreBtn.click());
    await flush();
    expect(dialog.textContent).toContain("prefs/theme");
    expect(dialog.textContent).toContain(t("artifacts.state_writer_assistant"));

    // Click a key to inspect formatted JSON
    const keyBtn = dialog.querySelector<HTMLButtonElement>('[data-state-key="habits/today"]')!;
    act(() => keyBtn.click());
    await flush();
    const viewer = dialog.querySelector('[data-state-json-viewer]');
    expect(viewer?.textContent).toContain('"streak": 14');

    // Toggle read-only lock
    const lockSwitch = dialog.querySelector<HTMLButtonElement>('[role="switch"]')!;
    act(() => lockSwitch.click());
    await flush();
    expect(calls.some((c) => c.method === "PATCH" && c.path === "/api/v1/artifacts/art_data_1" && (c.body as { owner_state_locked?: boolean }).owner_state_locked === true)).toBe(true);
    expect(onArtifactUpdated).toHaveBeenCalled();

    // Switch to public-read scope (updated_by = owner_app)
    const publicTab = dialog.querySelector<HTMLButtonElement>('[data-state-scope="public-read"]')!;
    act(() => publicTab.click());
    await flush();
    expect(dialog.textContent).toContain("public/status");
    expect(dialog.textContent).toContain(t("artifacts.state_writer_app"));

    // Export JSON
    const exportBtn = dialog.querySelector<HTMLButtonElement>('[data-action="export-state"]')!;
    act(() => exportBtn.click());
    await flush();
    expect(calls.some((c) => c.method === "GET" && c.path === "/api/v1/artifacts/art_data_1/state/export" && c.search === "?scope=all")).toBe(true);
    expect(createObjUrl).toHaveBeenCalled();

    // Delete single key with inline confirmation
    const delBtn = dialog.querySelector<HTMLButtonElement>('[data-action="delete-state-item"][data-state-key="public/status"]')!;
    act(() => delBtn.click());
    await flush();
    const confirmDelBtn = dialog.querySelector<HTMLButtonElement>('[data-action="confirm-delete-state-item"][data-state-key="public/status"]')!;
    act(() => confirmDelBtn.click());
    await flush();
    const delReq = calls.find((c) => c.method === "DELETE" && c.path === "/api/v1/artifacts/art_data_1/state/item");
    expect(delReq).toBeDefined();
    expect(delReq?.search).toContain("key=public%2Fstatus");

    // Prefix search on mine scope
    const mineTab = dialog.querySelector<HTMLButtonElement>('[data-state-scope="mine"]')!;
    act(() => mineTab.click());
    await flush();
    const searchInput = dialog.querySelector<HTMLInputElement>('input[type="search"], input[placeholder*="prefix"], input')!;
    vi.useFakeTimers();
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(searchInput, "prefs/");
      searchInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      vi.advanceTimersByTime(250);
    });
    vi.useRealTimers();
    await flush();
    expect(calls.some((c) => c.method === "GET" && c.path === "/api/v1/artifacts/art_data_1/state" && c.search.includes("prefix=prefs%2F"))).toBe(true);

    // Clear with confirmation
    const clearBtn = dialog.querySelector<HTMLButtonElement>('[data-action="clear-state"]')!;
    act(() => clearBtn.click());
    await flush();
    expect(dialog.querySelector('[data-clear-confirm]')).not.toBeNull();
    const confirmClear = dialog.querySelector<HTMLButtonElement>('[data-action="confirm-clear-state"]')!;
    act(() => confirmClear.click());
    await flush();
    expect(calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/artifacts/art_data_1/state")).toBe(true);
    expect(onUsageChanged).toHaveBeenCalledWith("art_data_1", 0, 0, true);
  });

  it("shows visitors' entries in their own tab as text, counts them in this page's usage, deletes, clears and exports them", async () => {
    const calls: { method: string; path: string; search: string }[] = [];
    let mineItems: { key: string; scope: string; rev: number; bytes: number; updated_at: string; updated_by: string }[] = [];
    let guestItems = [
      {
        key: "thread-1/1765360800000-0123456789ab",
        scope: "guest-append",
        rev: 1,
        bytes: 233,
        updated_at: "2026-12-10T09:00:00Z",
        updated_by: "guest",
        by: "guest",
        value: { name: "Ann", text: "<img src=x onerror=alert(1)><b>Count me in</b>" },
      },
      {
        key: "thread-1/1765364400000-ba9876543210",
        scope: "guest-append",
        rev: 1,
        bytes: 188,
        updated_at: "2026-12-10T10:00:00Z",
        updated_by: "owner_page",
        by: "owner",
        value: "Thanks, see you there",
      },
    ];
    const usage = () => ({
      mine_bytes: mineItems.reduce((sum, x) => sum + x.bytes, 0),
      mine_keys: mineItems.length,
      public_read_bytes: 0,
      public_read_keys: 0,
      guest_append_bytes: guestItems.reduce((sum, x) => sum + x.bytes, 0),
      guest_append_keys: guestItems.length,
    });

    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: vi.fn(() => "blob:mock-export"), revokeObjectURL: vi.fn() }));
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      calls.push({ method, path: url.pathname, search: url.search });
      if (url.pathname === "/api/v1/artifacts/art_data_1/state" && method === "GET") {
        const sc = url.searchParams.get("scope") || "mine";
        const prefix = url.searchParams.get("prefix") || "";
        const withValues = url.searchParams.get("include_values") === "1";
        const source = sc === "guest-append" ? guestItems : sc === "mine" ? mineItems : [];
        const items = source
          .filter((it) => it.key.startsWith(prefix))
          .map((it) => {
            if (withValues || !("value" in it)) return it;
            const { value: _value, ...rest } = it;
            return rest;
          });
        return jsonResponse({
          items,
          next_cursor: null,
          usage: usage(),
          owner_bytes: usage().mine_bytes + usage().guest_append_bytes,
          limits: { max_value_bytes: 262_144, max_page_bytes: 10_485_760, max_page_keys: 5000, max_owner_bytes: 104_857_600 },
          locked: false,
        });
      }
      if (url.pathname === "/api/v1/artifacts/art_data_1/state/item" && method === "DELETE") {
        const key = url.searchParams.get("key");
        if (url.searchParams.get("scope") === "guest-append") guestItems = guestItems.filter((it) => it.key !== key);
        return jsonResponse({ deleted: true });
      }
      if (url.pathname === "/api/v1/artifacts/art_data_1/state" && method === "DELETE") {
        const sc = url.searchParams.get("scope");
        if (sc === "guest-append" || sc === "all") guestItems = [];
        if (sc === "mine" || sc === "all") mineItems = [];
        return jsonResponse({ deleted: 1 });
      }
      if (url.pathname === "/api/v1/artifacts/art_data_1/state/export" && method === "GET") {
        return jsonResponse({ format: "persona.artifact.state.v1", scopes: {} }, 200, {
          "Content-Disposition": 'attachment; filename="page-data-art_data_1.json"',
        });
      }
      return jsonResponse({});
    }));

    const onUsageChanged = vi.fn();
    act(() =>
      root.render(
        <ArtifactStateDialog
          artifact={{ ...SAMPLE_ARTIFACT, guest_append_enabled: true }}
          onClose={vi.fn()}
          onArtifactUpdated={vi.fn()}
          onUsageChanged={onUsageChanged}
        />,
      ),
    );
    await flush();

    const dialog = document.body.querySelector('[role="dialog"]')!;
    // This page's usage counts the visitors' 2 entries (421 B), and the breakdown has a Visitors part.
    expect(onUsageChanged).toHaveBeenLastCalledWith("art_data_1", 421, 2, false);
    expect(dialog.textContent).toContain(t("artifacts.state_quota_keys", { used: 2, max: 5000 }));
    expect(dialog.textContent).toContain(t("artifacts.state_quota_breakdown_guest", { mine: "0 B", pub: "0 B", guest: "421 B" }));
    expect(dialog.textContent).toContain("421 B / 10.0 MB");

    const guestTab = dialog.querySelector<HTMLButtonElement>('[data-state-scope="guest-append"]')!;
    expect(guestTab).not.toBeNull();
    expect(guestTab.textContent).toContain(t("artifacts.state_scope_guest"));
    expect(guestTab.textContent).toContain("(2)");
    act(() => guestTab.click());
    await flush();

    // The list asks for the values and shows them as text, with who added each entry.
    expect(calls.some((c) => c.method === "GET" && c.search.includes("scope=guest-append") && c.search.includes("include_values=1"))).toBe(true);
    expect(dialog.textContent).toContain(t("artifacts.state_scope_guest_hint"));
    const texts = [...dialog.querySelectorAll("[data-guest-entry-text]")].map((el) => el.textContent);
    expect(texts).toEqual([
      "name: Ann · text: <img src=x onerror=alert(1)><b>Count me in</b>",
      "Thanks, see you there",
    ]);
    expect(dialog.querySelector("img")).toBeNull();
    expect(dialog.querySelector("[data-guest-entry-text] b")).toBeNull();
    const writers = [...dialog.querySelectorAll("[data-state-writer]")].map((el) => el.textContent);
    expect(writers).toEqual([t("artifacts.state_author_visitor"), t("artifacts.state_author_owner")]);

    // Selecting an entry shows its whole value without another request.
    const itemReads = () => calls.filter((c) => c.path.endsWith("/state/item") && c.method === "GET").length;
    act(() => dialog.querySelector<HTMLButtonElement>('[data-state-key="thread-1/1765360800000-0123456789ab"]')!.click());
    await flush();
    expect(itemReads()).toBe(0);
    expect(dialog.querySelector("[data-state-json-viewer]")?.textContent).toContain('"name": "Ann"');
    expect(dialog.textContent).toContain(t("artifacts.state_added_by", { who: t("artifacts.state_author_visitor") }));

    // Prefix search works on visitors' entries.
    const searchInput = dialog.querySelector<HTMLInputElement>("input")!;
    vi.useFakeTimers();
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(searchInput, "thread-1/");
      searchInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      vi.advanceTimersByTime(250);
    });
    vi.useRealTimers();
    await flush();
    expect(calls.some((c) => c.method === "GET" && c.search.includes("scope=guest-append") && c.search.includes("prefix=thread-1%2F"))).toBe(true);

    // Export covers every scope, visitors' entries included, though Mine and Public are empty.
    const exportBtn = dialog.querySelector<HTMLButtonElement>('[data-action="export-state"]')!;
    expect(exportBtn.disabled).toBe(false);
    act(() => exportBtn.click());
    await flush();
    expect(calls.some((c) => c.path === "/api/v1/artifacts/art_data_1/state/export" && c.search === "?scope=all")).toBe(true);

    // Delete one entry with the inline confirmation.
    act(() => dialog.querySelector<HTMLButtonElement>('[data-action="delete-state-item"][data-state-key="thread-1/1765364400000-ba9876543210"]')!.click());
    await flush();
    act(() => dialog.querySelector<HTMLButtonElement>('[data-action="confirm-delete-state-item"][data-state-key="thread-1/1765364400000-ba9876543210"]')!.click());
    await flush();
    const del = calls.find((c) => c.method === "DELETE" && c.path === "/api/v1/artifacts/art_data_1/state/item");
    expect(del?.search).toContain("scope=guest-append");
    expect(del?.search).toContain("key=thread-1%2F1765364400000-ba9876543210");
    expect(onUsageChanged).toHaveBeenLastCalledWith("art_data_1", 233, 1, false);

    // Clear all visitors' entries through the same confirmation the other scopes use.
    act(() => dialog.querySelector<HTMLButtonElement>('[data-action="clear-state"]')!.click());
    await flush();
    const confirm = dialog.querySelector("[data-clear-confirm]")!;
    expect(confirm.textContent).toContain(t("artifacts.state_clear_confirm_body", { count: 1, size: "233 B" }));
    act(() => dialog.querySelector<HTMLButtonElement>('[data-action="confirm-clear-state"]')!.click());
    await flush();
    expect(calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/artifacts/art_data_1/state" && c.search === "?scope=guest-append")).toBe(true);
    expect(onUsageChanged).toHaveBeenLastCalledWith("art_data_1", 0, 0, false);
    // The tab stays while the page takes entries.
    expect(dialog.querySelector('[data-state-scope="guest-append"]')).not.toBeNull();
  });

  it("offers Visitors only or everything when clearing visitors' entries on a page that also holds other data", async () => {
    const calls: { method: string; search: string }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      calls.push({ method, search: url.search });
      if (method === "GET") {
        return jsonResponse({
          items: url.searchParams.get("scope") === "guest-append"
            ? [{ key: "e/1", scope: "guest-append", rev: 1, bytes: 40, updated_at: "2026-12-10T09:00:00Z", updated_by: "guest", by: "guest", value: { votes: ["a", "b"] } }]
            : [],
          next_cursor: null,
          usage: { mine_bytes: 100, mine_keys: 3, public_read_bytes: 0, public_read_keys: 0, guest_append_bytes: 40, guest_append_keys: 1 },
          owner_bytes: 140,
          limits: { max_value_bytes: 262_144, max_page_bytes: 10_485_760, max_page_keys: 5000, max_owner_bytes: 104_857_600 },
          locked: false,
        });
      }
      return jsonResponse({ deleted: 1 });
    }));
    act(() =>
      root.render(
        <ArtifactStateDialog artifact={SAMPLE_ARTIFACT} onClose={vi.fn()} onArtifactUpdated={vi.fn()} onUsageChanged={vi.fn()} />,
      ),
    );
    await flush();
    const dialog = document.body.querySelector('[role="dialog"]')!;
    act(() => dialog.querySelector<HTMLButtonElement>('[data-state-scope="guest-append"]')!.click());
    await flush();
    // A value that is not a flat object reads as compact JSON text.
    expect(dialog.querySelector("[data-guest-entry-text]")?.textContent).toBe('{"votes":["a","b"]}');
    act(() => dialog.querySelector<HTMLButtonElement>('[data-action="clear-state"]')!.click());
    await flush();
    const options = [...dialog.querySelectorAll("[data-clear-scope]")].map((el) => el.textContent);
    expect(options).toEqual([t("artifacts.state_clear_option_guest", { count: 1 }), t("artifacts.state_clear_option_all", { count: 4 })]);
    act(() => dialog.querySelector<HTMLButtonElement>('[data-action="confirm-clear-state"]')!.click());
    await flush();
    expect(calls.some((c) => c.method === "DELETE" && c.search === "?scope=guest-append")).toBe(true);
  });

  it("shows the Visitors tab for a page that stopped taking entries but still holds some, and hides it on a page with none", async () => {
    let guestKeys = 1;
    vi.stubGlobal("fetch", vi.fn(async () =>
      jsonResponse({
        items: [],
        next_cursor: null,
        usage: { mine_bytes: 0, mine_keys: 0, public_read_bytes: 96, public_read_keys: 1, guest_append_bytes: guestKeys * 50, guest_append_keys: guestKeys },
        owner_bytes: 96 + guestKeys * 50,
        limits: { max_value_bytes: 262_144, max_page_bytes: 10_485_760, max_page_keys: 5000, max_owner_bytes: 104_857_600 },
        locked: false,
      })));
    act(() =>
      root.render(
        <ArtifactStateDialog artifact={SAMPLE_ARTIFACT} onClose={vi.fn()} onArtifactUpdated={vi.fn()} onUsageChanged={vi.fn()} />,
      ),
    );
    await flush();
    let dialog = document.body.querySelector('[role="dialog"]')!;
    const guestTab = dialog.querySelector<HTMLButtonElement>('[data-state-scope="guest-append"]')!;
    expect(guestTab).not.toBeNull();
    act(() => guestTab.click());
    await flush();
    expect(dialog.textContent).toContain(t("artifacts.state_scope_guest_closed_hint"));

    act(() => root.unmount());
    root = createRoot(host);
    guestKeys = 0;
    act(() =>
      root.render(
        <ArtifactStateDialog artifact={SAMPLE_ARTIFACT} onClose={vi.fn()} onArtifactUpdated={vi.fn()} onUsageChanged={vi.fn()} />,
      ),
    );
    await flush();
    dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog.querySelector('[data-state-scope="guest-append"]')).toBeNull();
    expect(dialog.querySelectorAll("[data-state-scope]").length).toBe(2);
    // Without visitors' entries the breakdown keeps its two parts.
    expect(dialog.textContent).toContain(t("artifacts.state_quota_breakdown", { mine: "0 B", pub: "96 B" }));
  });
});
