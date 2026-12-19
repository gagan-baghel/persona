// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { Machine } from "../../lib/types";
import { GitStorageSection } from "./GitStorageSection";
import {
  buildFrozenPreviewSnapshot,
  formatSkipReason,
  GIT_STORAGE_SELECTION_LIMIT,
  stripPreviewTokens,
  summarizeReclaimOutcome,
  type GitStorageResource,
  type MachineGitStorageReport,
} from "./git-storage";
import { StoragePanel } from "./StoragePanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const GB = 1024 ** 3;
const MB = 1024 ** 2;

const hexId = (n: number) => n.toString(16).padStart(64, "0");

const json = (v: unknown, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

const click = (el: Element | null) => {
  if (!el) throw new Error("expected clickable element");
  act(() => {
    el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  });
};

const onlineMachine: Machine = { id: "devbox", name: "DevBox", online: true, os: "linux" };
const offlineMachine: Machine = { id: "offbox", name: "OfflineBox", online: false, os: "linux" };

function sampleReport(overrides?: Partial<MachineGitStorageReport>): MachineGitStorageReport {
  return {
    machine_id: "devbox",
    partial: false,
    checkout_bytes: 720 * MB,
    object_store_bytes: 1.5 * GB,
    mirror_bytes: 900 * MB,
    managed_worktrees: [
      {
        resource_id: hexId(1),
        resource_kind: "managed_worktree",
        repo_id: "org/app",
        operation_id: "op-1",
        workspace_path: "/work/task-1",
        task_id: "todo_1",
        task_title: "Refactor billing flow",
        task_status: "closed",
        task_closed_at: "2026-12-01T10:00:00Z",
        path: "/work/task-1/app",
        object_store_id: hexId(10),
        estimated_bytes: 420 * MB,
        size_partial: false,
        can_reclaim: true,
      },
      {
        resource_id: hexId(2),
        resource_kind: "managed_worktree",
        repo_id: "org/app",
        operation_id: "op-2",
        workspace_path: "/work/task-2",
        task_id: "todo_2",
        task_title: "Active feature work",
        task_status: "open",
        path: "/work/task-2/app",
        object_store_id: hexId(10),
        estimated_bytes: 300 * MB,
        size_partial: true,
        can_reclaim: false,
        skip_reason: "dirty_files",
      },
      {
        resource_id: hexId(3),
        resource_kind: "unknown_worktree",
        repo_id: "org/app",
        path: "/work/legacy-manual-checkout",
        object_store_id: hexId(10),
        estimated_bytes: 0,
        can_reclaim: false,
        skip_reason: "unknown_ownership",
      },
    ],
    workspace_object_stores: [
      {
        resource_id: hexId(10),
        resource_kind: "shared_store",
        repo_id: "org/app",
        path: "/home/dev/.persona/task-workspaces/stores/org-app.git",
        estimated_bytes: 1.4 * GB,
        can_reclaim: false,
        skip_reason: "registered_worktrees",
        active_worktrees: 2,
        retained_refs: "present",
        retained_objects: "present",
      },
      {
        resource_id: hexId(11),
        resource_kind: "private_store",
        repo_id: "org/legacy",
        path: "/home/dev/.persona/task-workspaces/private/legacy.git",
        estimated_bytes: 100 * MB,
        can_reclaim: true,
        active_worktrees: 0,
        retained_refs: "absent",
        retained_objects: "absent",
      },
    ],
    repo_mirrors: [
      {
        resource_id: hexId(20),
        resource_kind: "repo_mirror",
        repo_id: "org/app",
        path: "/home/dev/.persona/repo-mirrors/org-app.git",
        estimated_bytes: 900 * MB,
        can_reclaim: true,
        mirror_presence: "present",
        mirror_default_ref: "refs/heads/main",
        mirror_last_synced_at: "2026-12-08T10:00:00Z",
        mirror_config: {
          machine_id: "devbox",
          repo_id: "org/app",
          enabled: true,
          auto_sync: true,
          sync_interval_minutes: 30,
          disk_bytes: 900 * MB,
          consecutive_failures: 0,
        },
      },
    ],
    ...overrides,
  };
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("git-storage pure helpers", () => {
  it("maps known skip reasons and falls back cleanly for unknown future codes", () => {
    expect(formatSkipReason("dirty_files")).not.toContain("dirty_files");
    expect(formatSkipReason("unknown_ownership")).not.toContain("unknown_ownership");
    expect(formatSkipReason("unpushed_commits")).not.toContain("unpushed_commits");
    expect(formatSkipReason("future_reason_xyz")).toContain("future_reason_xyz");
    expect(formatSkipReason("")).toBe("");
  });

  it("summarizes measured vs unmeasured freed bytes and container removals honestly", () => {
    const summary = summarizeReclaimOutcome([
      {
        resource_id: hexId(1),
        resource_kind: "managed_worktree",
        estimated_bytes: 400 * MB,
        removed: true,
        freed_bytes: null,
        container_removed: true,
        container_freed_bytes: null,
      },
      {
        resource_id: hexId(2),
        resource_kind: "repo_mirror",
        estimated_bytes: 200 * MB,
        removed: false,
        skip_reason: "busy",
        freed_bytes: null,
      },
    ]);
    expect(summary.removedCount).toBe(1);
    expect(summary.skippedCount).toBe(1);
    expect(summary.hasAnyMeasured).toBe(false);
    expect(summary.hasUnmeasuredRemoved).toBe(true);
    expect(summary.containerRemovedCount).toBe(1);
  });

  it("strips preview tokens and mirror_action from all resource groups", () => {
    const report = sampleReport();
    report.managed_worktrees[0].preview_token = "tok-1";
    report.repo_mirrors[0].preview_token = "tok-20";
    report.repo_mirrors[0].mirror_action = "cache_deleted";
    const stripped = stripPreviewTokens(report);
    expect(stripped.managed_worktrees[0].preview_token).toBeUndefined();
    expect(stripped.repo_mirrors[0].preview_token).toBeUndefined();
    expect(stripped.repo_mirrors[0].mirror_action).toBeUndefined();
  });

  it("separates ready items from dropped items when building frozen preview snapshot", () => {
    const prev = sampleReport();
    const fresh = sampleReport();
    fresh.managed_worktrees[0].preview_token = "tok-1";
    fresh.repo_mirrors[0].can_reclaim = false;
    fresh.repo_mirrors[0].skip_reason = "busy";

    const snapshot = buildFrozenPreviewSnapshot(
      "devbox",
      new Set([hexId(1), hexId(20), hexId(99)]),
      prev,
      fresh,
      "cache_deleted",
    );
    expect(snapshot.readyItems.map((i) => i.resource_id)).toEqual([hexId(1)]);
    expect(snapshot.droppedItems.map((i) => ({ id: i.resource_id, reason: i.skip_reason }))).toEqual([
      { id: hexId(20), reason: "busy" },
      { id: hexId(99), reason: "missing" },
    ]);
  });
});

describe("GitStorageSection", () => {
  it("loads on demand, separates three volume totals, and marks unmanaged & partial items", async () => {
    const calls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL) => {
        const url = String(input);
        calls.push(url);
        if (url === "/api/v1/machines/devbox/storage/git") {
          return Promise.resolve(json(sampleReport({ partial: true })));
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<GitStorageSection machine={onlineMachine} />));
    await flush();

    // Strictly on-demand: zero network requests before clicking Inspect.
    expect(calls).toEqual([]);
    expect(host.querySelector('[data-testid="storage-git-idle"]')).not.toBeNull();

    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    expect(calls).toEqual(["/api/v1/machines/devbox/storage/git"]);
    expect(host.querySelector('[data-testid="storage-git-partial"]')).not.toBeNull();
    expect(host.querySelector('[data-git-summary="checkouts"]')?.textContent).toContain("720 MB");
    expect(host.querySelector('[data-git-summary="stores"]')?.textContent).toContain("1.50 GB");
    expect(host.querySelector('[data-git-summary="mirrors"]')?.textContent).toContain("900 MB");

    // Reclaimable items have checkboxes; non-reclaimable & unknown_worktree do not.
    expect(host.querySelector(`[data-git-checkbox="${hexId(1)}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-git-checkbox="${hexId(2)}"]`)).toBeNull();
    expect(host.querySelector(`[data-git-checkbox="${hexId(3)}"]`)).toBeNull();
    expect(host.querySelector(`[data-git-resource="${hexId(3)}"] [data-git-unmanaged]`)).not.toBeNull();
    expect(host.querySelector(`[data-git-resource="${hexId(2)}"] [data-git-size-partial]`)).not.toBeNull();
    expect(host.querySelector(`[data-git-skip-reason="dirty_files"]`)).not.toBeNull();
    expect(host.querySelector(`[data-git-skip-reason="registered_worktrees"]`)).not.toBeNull();
  });

  it("enforces dry-run preview before confirm and renders per-item removal outcomes including null freed_bytes", async () => {
    const reclaimBodies: unknown[] = [];
    let gitGetCount = 0;
    const onReclaimed = vi.fn();

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v1/machines/devbox/storage/git") {
          gitGetCount++;
          return Promise.resolve(json(sampleReport()));
        }
        if (url === "/api/v1/machines/devbox/storage/reclaim" && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as Record<string, unknown>;
          reclaimBodies.push(body);
          if (body.dry_run) {
            const preview = sampleReport();
            preview.managed_worktrees[0].preview_token = "tok-wt-1";
            // Private store became busy during preview -> must appear in dropped list.
            preview.workspace_object_stores[1].can_reclaim = false;
            preview.workspace_object_stores[1].skip_reason = "operation_busy";
            preview.repo_mirrors[0].preview_token = "tok-mirror-20";
            preview.repo_mirrors[0].mirror_action = "cache_deleted";
            return Promise.resolve(json(preview));
          }
          return Promise.resolve(
            json({
              machine_id: "devbox",
              items: [
                {
                  resource_id: hexId(1),
                  resource_kind: "managed_worktree",
                  estimated_bytes: 420 * MB,
                  removed: true,
                  freed_bytes: null,
                  object_store_presence: "present",
                  container_removed: true,
                  container_freed_bytes: 4 * MB,
                },
                {
                  resource_id: hexId(20),
                  resource_kind: "repo_mirror",
                  estimated_bytes: 900 * MB,
                  removed: true,
                  freed_bytes: 880 * MB,
                  mirror_action: "cache_deleted",
                },
              ],
            }),
          );
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<GitStorageSection machine={onlineMachine} onReclaimed={onReclaimed} />));
    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    // Check managed worktree, private store, and mirror.
    click(host.querySelector(`[data-git-checkbox="${hexId(1)}"]`));
    click(host.querySelector(`[data-git-checkbox="${hexId(11)}"]`));
    click(host.querySelector(`[data-git-checkbox="${hexId(20)}"]`));
    await flush();

    // Preview cleanup
    click(host.querySelector('[data-testid="storage-git-preview"]'));
    await flush();

    expect(reclaimBodies).toEqual([{ dry_run: true, mirror_action: "cache_deleted" }]);
    expect(document.body.querySelector(`[data-git-preview-item="${hexId(1)}"]`)).not.toBeNull();
    expect(document.body.querySelector(`[data-git-preview-item="${hexId(20)}"]`)).not.toBeNull();
    expect(document.body.querySelector(`[data-git-dropped-item="${hexId(11)}"]`)).not.toBeNull();

    // Confirm deletion
    click(document.body.querySelector('[data-testid="storage-git-confirm"]'));
    await flush();

    // Confirm payload must omit mirror_action and dry_run, and include exact frozen tokens.
    expect(reclaimBodies[1]).toEqual({
      confirm: true,
      selections: [
        { resource_id: hexId(1), preview_token: "tok-wt-1" },
        { resource_id: hexId(20), preview_token: "tok-mirror-20" },
      ],
    });
    expect(Object.keys(reclaimBodies[1] as Record<string, unknown>).sort()).toEqual([
      "confirm",
      "selections",
    ]);

    expect(onReclaimed).toHaveBeenCalledTimes(1);
    expect(gitGetCount).toBe(2); // Initial load + post-reclaim refresh
    const resultEl = host.querySelector('[data-testid="storage-git-result"]');
    expect(resultEl).not.toBeNull();
    expect(resultEl?.textContent).toContain(t("machines-storage.git_result_freed_unmeasured"));
    expect(resultEl?.textContent).toContain(t("machines-storage.git_result_store_retained"));
    expect(resultEl?.textContent).toContain(
      t("machines-storage.git_result_container_removed_freed", { size: "4.00 MB" }),
    );
    expect(resultEl?.textContent).toContain("880 MB");
  });

  it("re-previews when switching mirror cleanup mode and never reuses stale preview tokens across modes", async () => {
    const reclaimBodies: Array<Record<string, unknown>> = [];

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v1/machines/devbox/storage/git") {
          return Promise.resolve(json(sampleReport()));
        }
        if (url === "/api/v1/machines/devbox/storage/reclaim" && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as Record<string, unknown>;
          reclaimBodies.push(body);
          if (body.dry_run) {
            const action = body.mirror_action === "disabled" ? "disabled" : "cache_deleted";
            const preview = sampleReport();
            preview.repo_mirrors[0].preview_token = `tok-${action}`;
            preview.repo_mirrors[0].mirror_action = action;
            return Promise.resolve(json(preview));
          }
          return Promise.resolve(
            json({
              machine_id: "devbox",
              items: [
                {
                  resource_id: hexId(20),
                  resource_kind: "repo_mirror",
                  estimated_bytes: 900 * MB,
                  removed: true,
                  freed_bytes: 900 * MB,
                  mirror_action: "disabled",
                },
              ],
            }),
          );
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<GitStorageSection machine={onlineMachine} />));
    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    // Select mirror and open preview (defaults to cache_deleted)
    click(host.querySelector(`[data-git-checkbox="${hexId(20)}"]`));
    click(host.querySelector('[data-testid="storage-git-preview"]'));
    await flush();

    expect(reclaimBodies).toEqual([{ dry_run: true, mirror_action: "cache_deleted" }]);

    // Switch mirror mode inside the dialog to "disabled" -> must re-preview with mirror_action: "disabled"
    click(
      document.body.querySelector(
        '[data-testid="storage-git-dialog-mirror-mode"] [data-mirror-mode-option="disabled"]',
      ),
    );
    await flush();

    expect(reclaimBodies).toEqual([
      { dry_run: true, mirror_action: "cache_deleted" },
      { dry_run: true, mirror_action: "disabled" },
    ]);

    // Confirm must send the token issued for "disabled", never "tok-cache_deleted"
    click(document.body.querySelector('[data-testid="storage-git-confirm"]'));
    await flush();

    expect(reclaimBodies[2]).toEqual({
      confirm: true,
      selections: [{ resource_id: hexId(20), preview_token: "tok-disabled" }],
    });
  });

  it("handles 409 storage_preview_changed without silently retrying and offers one-click preview refresh", async () => {
    let previewSeq = 0;
    let confirmSeq = 0;
    const confirmTokens: string[] = [];

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v1/machines/devbox/storage/git") {
          return Promise.resolve(json(sampleReport()));
        }
        if (url === "/api/v1/machines/devbox/storage/reclaim" && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as {
            dry_run?: boolean;
            confirm?: boolean;
            selections?: Array<{ resource_id: string; preview_token: string }>;
          };
          if (body.dry_run) {
            previewSeq++;
            const preview = sampleReport();
            preview.managed_worktrees[0].preview_token = `tok-v${previewSeq}`;
            return Promise.resolve(json(preview));
          }
          confirmSeq++;
          confirmTokens.push(body.selections?.[0]?.preview_token ?? "");
          if (confirmSeq === 1) {
            return Promise.resolve(
              json({ error: "preview changed", code: "storage_preview_changed" }, 409),
            );
          }
          return Promise.resolve(
            json({
              machine_id: "devbox",
              items: [
                {
                  resource_id: hexId(1),
                  resource_kind: "managed_worktree",
                  estimated_bytes: 420 * MB,
                  removed: true,
                  freed_bytes: 400 * MB,
                },
              ],
            }),
          );
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<GitStorageSection machine={onlineMachine} />));
    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    click(host.querySelector(`[data-git-checkbox="${hexId(1)}"]`));
    click(host.querySelector('[data-testid="storage-git-preview"]'));
    await flush();

    // First confirm hits 409 storage_preview_changed
    click(document.body.querySelector('[data-testid="storage-git-confirm"]'));
    await flush();

    expect(confirmSeq).toBe(1);
    expect(document.body.querySelector('[data-testid="storage-git-conflict"]')).not.toBeNull();
    const confirmBtn = document.body.querySelector<HTMLButtonElement>(
      '[data-testid="storage-git-confirm"]',
    );
    expect(confirmBtn?.disabled).toBe(true);

    // One-click Refresh preview mints tok-v2 and re-enables confirm
    click(document.body.querySelector('[data-testid="storage-git-refresh-preview"]'));
    await flush();

    expect(document.body.querySelector('[data-testid="storage-git-conflict"]')).toBeNull();
    expect(confirmBtn?.disabled).toBe(false);

    // Second explicit confirm succeeds with tok-v2
    click(document.body.querySelector('[data-testid="storage-git-confirm"]'));
    await flush();

    expect(confirmTokens).toEqual(["tok-v1", "tok-v2"]);
    expect(host.querySelector('[data-testid="storage-git-result"]')).not.toBeNull();
  });

  it("enforces the 24-item selection cap and disables extra unchecked checkboxes", async () => {
    const many: GitStorageResource[] = Array.from({ length: 26 }, (_, idx) => ({
      resource_id: hexId(idx + 1),
      resource_kind: "managed_worktree",
      repo_id: "org/app",
      task_title: `Closed task ${idx + 1}`,
      task_status: "closed",
      path: `/work/task-${idx + 1}`,
      estimated_bytes: 10 * MB,
      can_reclaim: true,
    }));

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL) => {
        if (String(input) === "/api/v1/machines/devbox/storage/git") {
          return Promise.resolve(
            json(
              sampleReport({
                managed_worktrees: many,
                workspace_object_stores: [],
                repo_mirrors: [],
                checkout_bytes: 260 * MB,
                object_store_bytes: 0,
                mirror_bytes: 0,
              }),
            ),
          );
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<GitStorageSection machine={onlineMachine} />));
    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    click(host.querySelector('[data-testid="storage-git-select-reclaimable"]'));
    await flush();

    const checked = host.querySelectorAll<HTMLInputElement>('[data-git-checkbox]:checked');
    expect(checked).toHaveLength(GIT_STORAGE_SELECTION_LIMIT);
    expect(host.querySelector('[data-testid="storage-git-limit-notice"]')).not.toBeNull();
    const extra = host.querySelector<HTMLInputElement>(`[data-git-checkbox="${hexId(25)}"]`);
    expect(extra?.checked).toBe(false);
    expect(extra?.disabled).toBe(true);
  });

  it("degrades gracefully on 404/405 without disturbing mounts or hotspots in StoragePanel", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL) => {
        const url = String(input);
        if (url === "/api/v1/machines/devbox/storage") {
          return Promise.resolve(
            json({
              machine_id: "devbox",
              at: 1000,
              os: "linux",
              supported: true,
              collected_ms: 1,
              mounts: [
                {
                  mount: "/",
                  used_bytes: 20 * GB,
                  avail_bytes: 80 * GB,
                  total_bytes: 100 * GB,
                  used_percent: 20,
                },
              ],
            }),
          );
        }
        if (url === "/api/v1/machines/devbox/storage/git") {
          return Promise.resolve(json({ error: "not found" }, 404));
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<StoragePanel machines={[onlineMachine]} />));
    await flush();

    expect(host.querySelector('[data-mount="/"]')).not.toBeNull();
    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    expect(host.querySelector('[data-testid="storage-git-unsupported"]')).not.toBeNull();
    expect(host.querySelector('[data-mount="/"]')).not.toBeNull();
  });

  it("shows unavailable banner alongside saved mirrors for an offline computer", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL) => {
        if (String(input) === "/api/v1/machines/offbox/storage/git") {
          return Promise.resolve(
            json({
              machine_id: "offbox",
              partial: true,
              unavailable: "node_unavailable",
              managed_worktrees: [],
              workspace_object_stores: [],
              repo_mirrors: [
                {
                  resource_id: hexId(50),
                  resource_kind: "repo_mirror",
                  repo_id: "org/app",
                  estimated_bytes: 0,
                  can_reclaim: false,
                  skip_reason: "node_unavailable",
                  mirror_config: {
                    machine_id: "offbox",
                    repo_id: "org/app",
                    enabled: true,
                    auto_sync: false,
                    sync_interval_minutes: 30,
                    disk_bytes: 500 * MB,
                    consecutive_failures: 0,
                  },
                },
              ],
              checkout_bytes: 0,
              object_store_bytes: 0,
              mirror_bytes: 0,
            }),
          );
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    act(() => root.render(<GitStorageSection machine={offlineMachine} />));
    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    expect(host.querySelector('[data-testid="storage-git-unavailable"]')).not.toBeNull();
    expect(host.querySelector(`[data-git-resource="${hexId(50)}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-git-checkbox="${hexId(50)}"]`)).toBeNull();
  });

  it("aborts in-flight Git inventory requests and resets state when switching machines", async () => {
    let signal: AbortSignal | undefined;
    let resolveAlpha!: (res: Response) => void;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) === "/api/v1/machines/alpha/storage/git") {
          signal = init?.signal ?? undefined;
          return new Promise<Response>((resolve) => {
            resolveAlpha = resolve;
          });
        }
        return Promise.resolve(json({ error: "unexpected" }, 500));
      }),
    );

    const alpha: Machine = { id: "alpha", name: "Alpha", online: true, os: "linux" };
    const beta: Machine = { id: "beta", name: "Beta", online: true, os: "linux" };

    act(() => root.render(<GitStorageSection machine={alpha} />));
    click(host.querySelector('[data-testid="storage-git-scan"]'));
    await flush();

    expect(signal?.aborted).toBe(false);

    act(() => root.render(<GitStorageSection machine={beta} />));
    await flush();

    expect(signal?.aborted).toBe(true);
    resolveAlpha(json(sampleReport({ machine_id: "alpha" })));
    await flush();

    expect(host.querySelector('[data-testid="storage-git-idle"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="storage-git-results"]')).toBeNull();
  });
});
