// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { GitCommit, GitStatus } from "../../lib/files";
import { t } from "../../i18n";

const live = vi.hoisted(() => ({ changed: () => {} }));
vi.mock("../../lib/use-fs-live", () => ({ useFsLive: (_mid: string, _cwd: string, _paths: string[], _git: boolean, changed: (value: { git: boolean }) => void) => { live.changed = () => changed({ git: true }); } }));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { toast } from "../../ui/atoms";
import { GitPanel } from "./GitPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Each fetch waits until the test answers it: `answer` with a 200 body, `fail` with an error status, or the abort.
type Pending = { path: string; signal?: AbortSignal | null; answer: (value: unknown) => void; fail: (status: number, error: string) => void };
let pending: Pending[];
let host: HTMLDivElement;
let root: Root;
const commit = (name: string): GitCommit => ({ hash: name, short: name, subject: name, author: "Author" });
const status = (name: string): GitStatus => ({ is_repo: true, branch: "main", head: commit(name), files: [], commits: Array.from({ length: 30 }, (_, index) => commit(`${name}-${index}`)) });
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === text || b.getAttribute("aria-label") === text || b.title === text);

beforeEach(() => {
  pending = [];
  vi.mocked(toast).mockClear();
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal(
    "fetch",
    vi.fn(
      (input: RequestInfo | URL, init?: RequestInit) =>
        new Promise<Response>((resolve, reject) => {
          init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true });
          pending.push({
            path: String(input),
            signal: init?.signal,
            answer: (value) => resolve(new Response(JSON.stringify(value))),
            fail: (code, error) => resolve(new Response(JSON.stringify({ error }), { status: code })),
          });
        }),
    ),
  );
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<GitPanel mid="computer" sid="session" cwd="/projects/demo" onClose={() => {}} />));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("GitPanel failures with a status on screen", () => {
  it("reports a failed older-commits page", async () => {
    await act(async () => pending[0]!.answer(status("head")));
    act(() => button(t("session-gitpanel.load_older_commits"))!.click());
    const page = pending.at(-1)!;
    expect(page.path).toContain("/log?");
    await act(async () => page.fail(500, "log broke"));
    expect(toast).toHaveBeenCalledWith(expect.stringMatching(/（HTTP 500: log broke）$/), "error");
    expect(host.textContent).toContain("head-0");
    expect(button(t("session-gitpanel.load_older_commits"))!.disabled).toBe(false);
  });

  it("reports a failed manual reload and keeps the shown status", async () => {
    await act(async () => pending[0]!.answer(status("head")));
    act(() => button(t("session-gitpanel.reload"))!.click());
    const read = pending.at(-1)!;
    expect(read.path).toContain("/status?");
    await act(async () => read.fail(500, "status broke"));
    expect(toast).toHaveBeenCalledWith(expect.stringMatching(/（HTTP 500: status broke）$/), "error");
    expect(host.textContent).toContain("head-0");
  });

  it("keeps a failed silent fs-live read quiet", async () => {
    await act(async () => pending[0]!.answer(status("head")));
    act(() => live.changed());
    await act(async () => pending.at(-1)!.fail(500, "status broke"));
    expect(toast).not.toHaveBeenCalled();
    expect(host.textContent).toContain("head-0");
  });

  it("reports nothing for a reload aborted by a newer read", async () => {
    await act(async () => pending[0]!.answer(status("head")));
    act(() => button(t("session-gitpanel.reload"))!.click());
    const first = pending.at(-1)!;
    await act(async () => live.changed());
    expect(first.signal?.aborted).toBe(true);
    await act(async () => pending.at(-1)!.answer(status("head")));
    expect(toast).not.toHaveBeenCalled();
  });

  it("deduplicates rapid loadMore clicks and aborts in-flight log page on repo switch", async () => {
    await act(async () => pending[0]!.answer(status("head")));
    const loadBtn = button(t("session-gitpanel.load_older_commits"))!;
    act(() => {
      loadBtn.click();
      loadBtn.click();
    });
    const logReqs = pending.filter((r) => r.path.includes("/log?"));
    expect(logReqs).toHaveLength(1);
    expect(logReqs[0]!.signal).toBeTruthy();

    // Switching cwd (even to a worktree with the same HEAD) aborts the in-flight log request.
    await act(async () => root.render(<GitPanel mid="computer" sid="session" cwd="/projects/worktree" onClose={() => {}} />));
    expect(logReqs[0]!.signal?.aborted).toBe(true);
    await act(async () => pending.at(-1)!.answer(status("head")));
    expect(toast).not.toHaveBeenCalled();
  });

  it("resets repo state on cwd switch after an fs-live tick and clears loading when cwd becomes empty", async () => {
    await act(async () => pending[0]!.answer(status("demo")));
    expect(host.textContent).toContain("demo-0");

    // Trigger an fs-live silent reload so live > 0.
    act(() => live.changed());
    await act(async () => pending.at(-1)!.answer(status("demo")));

    // Switch to another repo: old repo's commits must clear and a failed read must show an error, not stale demo status.
    act(() => root.render(<GitPanel mid="computer" sid="session" cwd="/projects/other" onClose={() => {}} />));
    expect(host.textContent).not.toContain("demo-0");
    await act(async () => pending.at(-1)!.fail(500, "other broke"));
    expect(host.textContent).toContain("other broke");
    expect(host.textContent).not.toContain("demo-0");

    // Clearing cwd stops loading instead of spinning forever.
    act(() => root.render(<GitPanel mid="computer" sid="session" cwd="" onClose={() => {}} />));
    expect(host.querySelector("[role=status]")).toBeNull();
  });

  it("aborts an in-flight DiffView manual Retry when switching between unstaged and staged", async () => {
    await act(async () =>
      pending[0]!.answer({
        ...status("head"),
        files: [{ path: "src/app.ts", index: "M", worktree: "M", added: 1, deleted: 1 }],
      }),
    );
    // Open diff view for src/app.ts (defaults to unstaged: staged=0).
    const fileBtn = [...host.querySelectorAll("button")].find((b) => b.title === "src/app.ts")!;
    act(() => fileBtn.click());
    const initialDiff = pending.at(-1)!;
    expect(initialDiff.path).toContain("/diff?");
    expect(initialDiff.path).toContain("staged=0");
    await act(async () => initialDiff.fail(500, "diff failed"));

    // Click Retry, then immediately switch to Staged before Retry resolves.
    act(() => button(t("session-gitpanel.retry"))!.click());
    const retryReq = pending.at(-1)!;
    expect(retryReq.path).toContain("staged=0");
    expect(retryReq.signal).toBeTruthy();

    act(() => button(t("session-gitpanel.staged"))!.click());
    expect(retryReq.signal?.aborted).toBe(true);
    const stagedReq = pending.at(-1)!;
    expect(stagedReq.path).toContain("staged=1");
    await act(async () => stagedReq.answer({ diff: "@@ -1 +1 @@\n-old\n+staged-line\n", truncated: false }));
    expect(host.textContent).toContain("staged-line");
  });

  it("hydrates CommitView subject and author from /show when opened via commit comment jump", async () => {
    await act(async () => root.unmount());
    root = createRoot(host);
    pending = [];
    act(() =>
      root.render(
        <GitPanel
          mid="computer"
          sid="session"
          cwd="/projects/demo"
          at={{ path: "src/app.ts", line: 1, diff: { kind: "commit", sha: "deadbeef12345678" } }}
          onClose={() => {}}
        />,
      ),
    );
    await act(async () => pending[0]!.answer(status("head")));
    const showReq = pending.at(-1)!;
    expect(showReq.path).toContain("/show?");
    const showPayload = {
      commit: {
        hash: "deadbeef12345678",
        short: "deadbee",
        subject: "Fix login timeout",
        author: "Alice",
        date: "2026-01-02T03:04:05Z",
        body: "Detailed body",
      },
      files: [{ path: "src/app.ts", index: "M", worktree: ".", added: 1, deleted: 0 }],
      diff: "diff --git a/src/app.ts b/src/app.ts\n--- a/src/app.ts\n+++ b/src/app.ts\n@@ -1 +1 @@\n-old\n+new\n",
      truncated: false,
    };
    await act(async () => showReq.answer(showPayload));
    // Commit jump opens commitFile automatically; go back to CommitView and verify metadata hydrated from /show.
    act(() => button(t("session-files-parts.back"))!.click());
    await act(async () => pending.at(-1)!.answer(showPayload));
    expect(host.textContent).toContain("Fix login timeout");
    expect(host.textContent).toContain("Alice");
  });
});
