// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { ArtifactDTO } from "../../lib/artifacts";
import { PublishedPages } from "./PublishedPages";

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

function jsonResponse(body: unknown, status = 200) {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

const BASE_CONFIG = {
  enabled: true,
  public_origin: "https://pages.example.com",
  mode: "path",
  default_network: "standard",
  default_allow_downloads: false,
  default_expiry_days: 7,
  globally_paused: false,
  limits: {
    max_site_bytes: 20 * 1024 * 1024,
    max_file_bytes: 10 * 1024 * 1024,
    max_files_per_site: 200,
    max_active_per_owner: 50,
    max_versions_per_site: 20,
    max_pending_drafts_per_owner: 10,
    max_total_hub_bytes: 512 * 1024 * 1024,
  },
};

const ACTIVE_ARTIFACT: ArtifactDTO = {
  artifact_id: "art_1",
  title: "Weekly Dashboard",
  summary: "Interactive Q2 metrics",
  status: "active",
  expired: false,
  current_version: 2,
  revision: 5,
  network_level: "standard",
  allow_downloads: false,
  entry_path: "index.html",
  content_sha256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  total_bytes: 12480,
  file_count: 4,
  auto_update_enabled: true,
  auto_update_conversation: "conv_1",
  can_toggle_auto_update: true,
  expires_at: "2026-12-14T00:00:00Z",
  view_count: 18,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-06T12:00:00Z",
};

const REVOKED_BY_ADMIN: ArtifactDTO = {
  artifact_id: "art_2",
  title: "Old Prototype",
  summary: "Deprecated demo",
  status: "revoked",
  expired: false,
  current_version: 1,
  revision: 3,
  network_level: "open",
  allow_downloads: true,
  entry_path: "index.html",
  content_sha256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  total_bytes: 4096,
  file_count: 2,
  auto_update_enabled: false,
  can_toggle_auto_update: false,
  view_count: 7,
  revoked_at: "2026-12-05T08:00:00Z",
  revoked_by_kind: "admin",
  revoked_reason: "Policy review required",
  created_at: "2026-12-01T08:00:00Z",
  updated_at: "2026-12-05T08:00:00Z",
};

const EXPIRED_ARTIFACT: ArtifactDTO = {
  artifact_id: "art_3",
  title: "Expired Notes",
  status: "active",
  expired: true,
  current_version: 1,
  revision: 2,
  network_level: "offline",
  allow_downloads: false,
  entry_path: "index.html",
  content_sha256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
  total_bytes: 1024,
  file_count: 1,
  auto_update_enabled: false,
  can_toggle_auto_update: false,
  expires_at: "2026-12-02T00:00:00Z",
  view_count: 3,
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

let host: HTMLDivElement;
let root: Root;

async function flush() {
  for (let i = 0; i < 8; i++) {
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

describe("PublishedPages", () => {
  it("shows an unconfigured notice when publishing is disabled on the hub", async () => {
    vi.stubGlobal("fetch", vi.fn((input: string) => {
      const url = new URL(input, "http://hub.example.com");
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse({ ...BASE_CONFIG, enabled: false, public_origin: "" });
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    expect(host.textContent).toContain(t("artifacts.disabled_title"));
  });

  it("says in plain words why a device still needing an owner's approval can't open the page, and recovers on Retry (#27892)", async () => {
    let approved = false;
    const fetchMock = vi.fn((input: string) => {
      const url = new URL(input, "http://hub.example.com");
      if (!approved) {
        return jsonResponse({ code: "owner_enrollment_required", error: "This device isn't approved to manage published pages yet." }, 403);
      }
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") return jsonResponse({ artifacts: [ACTIVE_ARTIFACT], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts") return jsonResponse({ drafts: [] });
      return jsonResponse({});
    });
    vi.stubGlobal("fetch", fetchMock);

    act(() => root.render(<PublishedPages />));
    await flush();

    const notice = host.querySelector<HTMLElement>("[data-published-needs-approval]");
    expect(notice).not.toBeNull();
    expect(notice!.textContent).toContain(t("artifacts.owner_enrollment_title"));
    expect(notice!.textContent).toContain(t("artifacts.owner_enrollment_detail"));
    expect(t("artifacts.owner_enrollment_detail")).toContain("服务器管理");
    expect(host.textContent).not.toContain("owner_enrollment_required");
    expect(host.textContent).not.toContain("interactive");
    expect(host.querySelector('[role="alert"]')).toBeNull();
    expect(host.querySelector('[data-action="open-upload"]')).toBeNull();

    approved = true;
    act(() => notice!.querySelector<HTMLButtonElement>("button")!.click());
    await flush();

    expect(host.querySelector("[data-published-needs-approval]")).toBeNull();
    expect(host.textContent).toContain("Weekly Dashboard");
  });

  it("renders list, globally paused banner, admin revoke reason, search, and status filter", async () => {
    vi.stubGlobal("fetch", vi.fn((input: string) => {
      const url = new URL(input, "http://hub.example.com");
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse({ ...BASE_CONFIG, globally_paused: true });
      if (url.pathname === "/api/v1/artifacts") {
        return jsonResponse({ artifacts: [ACTIVE_ARTIFACT, REVOKED_BY_ADMIN, EXPIRED_ARTIFACT], globally_paused: true });
      }
      if (url.pathname === "/api/v1/artifact-drafts") return jsonResponse({ drafts: [] });
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    expect(host.textContent).toContain(t("artifacts.paused_banner"));
    expect(host.textContent).toContain("Weekly Dashboard");
    expect(host.textContent).toContain("Old Prototype");
    expect(host.textContent).toContain("Policy review required");
    expect(host.textContent).toContain("Expired Notes");

    // Filter to Revoked
    const revokedBtn = host.querySelector<HTMLButtonElement>('[data-filter-status="revoked"]')!;
    act(() => revokedBtn.click());
    await flush();
    expect(host.textContent).toContain("Old Prototype");
    expect(host.textContent).not.toContain("Weekly Dashboard");

    // Back to All and search
    const allBtn = host.querySelector<HTMLButtonElement>('[data-filter-status="all"]')!;
    act(() => allBtn.click());
    await flush();
    const search = host.querySelector<HTMLInputElement>(`input[placeholder="${t("artifacts.search_placeholder")}"]`)!;
    act(() => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(search, "Dashboard");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    expect(host.textContent).toContain("Weekly Dashboard");
    expect(host.textContent).not.toContain("Old Prototype");
  });

  it("copies public link via GET /link and surfaces link_key_unavailable clearly", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

    let failKey = false;
    vi.stubGlobal("fetch", vi.fn((input: string) => {
      const url = new URL(input, "http://hub.example.com");
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") return jsonResponse({ artifacts: [ACTIVE_ARTIFACT], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifacts/art_1/link") {
        if (failKey) return jsonResponse({ code: "link_key_unavailable", error: "key unavailable" }, 409);
        return jsonResponse({ url: "https://pages.example.com/s/tok_abc123/" });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    const copyBtn = host.querySelector<HTMLButtonElement>('[data-action="copy-link"][data-artifact-id="art_1"]')!;
    act(() => copyBtn.click());
    await flush();
    expect(writeText).toHaveBeenCalledWith("https://pages.example.com/s/tok_abc123/");

    failKey = true;
    act(() => copyBtn.click());
    await flush();
    expect(host.textContent).toContain(t("artifacts.link_key_unavailable"));
  });

  it("extends expiry, disables auto-update, rolls back a version, revokes, and republishes", async () => {
    const requests: { method: string; path: string; body?: unknown }[] = [];
    let current: ArtifactDTO = { ...ACTIVE_ARTIFACT };

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      requests.push({ method, path: url.pathname, body });

      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts" && method === "GET") return jsonResponse({ artifacts: [current], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifacts/art_1" && method === "PATCH") {
        const patch = body as { expected_revision: number; expires_in_days?: number; auto_update_enabled?: boolean };
        current = {
          ...current,
          revision: current.revision + 1,
          ...(patch.expires_in_days !== undefined ? { expires_at: patch.expires_in_days === 0 ? undefined : "2027-01-05T00:00:00Z" } : {}),
          ...(patch.auto_update_enabled !== undefined ? { auto_update_enabled: patch.auto_update_enabled } : {}),
        };
        return jsonResponse({ artifact: current });
      }
      if (url.pathname === "/api/v1/artifacts/art_1/versions" && method === "GET") {
        return jsonResponse({
          versions: [
            { version: 2, title: "Weekly Dashboard", network_level: "standard", allow_downloads: false, content_sha256: "aaa", total_bytes: 12480, file_count: 4, by_kind: "auto_update", created_at: "2026-12-06T12:00:00Z" },
            { version: 1, title: "Weekly Dashboard", network_level: "standard", allow_downloads: false, content_sha256: "111", total_bytes: 10240, file_count: 3, by_kind: "owner", created_at: "2026-12-01T10:00:00Z" },
          ],
        });
      }
      if (url.pathname === "/api/v1/artifacts/art_1/restore" && method === "POST") {
        current = { ...current, current_version: 3, revision: current.revision + 1, auto_update_enabled: false };
        return jsonResponse({ artifact: current });
      }
      if (url.pathname === "/api/v1/artifacts/art_1" && method === "DELETE") {
        current = { ...current, status: "revoked", revision: current.revision + 1, auto_update_enabled: false, revoked_at: "2026-12-06T13:00:00Z", revoked_by_kind: "owner" };
        return jsonResponse({ artifact: current });
      }
      if (url.pathname === "/api/v1/artifacts/art_1/republish" && method === "POST") {
        current = { ...current, status: "active", expired: false, revision: current.revision + 1, url: "https://pages.example.com/s/new_tok_999/" };
        return jsonResponse({ artifact: current });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    // 1) Extend to 30 days
    const extend30 = host.querySelector<HTMLButtonElement>('[data-action="extend-30"][data-artifact-id="art_1"]')!;
    act(() => extend30.click());
    await flush();
    expect(requests.some((r) => r.method === "PATCH" && r.path === "/api/v1/artifacts/art_1" && (r.body as { expires_in_days?: number }).expires_in_days === 30 && (r.body as { expected_revision?: number }).expected_revision === 5)).toBe(true);

    // 2) Turn auto-update off
    const disableAuto = host.querySelector<HTMLButtonElement>('[data-action="disable-auto-update"][data-artifact-id="art_1"]')!;
    act(() => disableAuto.click());
    await flush();
    expect(requests.some((r) => r.method === "PATCH" && r.path === "/api/v1/artifacts/art_1" && (r.body as { auto_update_enabled?: boolean }).auto_update_enabled === false && (r.body as { expected_revision?: number }).expected_revision === 6)).toBe(true);

    // 3) Open versions and restore v1 (asks for confirmation first, then restores)
    const versionsBtn = host.querySelector<HTMLButtonElement>('[data-action="versions"][data-artifact-id="art_1"]')!;
    act(() => versionsBtn.click());
    await flush();
    const restoreV1 = host.querySelector<HTMLButtonElement>('[data-action="restore-version"][data-version="1"]')!;
    act(() => restoreV1.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/artifacts/art_1/restore")).toBe(false);
    const confirmRestoreV1 = document.body.querySelector<HTMLButtonElement>('[data-action="confirm-restore-version"][data-version="1"]')!;
    expect(confirmRestoreV1).not.toBeNull();
    expect(document.body.textContent).toContain(t("artifacts.restore_confirm_body", { version: 1, nextVersion: 3 }));
    act(() => confirmRestoreV1.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/artifacts/art_1/restore" && (r.body as { version?: number; expected_revision?: number }).version === 1 && (r.body as { expected_revision?: number }).expected_revision === 7)).toBe(true);
    expect(host.textContent).toContain("v3");

    // 4) Revoke (inline two-step confirm)
    const revokeBtn = host.querySelector<HTMLButtonElement>('[data-action="revoke"][data-artifact-id="art_1"]')!;
    act(() => revokeBtn.click());
    await flush();
    const confirmRevoke = host.querySelector<HTMLButtonElement>('[data-action="confirm-revoke"][data-artifact-id="art_1"]')!;
    act(() => confirmRevoke.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.path === "/api/v1/artifacts/art_1")).toBe(true);

    // 5) Republish revoked page
    const republishBtn = host.querySelector<HTMLButtonElement>('[data-action="republish"][data-artifact-id="art_1"]')!;
    act(() => republishBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/artifacts/art_1/republish")).toBe(true);
    expect(host.textContent).toContain("https://pages.example.com/s/new_tok_999/");
  });

  it("opens preview on the separate publishing origin with allow-same-origin and no top navigation", async () => {
    vi.stubGlobal("fetch", vi.fn((input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") return jsonResponse({ artifacts: [ACTIVE_ARTIFACT], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifacts/art_1/preview-token" && method === "POST") {
        return jsonResponse({ preview_url: "https://pages.example.com/p/prev_tok_1/", expires_at: "2026-12-06T12:05:00Z" });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    const previewBtn = host.querySelector<HTMLButtonElement>('[data-action="preview"][data-artifact-id="art_1"]')!;
    act(() => previewBtn.click());
    await flush();

    const iframe = document.body.querySelector<HTMLIFrameElement>('iframe[data-artifact-preview-frame]');
    expect(iframe).not.toBeNull();
    expect(iframe?.getAttribute("src")).toBe("https://pages.example.com/p/prev_tok_1/");
    const sandbox = iframe?.getAttribute("sandbox") ?? "";
    expect(sandbox).toContain("allow-scripts");
    expect(sandbox).toContain("allow-same-origin");
    expect(sandbox).not.toContain("allow-top-navigation");
    expect(iframe?.getAttribute("referrerpolicy")).toBe("no-referrer");
  });

  it("supports direct HTML draft creation, preview, and confirmed publish", async () => {
    const requests: { method: string; path: string; body?: unknown }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      requests.push({ method, path: url.pathname, body });

      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") return jsonResponse({ artifacts: [], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "GET") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "POST") {
        return jsonResponse({
          draft: {
            draft_id: "drf_upload_1",
            source_kind: "owner_upload",
            allow_auto_update_opt_in: false,
            status: "pending",
            title: "My Static Site",
            network_level: "standard",
            allow_downloads: false,
            entry_path: "index.html",
            content_sha256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
            total_bytes: 512,
            file_count: 1,
            warnings: [{ kind: "secret_suspected", file: "index.html", line: 4, snippet: "sk_live_****" }],
            suggested_expiry_days: 7,
            revision: 1,
            expires_at: "2026-12-13T00:00:00Z",
            created_at: "2026-12-06T00:00:00Z",
            updated_at: "2026-12-06T00:00:00Z",
          },
          preview_url: "https://pages.example.com/p/upload_prev_1/",
        }, 201);
      }
      if (url.pathname === "/api/v1/artifact-drafts/drf_upload_1/publish" && method === "POST") {
        return jsonResponse({
          artifact: {
            ...ACTIVE_ARTIFACT,
            artifact_id: "art_new_1",
            title: "My Static Site",
            url: "https://pages.example.com/s/live_site_1/",
          },
        });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    const uploadBtn = host.querySelector<HTMLButtonElement>('[data-action="open-upload"]')!;
    act(() => uploadBtn.click());
    await flush();

    const titleInput = document.body.querySelector<HTMLInputElement>('[data-upload-title]')!;
    const htmlInput = document.body.querySelector<HTMLTextAreaElement>('[data-upload-html]')!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(titleInput, "My Static Site");
      titleInput.dispatchEvent(new Event("input", { bubbles: true }));
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(htmlInput, "<!doctype html><h1>Hello</h1>");
      htmlInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();

    const createDraftBtn = document.body.querySelector<HTMLButtonElement>('[data-action="create-draft"]')!;
    act(() => createDraftBtn.click());
    await flush();

    // Preview step shows warning + sandboxed iframe on publishing origin
    expect(document.body.textContent).toContain("sk_live_****");
    const iframe = document.body.querySelector<HTMLIFrameElement>('iframe[data-artifact-preview-frame]');
    expect(iframe?.getAttribute("src")).toBe("https://pages.example.com/p/upload_prev_1/");
    expect(iframe?.getAttribute("sandbox")).toContain("allow-same-origin");
    expect(iframe?.getAttribute("sandbox")).not.toContain("allow-top-navigation");

    const confirmPublishBtn = document.body.querySelector<HTMLButtonElement>('[data-action="confirm-draft-publish"]')!;
    act(() => confirmPublishBtn.click());
    await flush();

    const publishReq = requests.find((r) => r.method === "POST" && r.path === "/api/v1/artifact-drafts/drf_upload_1/publish");
    expect(publishReq?.body).toMatchObject({
      expected_revision: 1,
      content_sha256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
      confirmed: true,
      expires_in_days: 7,
      auto_update: false,
    });
    expect(document.body.textContent).toContain("https://pages.example.com/s/live_site_1/");
  });

  it("offers permanent delete only for revoked pages with irreversible confirmation dialog", async () => {
    const requests: { method: string; path: string; body?: unknown }[] = [];
    let list = [ACTIVE_ARTIFACT, REVOKED_BY_ADMIN, EXPIRED_ARTIFACT];
    let drafts = [
      {
        draft_id: "drf_target_revoked",
        source_kind: "assistant_tool",
        allow_auto_update_opt_in: false,
        target_artifact_id: "art_2",
        status: "pending",
        title: "Pending Update For Old Prototype",
        network_level: "open",
        allow_downloads: true,
        entry_path: "index.html",
        content_sha256: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
        total_bytes: 512,
        file_count: 1,
        warnings: [],
        suggested_expiry_days: 7,
        revision: 1,
        expires_at: "2026-12-20T00:00:00Z",
        created_at: "2026-12-06T00:00:00Z",
        updated_at: "2026-12-06T00:00:00Z",
      },
    ];

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      requests.push({ method, path: url.pathname, body });

      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts" && method === "GET") return jsonResponse({ artifacts: list, globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "GET") return jsonResponse({ drafts });
      if (url.pathname === "/api/v1/artifacts/art_2/permanent-delete" && method === "POST") {
        list = list.filter((a) => a.artifact_id !== "art_2");
        drafts = drafts.filter((d) => d.target_artifact_id !== "art_2");
        return jsonResponse({ artifact_id: "art_2", deleted: true, audit_id: "17" });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    // Permanent delete appears ONLY on the revoked page (art_2), never on active (art_1) or expired (art_3).
    expect(host.querySelector('[data-action="permanent-delete"][data-artifact-id="art_1"]')).toBeNull();
    expect(host.querySelector('[data-action="permanent-delete"][data-artifact-id="art_3"]')).toBeNull();
    const deleteBtn = host.querySelector<HTMLButtonElement>('[data-action="permanent-delete"][data-artifact-id="art_2"]');
    expect(deleteBtn).not.toBeNull();

    // Clicking opens confirmation dialog explaining deletion cannot be undone and link cannot be republished.
    act(() => deleteBtn!.click());
    await flush();

    const dialog = document.body.querySelector('[role="dialog"]');
    expect(dialog).not.toBeNull();
    expect(dialog?.textContent).toContain("Old Prototype");
    expect(dialog?.textContent).toContain(t("artifacts.permanent_delete_dialog_body", { title: "Old Prototype" }));

    // Confirm sends POST /permanent-delete with expected_revision and removes both page and targeting draft.
    const confirmBtn = document.body.querySelector<HTMLButtonElement>('[data-action="confirm-permanent-delete"]')!;
    act(() => confirmBtn.click());
    await flush();

    const deleteReq = requests.find((r) => r.method === "POST" && r.path === "/api/v1/artifacts/art_2/permanent-delete");
    expect(deleteReq?.body).toEqual({ expected_revision: 3 });
    expect(host.textContent).not.toContain("Old Prototype");
    expect(host.textContent).not.toContain("Pending Update For Old Prototype");
    expect(host.textContent).toContain("Weekly Dashboard");
  });

  it("displays Agent session provenance and session links on published pages and pending drafts", async () => {
    const agentArtifact: ArtifactDTO = {
      ...ACTIVE_ARTIFACT,
      artifact_id: "art_agent_1",
      title: "Agent Demo Site",
      source_kind: "agent_session",
      source_machine_id: "mac-studio",
      source_machine_name: "Studio Mac",
      source_session_id: "ag-42",
      source_session_title: "Build Demo Site",
      source_todo_id: "todo_7",
      source_todo_title: "Publish Demo",
      auto_update_source_kind: "agent_session",
      auto_update_machine_id: "mac-studio",
      auto_update_conversation: "ag-42",
    };
    const agentDraft = {
      draft_id: "drf_agent_1",
      source_kind: "agent_session",
      source_machine_id: "mac-studio",
      source_machine_name: "Studio Mac",
      source_session_id: "ag-42",
      source_session_title: "Build Demo Site",
      source_todo_id: "todo_7",
      source_todo_title: "Publish Demo",
      allow_auto_update_opt_in: true,
      status: "pending",
      title: "Draft From Agent",
      summary: "Ready for review",
      network_level: "standard",
      allow_downloads: false,
      entry_path: "index.html",
      content_sha256: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
      total_bytes: 1024,
      file_count: 1,
      warnings: [],
      suggested_expiry_days: 7,
      revision: 1,
      expires_at: "2026-12-13T00:00:00Z",
      created_at: "2026-12-06T00:00:00Z",
      updated_at: "2026-12-06T00:00:00Z",
    };

    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      const url = new URL(input, "http://hub.example.com");
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") return jsonResponse({ artifacts: [agentArtifact], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts") return jsonResponse({ drafts: [agentDraft] });
      if (url.pathname === "/api/v1/artifact-drafts/drf_agent_1") {
        return jsonResponse({ draft: agentDraft, preview_url: "https://pages.example.com/p/ag_prev_1/" });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    const origins = host.querySelectorAll('[data-artifact-origin="agent_session"]');
    expect(origins.length).toBe(2);
    for (const el of origins) {
      expect(el.textContent).toContain("Build Demo Site");
      expect(el.textContent).toContain("Studio Mac");
      expect(el.textContent).toContain("Publish Demo");
      const link = el.querySelector<HTMLAnchorElement>('[data-artifact-origin-session]');
      expect(link?.getAttribute("href")).toContain("/mac-studio/ag-42");
    }

    // Opening the pending draft review dialog shows Agent provenance and Agent auto-update wording.
    const reviewBtn = Array.from(host.querySelectorAll("button")).find((b) => b.textContent?.includes(t("artifacts.review_draft")))!;
    act(() => reviewBtn.click());
    await flush();

    expect(document.body.textContent).toContain(t("artifacts.auto_update_opt_in_agent"));
  });

  it("uploads a new version in place via HTML file, ZIP archive, and pasted HTML without checkbox or preview wait, keeping the link and supporting rollback", async () => {
    const requests: { method: string; path: string; search: string; contentType: string | null; body?: unknown }[] = [];
    const SAME_URL = "https://pages.example.com/s/same_live_link_1/";
    let current: ArtifactDTO = { ...ACTIVE_ARTIFACT, current_version: 2, revision: 5 };
    let versions = [
      { version: 2, title: "Weekly Dashboard", network_level: "standard", allow_downloads: false, content_sha256: "aaa", total_bytes: 12480, file_count: 4, by_kind: "auto_update", created_at: "2026-12-06T12:00:00Z" },
      { version: 1, title: "Weekly Dashboard", network_level: "standard", allow_downloads: false, content_sha256: "111", total_bytes: 10240, file_count: 3, by_kind: "owner", created_at: "2026-12-01T10:00:00Z" },
    ];
    let draftSeq = 0;

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const headers = new Headers(init?.headers);
      const contentType = headers.get("Content-Type");
      const body = typeof init?.body === "string" && init.body && contentType?.includes("application/json")
        ? JSON.parse(init.body)
        : init?.body;
      requests.push({ method, path: url.pathname, search: url.search, contentType, body });

      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts" && method === "GET") {
        return jsonResponse({ artifacts: [current, REVOKED_BY_ADMIN, EXPIRED_ARTIFACT], globally_paused: false });
      }
      if (url.pathname === "/api/v1/artifact-drafts" && method === "GET") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "POST") {
        draftSeq++;
        return jsonResponse({
          draft: {
            draft_id: `drf_ver_${draftSeq}`,
            source_kind: "owner_upload",
            allow_auto_update_opt_in: false,
            target_artifact_id: "art_1",
            status: "pending",
            title: current.title,
            summary: current.summary,
            network_level: current.network_level,
            allow_downloads: current.allow_downloads,
            entry_path: "index.html",
            content_sha256: `sha_ver_${draftSeq}`,
            total_bytes: 256,
            file_count: 1,
            warnings: [],
            suggested_expiry_days: 7,
            revision: 1,
            expires_at: "2026-12-13T00:00:00Z",
            created_at: "2026-12-06T00:00:00Z",
            updated_at: "2026-12-06T00:00:00Z",
          },
          preview_url: `https://pages.example.com/p/ver_prev_${draftSeq}/`,
        }, 201);
      }
      if (url.pathname.startsWith("/api/v1/artifact-drafts/drf_ver_") && url.pathname.endsWith("/publish") && method === "POST") {
        const nextVer = current.current_version + 1;
        current = { ...current, current_version: nextVer, revision: current.revision + 1, url: SAME_URL };
        versions = [
          { version: nextVer, title: current.title, network_level: current.network_level, allow_downloads: current.allow_downloads, content_sha256: `sha_ver_${draftSeq}`, total_bytes: 256, file_count: 1, by_kind: "owner", created_at: "2026-12-08T12:00:00Z" },
          ...versions,
        ];
        return jsonResponse({ artifact: current });
      }
      if (url.pathname === "/api/v1/artifacts/art_1/versions" && method === "GET") {
        return jsonResponse({ versions });
      }
      if (url.pathname === "/api/v1/artifacts/art_1/restore" && method === "POST") {
        const nextVer = current.current_version + 1;
        current = { ...current, current_version: nextVer, revision: current.revision + 1, auto_update_enabled: false };
        versions = [
          { version: nextVer, title: current.title, network_level: current.network_level, allow_downloads: current.allow_downloads, content_sha256: "aaa", total_bytes: 12480, file_count: 4, by_kind: "restore", created_at: "2026-12-08T12:05:00Z" },
          ...versions,
        ];
        return jsonResponse({ artifact: current });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    // Active page shows "Upload new version"; revoked & expired pages do not.
    const updateBtn = host.querySelector<HTMLButtonElement>('[data-action="upload-new-version"][data-artifact-id="art_1"]');
    expect(updateBtn).not.toBeNull();
    expect(host.querySelector('[data-action="upload-new-version"][data-artifact-id="art_2"]')).toBeNull();
    expect(host.querySelector('[data-action="upload-new-version"][data-artifact-id="art_3"]')).toBeNull();

    // Open version history beforehand so we also verify it refreshes automatically after publishing.
    act(() => host.querySelector<HTMLButtonElement>('[data-action="versions"][data-artifact-id="art_1"]')!.click());
    await flush();

    // 1) Binary HTML file upload targeting art_1
    act(() => updateBtn!.click());
    await flush();
    const htmlFile = new File(["<!doctype html><h1>v3 html</h1>"], "page.html", { type: "text/html" });
    const fileInput = document.body.querySelector<HTMLInputElement>('[data-upload-file]')!;
    act(() => {
      Object.defineProperty(fileInput, "files", { configurable: true, value: [htmlFile] });
      fileInput.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="create-draft"]')!.click());
    await flush();

    const htmlDraftReq = requests.filter((r) => r.method === "POST" && r.path === "/api/v1/artifact-drafts").at(-1)!;
    expect(new URLSearchParams(htmlDraftReq.search).get("target_artifact_id")).toBe("art_1");
    expect(htmlDraftReq.contentType).toBe("text/html");

    // Preview iframe is present, NO confirmation checkbox exists, and Publish is immediately clickable before iframe load.
    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog.querySelector('iframe[data-artifact-preview-frame]')?.getAttribute("src")).toBe("https://pages.example.com/p/ver_prev_1/");
    expect(dialog.querySelector('input[type="checkbox"]')).toBeNull();
    const publishBtn = dialog.querySelector<HTMLButtonElement>('[data-action="confirm-draft-publish"]')!;
    expect(publishBtn.disabled).toBe(false);
    act(() => publishBtn.click());
    await flush();

    const publishReq1 = requests.find((r) => r.method === "POST" && r.path === "/api/v1/artifact-drafts/drf_ver_1/publish")!;
    expect((publishReq1.body as Record<string, unknown>).expires_in_days).toBeUndefined();
    expect(dialog.textContent).toContain(SAME_URL);
    expect(dialog.textContent).toContain(t("artifacts.version_published_success", { version: 3 }));
    act(() => Array.from(dialog.querySelectorAll("button")).find((b) => b.textContent?.includes(t("artifacts.done")))!.click());
    await flush();

    // Version history shows new owner-published v3 and supports rollback to v2 after confirmation.
    expect(host.textContent).toContain("v3");
    expect(host.textContent).toContain(t("artifacts.version_by_owner"));
    act(() => host.querySelector<HTMLButtonElement>('[data-action="restore-version"][data-version="2"]')!.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/artifacts/art_1/restore")).toBe(false);
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="confirm-restore-version"][data-version="2"]')!.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/artifacts/art_1/restore" && (r.body as { version?: number }).version === 2)).toBe(true);
    expect(host.textContent).toContain("v4");

    // 2) Binary ZIP archive upload targeting art_1
    act(() => host.querySelector<HTMLButtonElement>('[data-action="upload-new-version"][data-artifact-id="art_1"]')!.click());
    await flush();
    const zipFile = new File([new Uint8Array([0x50, 0x4b, 0x03, 0x04])], "site.zip", { type: "application/zip" });
    const zipInput = document.body.querySelector<HTMLInputElement>('[data-upload-file]')!;
    act(() => {
      Object.defineProperty(zipInput, "files", { configurable: true, value: [zipFile] });
      zipInput.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="create-draft"]')!.click());
    await flush();
    const zipDraftReq = requests.filter((r) => r.method === "POST" && r.path === "/api/v1/artifact-drafts").at(-1)!;
    expect(new URLSearchParams(zipDraftReq.search).get("target_artifact_id")).toBe("art_1");
    expect(zipDraftReq.contentType).toBe("application/zip");
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="confirm-draft-publish"]')!.click());
    await flush();
    act(() => Array.from(document.body.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')).find((b) => b.textContent?.includes(t("artifacts.done")))!.click());
    await flush();

    // 3) Pasted HTML upload targeting art_1
    act(() => host.querySelector<HTMLButtonElement>('[data-action="upload-new-version"][data-artifact-id="art_1"]')!.click());
    await flush();
    const htmlArea = document.body.querySelector<HTMLTextAreaElement>('[data-upload-html]')!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(htmlArea, "<!doctype html><h1>v6 pasted</h1>");
      htmlArea.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="create-draft"]')!.click());
    await flush();
    const pastedReq = requests.filter((r) => r.method === "POST" && r.path === "/api/v1/artifact-drafts").at(-1)!;
    expect(pastedReq.body).toMatchObject({
      target_artifact_id: "art_1",
      html: "<!doctype html><h1>v6 pasted</h1>",
    });
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="confirm-draft-publish"]')!.click());
    await flush();
    expect(document.body.textContent).toContain(SAME_URL);
    expect(host.textContent).toContain("v6");
  });

  it("surfaces server not_active error clearly if target page cannot be updated", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts" && method === "GET") return jsonResponse({ artifacts: [ACTIVE_ARTIFACT], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "GET") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "POST") {
        return jsonResponse({ code: "not_active", error: "This published page is not active." }, 409);
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    act(() => host.querySelector<HTMLButtonElement>('[data-action="upload-new-version"][data-artifact-id="art_1"]')!.click());
    await flush();
    const htmlArea = document.body.querySelector<HTMLTextAreaElement>('[data-upload-html]')!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(htmlArea, "<!doctype html><h1>Updated</h1>");
      htmlArea.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="create-draft"]')!.click());
    await flush();

    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain("This published page is not active.");
  });

  it("opens pages via owner-session claim_url with noopener/noreferrer, copies only public_url, signs out of all pages, shows data totals and rollback note, and warns with Export first on permanent delete", async () => {
    const requests: { method: string; path: string; search: string; body?: unknown }[] = [];
    const openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const createObjUrl = vi.fn(() => "blob:mock-del-export");
    const revokeObjUrl = vi.fn();
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: createObjUrl, revokeObjectURL: revokeObjUrl }));

    const activeWithData: ArtifactDTO = {
      ...ACTIVE_ARTIFACT,
      state_bytes: 18_432,
      state_key_count: 14,
      owner_state_locked: true,
    };
    const revokedWithData: ArtifactDTO = {
      ...REVOKED_BY_ADMIN,
      state_bytes: 9_216,
      state_key_count: 8,
    };

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      requests.push({ method, path: url.pathname, search: url.search, body });

      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts" && method === "GET") {
        return jsonResponse({ artifacts: [activeWithData, revokedWithData, EXPIRED_ARTIFACT], globally_paused: false });
      }
      if (url.pathname === "/api/v1/artifact-drafts" && method === "GET") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifacts/owner-session" && method === "POST") {
        return jsonResponse({
          public_url: "https://pages.example.com/s/pub_tok_1/",
          claim_url: "https://pages.example.com/s/pub_tok_1/__persona/claim?c=secret_claim_1",
          claim_expires_at: "2026-12-09T00:01:00Z",
        });
      }
      if (url.pathname === "/api/v1/artifacts/art_1/link" && method === "GET") {
        return jsonResponse({ url: "https://pages.example.com/s/pub_tok_1/" });
      }
      if (url.pathname === "/api/v1/artifacts/owner-sessions/revoke-all" && method === "POST") {
        return jsonResponse({ revoked: 3 });
      }
      if (url.pathname === "/api/v1/artifacts/art_1/versions" && method === "GET") {
        return jsonResponse({
          versions: [
            { version: 2, title: "Weekly Dashboard", network_level: "standard", allow_downloads: false, content_sha256: "a", total_bytes: 12480, file_count: 4, by_kind: "owner", created_at: "2026-12-06T12:00:00Z" },
            { version: 1, title: "Weekly Dashboard", network_level: "standard", allow_downloads: false, content_sha256: "b", total_bytes: 10000, file_count: 3, by_kind: "owner", created_at: "2026-12-01T10:00:00Z" },
          ],
        });
      }
      if (url.pathname === "/api/v1/artifacts/art_2/state/export" && method === "GET") {
        return jsonResponse({ format: "persona.artifact.state.v1", scopes: {} });
      }
      if (url.pathname === "/api/v1/artifacts/art_3/state" && method === "GET") {
        return jsonResponse({
          items: [],
          next_cursor: null,
          usage: { mine_bytes: 0, mine_keys: 0, public_read_bytes: 0, public_read_keys: 0 },
          owner_bytes: 27_648,
          limits: { max_value_bytes: 262_144, max_page_bytes: 10_485_760, max_page_keys: 5000, max_owner_bytes: 104_857_600 },
          locked: false,
        });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    // Cards display data size and read-only badge
    expect(host.querySelector('[data-artifact-data-size="art_1"]')?.textContent).toContain("18 KB");
    expect(host.textContent).toContain(t("artifacts.state_locked_badge"));

    // Open page mints owner-session and opens claim_url with noopener,noreferrer
    const openBtn = host.querySelector<HTMLButtonElement>('[data-action="open-page"][data-artifact-id="art_1"]')!;
    act(() => openBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/artifacts/owner-session" && (r.body as { artifact_id?: string }).artifact_id === "art_1")).toBe(true);
    expect(openSpy).toHaveBeenCalledWith(
      "https://pages.example.com/s/pub_tok_1/__persona/claim?c=secret_claim_1",
      "_blank",
      "noopener,noreferrer",
    );

    // Copy link copies ONLY public_url, never claim_url
    const copyBtn = host.querySelector<HTMLButtonElement>('[data-action="copy-link"][data-artifact-id="art_1"]')!;
    act(() => copyBtn.click());
    await flush();
    expect(writeText).toHaveBeenCalledWith("https://pages.example.com/s/pub_tok_1/");

    // Sign out of all pages confirms then calls revoke-all
    const revokeAllBtn = host.querySelector<HTMLButtonElement>('[data-action="revoke-all-sessions"]')!;
    act(() => revokeAllBtn.click());
    await flush();
    const confirmRevokeAll = document.body.querySelector<HTMLButtonElement>('[data-action="confirm-revoke-all-sessions"]')!;
    act(() => confirmRevokeAll.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.path === "/api/v1/artifacts/owner-sessions/revoke-all")).toBe(true);

    // Version history shows rollback note explaining saved data is not rolled back
    const versionsBtn = host.querySelector<HTMLButtonElement>('[data-action="versions"][data-artifact-id="art_1"]')!;
    act(() => versionsBtn.click());
    await flush();
    expect(host.textContent).toContain(t("artifacts.restore_hint"));

    // Data dialog opens on expired (and active/revoked) pages too
    const expiredDataBtn = host.querySelector<HTMLButtonElement>('[data-action="open-state"][data-artifact-id="art_3"]')!;
    act(() => expiredDataBtn.click());
    await flush();
    expect(document.body.querySelector('[data-artifact-state-dialog]')).not.toBeNull();
    const closeBtn = Array.from(document.body.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')).find((b) => b.textContent?.includes(t("artifacts.close")))!;
    act(() => closeBtn.click());
    await flush();

    // Permanent delete warning shows key count, size, and Export first button
    const permDelBtn = host.querySelector<HTMLButtonElement>('[data-action="permanent-delete"][data-artifact-id="art_2"]')!;
    act(() => permDelBtn.click());
    await flush();
    const warn = document.body.querySelector('[data-delete-data-warning]');
    expect(warn).not.toBeNull();
    expect(warn?.textContent).toContain("8");
    expect(warn?.textContent).toContain("9.0 KB");
    const exportFirstBtn = document.body.querySelector<HTMLButtonElement>('[data-action="export-before-delete"]')!;
    act(() => exportFirstBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "GET" && r.path === "/api/v1/artifacts/art_2/state/export" && r.search === "?scope=all")).toBe(true);
    expect(createObjUrl).toHaveBeenCalled();
  });

  it("hides Restore on revoked and expired pages and confirms before rolling back active pages (D12)", async () => {
    const requests: { method: string; path: string; body?: unknown }[] = [];
    const revokedWithHistory: ArtifactDTO = { ...REVOKED_BY_ADMIN, current_version: 2 };
    const expiredWithHistory: ArtifactDTO = { ...EXPIRED_ARTIFACT, current_version: 2 };

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      requests.push({ method, path: url.pathname, body });

      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") {
        return jsonResponse({ artifacts: [ACTIVE_ARTIFACT, revokedWithHistory, expiredWithHistory], globally_paused: false });
      }
      if (url.pathname === "/api/v1/artifact-drafts") return jsonResponse({ drafts: [] });
      if (url.pathname.endsWith("/versions")) {
        return jsonResponse({
          versions: [
            { version: 2, title: "Page", network_level: "standard", allow_downloads: false, content_sha256: "222", total_bytes: 512, file_count: 1, by_kind: "owner", created_at: "2026-12-06T12:00:00Z" },
            { version: 1, title: "Page", network_level: "standard", allow_downloads: false, content_sha256: "111", total_bytes: 400, file_count: 1, by_kind: "owner", created_at: "2026-12-01T10:00:00Z" },
          ],
        });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    // Open versions on revoked (art_2) and expired (art_3): NO Restore buttons!
    act(() => host.querySelector<HTMLButtonElement>('[data-action="versions"][data-artifact-id="art_2"]')!.click());
    act(() => host.querySelector<HTMLButtonElement>('[data-action="versions"][data-artifact-id="art_3"]')!.click());
    await flush();
    expect(host.querySelectorAll('[data-action="restore-version"]').length).toBe(0);

    // Open versions on active (art_1): Restore button appears, opens confirmation dialog, and Cancel leaves server untouched.
    act(() => host.querySelector<HTMLButtonElement>('[data-action="versions"][data-artifact-id="art_1"]')!.click());
    await flush();
    const restoreBtn = host.querySelector<HTMLButtonElement>('[data-action="restore-version"][data-version="1"]');
    expect(restoreBtn).not.toBeNull();
    act(() => restoreBtn!.click());
    await flush();

    const dialog = document.body.querySelector('[role="dialog"]');
    expect(dialog).not.toBeNull();
    expect(dialog?.textContent).toContain(t("artifacts.restore_confirm_title", { version: 1 }));
    expect(requests.some((r) => r.path.endsWith("/restore"))).toBe(false);

    const cancelBtn = Array.from(dialog!.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.includes(t("common.cancel")))!;
    act(() => cancelBtn.click());
    await flush();
    expect(document.body.querySelector('[role="dialog"]')).toBeNull();
    expect(requests.some((r) => r.path.endsWith("/restore"))).toBe(false);
  });

  it("reuses the same draft across Back -> Preview -> Publish and cleans up on Cancel (G7)", async () => {
    const draftCalls: { method: string; path: string; body?: unknown }[] = [];
    let rev = 0;

    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      if (url.pathname.startsWith("/api/v1/artifact-drafts") && method === "POST") {
        draftCalls.push({ method, path: url.pathname, body });
      }
      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") return jsonResponse({ artifacts: [], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "GET") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "POST") {
        rev += 1;
        return jsonResponse({
          draft: {
            draft_id: "drf_reused_1",
            source_kind: "owner_upload",
            allow_auto_update_opt_in: false,
            status: "pending",
            title: "Reuse Page",
            network_level: "standard",
            allow_downloads: false,
            entry_path: "index.html",
            content_sha256: `sha_rev_${rev}`,
            total_bytes: 256,
            file_count: 1,
            warnings: [],
            suggested_expiry_days: 30,
            revision: rev,
            expires_at: "2026-12-13T00:00:00Z",
            created_at: "2026-12-06T00:00:00Z",
            updated_at: "2026-12-06T00:00:00Z",
          },
          preview_url: `https://pages.example.com/p/prev_rev_${rev}/`,
        }, rev === 1 ? 201 : 200);
      }
      if (url.pathname === "/api/v1/artifact-drafts/drf_reused_1/publish" && method === "POST") {
        return jsonResponse({
          artifact: { ...ACTIVE_ARTIFACT, artifact_id: "art_reused", title: "Reuse Page", url: "https://pages.example.com/s/reused/" },
        });
      }
      if (url.pathname === "/api/v1/artifact-drafts/drf_reused_1/decline" && method === "POST") {
        return jsonResponse({ draft: { draft_id: "drf_reused_1", status: "declined", revision: rev + 1 } });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    // Open Upload & publish, pick 30 days on step 1, paste HTML, click Preview -> Back -> Preview -> Publish.
    act(() => host.querySelector<HTMLButtonElement>('[data-action="open-upload"]')!.click());
    await flush();
    expect(document.body.querySelector('[data-upload-dropzone]')).not.toBeNull();
    expect(document.body.querySelector('[data-upload-missing-hint]')?.textContent).toContain(t("artifacts.upload_missing_content_hint"));

    const htmlInput = document.body.querySelector<HTMLTextAreaElement>('[data-upload-html]')!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(htmlInput, "<!doctype html><h1>v1</h1>");
      htmlInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => document.body.querySelector<HTMLButtonElement>('[data-upload-expiry="30"]')!.click());
    await flush();
    expect(document.body.querySelector('[data-upload-missing-hint]')).toBeNull();

    // First Preview creates drf_reused_1 (no draft_id sent)
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="create-draft"]')!.click());
    await flush();
    expect((draftCalls[0]?.body as Record<string, unknown>).draft_id).toBeUndefined();
    expect((draftCalls[0]?.body as Record<string, unknown>).suggested_expiry_days).toBe(30);

    // Click Back -> edit HTML -> Preview again -> MUST pass draft_id: "drf_reused_1"
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="upload-back"]')!.click());
    await flush();
    const htmlInput2 = document.body.querySelector<HTMLTextAreaElement>('[data-upload-html]')!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(htmlInput2, "<!doctype html><h1>v1 edited</h1>");
      htmlInput2.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="create-draft"]')!.click());
    await flush();
    expect((draftCalls[1]?.body as Record<string, unknown>).draft_id).toBe("drf_reused_1");

    // Publish uses revision 2 and chosen 30-day lifetime from step 1
    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="confirm-draft-publish"]')!.click());
    await flush();
    const pubCall = draftCalls.find((c) => c.path === "/api/v1/artifact-drafts/drf_reused_1/publish");
    expect(pubCall?.body).toMatchObject({ expected_revision: 2, content_sha256: "sha_rev_2", expires_in_days: 30 });
  });

  it("supports drop zone file selection, single-step expiry, expiry-change notice on updates, and one-click publish (G5, G8)", async () => {
    const calls: { method: string; path: string; body?: unknown }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://hub.example.com");
      const method = (init?.method ?? "GET").toUpperCase();
      const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) : undefined;
      calls.push({ method, path: url.pathname, body });

      if (url.pathname === "/api/v1/artifacts/config") return jsonResponse(BASE_CONFIG);
      if (url.pathname === "/api/v1/artifacts") return jsonResponse({ artifacts: [ACTIVE_ARTIFACT], globally_paused: false });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "GET") return jsonResponse({ drafts: [] });
      if (url.pathname === "/api/v1/artifact-drafts" && method === "POST") {
        return jsonResponse({
          draft: {
            draft_id: "drf_direct_1",
            source_kind: "owner_upload",
            allow_auto_update_opt_in: false,
            target_artifact_id: "art_1",
            status: "pending",
            title: "Weekly Dashboard",
            network_level: "standard",
            allow_downloads: false,
            entry_path: "index.html",
            content_sha256: "sha_direct_1",
            total_bytes: 120,
            file_count: 1,
            warnings: [],
            suggested_expiry_days: 30,
            current_expires_at: ACTIVE_ARTIFACT.expires_at,
            revision: 1,
            expires_at: "2026-12-13T00:00:00Z",
            created_at: "2026-12-06T00:00:00Z",
            updated_at: "2026-12-06T00:00:00Z",
          },
          preview_url: "https://pages.example.com/p/direct_prev/",
        }, 201);
      }
      if (url.pathname === "/api/v1/artifact-drafts/drf_direct_1/publish" && method === "POST") {
        return jsonResponse({
          artifact: { ...ACTIVE_ARTIFACT, current_version: 3, revision: 6, url: "https://pages.example.com/s/direct_live/" },
        });
      }
      return jsonResponse({});
    }));

    act(() => root.render(<PublishedPages />));
    await flush();

    // Open "Upload new version" on art_1
    act(() => host.querySelector<HTMLButtonElement>('[data-action="upload-new-version"][data-artifact-id="art_1"]')!.click());
    await flush();

    // Step 1 shows Keep current by default with keep note
    expect(document.body.querySelector('[data-upload-expiry="keep"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(document.body.querySelector('[data-expiry-note="keep"]')).not.toBeNull();

    // Switching to 30 days shows plain "Expiry changes from ... to 30 days" notice on step 1
    act(() => document.body.querySelector<HTMLButtonElement>('[data-upload-expiry="30"]')!.click());
    await flush();
    const changeNote = document.body.querySelector('[data-expiry-note="change"]');
    expect(changeNote).not.toBeNull();
    expect(changeNote?.textContent).toContain(t("artifacts.expiry_30d"));

    // Selecting an HTML file displays the selected file card; clicking Publish publishes directly in one step!
    const htmlFile = new File(["<!doctype html><h1>Direct</h1>"], "update.html", { type: "text/html" });
    const fileInput = document.body.querySelector<HTMLInputElement>('[data-upload-file]')!;
    act(() => {
      Object.defineProperty(fileInput, "files", { configurable: true, value: [htmlFile] });
      fileInput.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
    expect(document.body.querySelector('[data-upload-selected-file]')?.textContent).toContain("update.html");

    act(() => document.body.querySelector<HTMLButtonElement>('[data-action="upload-and-publish"]')!.click());
    await flush();

    const pubCall = calls.find((c) => c.path === "/api/v1/artifact-drafts/drf_direct_1/publish");
    expect(pubCall?.body).toMatchObject({ confirmed: true, expires_in_days: 30 });
    expect(document.body.textContent).toContain("https://pages.example.com/s/direct_live/");
  });
});
