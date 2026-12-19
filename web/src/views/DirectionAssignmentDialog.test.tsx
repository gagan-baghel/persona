// @vitest-environment jsdom
// Tests for the unified 3-state Direction assignment dialog (#32533):
// - Non-direction conversation: Standalone chat / File under existing direction (with search) / Standalone direction (with confirmation copy)
// - Active direction: status card, quick Direction details navigation, inline-confirmed End direction keeping pin state intact
// - Failure handling keeps dialog open with inline alert
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import type { DirectionFilingTarget } from "../lib/direction-sessions";
import type { Direction } from "../lib/direction-tree";
import type { Route } from "../lib/router";
import type { Session } from "../lib/types";
import type { ToastAction } from "../ui/atoms";
import { DirectionAssignmentDialog } from "./DirectionAssignmentDialog";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const DIRECTIONS: Direction[] = [
  { id: "lead-a", name: "Release Rollout", counts: { working: 1, needs_you: 0, stuck: 0, review: 0 }, running: true, tasks: [] },
  { id: "lead-b", name: "Design Polish", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
  { id: "lead-c", name: "Customer Ops", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
  { id: "lead-d", name: "Infra Migration", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
];

const SESSION: Session = {
  machine_id: "hub",
  session_id: "conv-1",
  title: "Q4 Planning Notes",
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
};

beforeEach(async () => {
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  await initI18n("zh-Hans");
});

describe("DirectionAssignmentDialog (#32533)", () => {
  it("renders all 3 mutually-exclusive states for a standalone chat and files under a searched direction", async () => {
    const fileCalls: Array<{ mid: string; sid: string; target: DirectionFilingTarget }> = [];
    const notices: Array<{ message: string; tone: string; action?: ToastAction }> = [];
    const onClose = vi.fn();
    const onRefresh = vi.fn();
    const onFile = vi.fn(async (mid: string, sid: string, target: DirectionFilingTarget) => {
      fileCalls.push({ mid, sid, target });
      return { direction: target, previous: null, changed: true };
    });

    act(() => {
      root.render(
        <DirectionAssignmentDialog
          open
          session={SESSION}
          leader={false}
          directions={DIRECTIONS}
          currentDirectionId={null}
          canFile
          onClose={onClose}
          onFile={onFile}
          onRefresh={onRefresh}
          onNotify={(message, tone, action) => notices.push({ message, tone, action })}
        />,
      );
    });
    await flush();

    const standaloneRadio = document.querySelector<HTMLButtonElement>('[data-direction-mode="standalone"]')!;
    const filedRadio = document.querySelector<HTMLButtonElement>('[data-direction-mode="filed"]')!;
    const dirRadio = document.querySelector<HTMLButtonElement>('[data-direction-mode="direction"]')!;
    const submitBtn = () => document.querySelector<HTMLButtonElement>('[data-direction-assign-submit]')!;

    expect(standaloneRadio.getAttribute("aria-checked")).toBe("true");
    expect(filedRadio.getAttribute("aria-checked")).toBe("false");
    expect(dirRadio.getAttribute("aria-checked")).toBe("false");
    expect(submitBtn().disabled).toBe(true);

    // Switch to "File under a direction"
    act(() => { filedRadio.click(); });
    await flush();
    expect(filedRadio.getAttribute("aria-checked")).toBe("true");
    expect(document.body.textContent).toContain(t("direction-sessions.assign_filed_desc"));

    // Filter via search field (rendered when > 3 directions)
    const searchInput = document.querySelector<HTMLInputElement>('[data-direction-assignment-dialog] input')!;
    expect(searchInput).not.toBeNull();
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(searchInput, "Infra");
      searchInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    const options = [...document.querySelectorAll<HTMLButtonElement>('[data-direction-option]')];
    expect(options.map((el) => el.getAttribute("data-direction-option"))).toEqual(["lead-d"]);

    act(() => { options[0].click(); });
    await flush();
    expect(submitBtn().disabled).toBe(false);

    await act(async () => {
      submitBtn().click();
      await Promise.resolve();
    });
    await flush();

    expect(fileCalls).toEqual([{ mid: "hub", sid: "conv-1", target: "lead-d" }]);
    expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(notices[0]?.tone).toBe("ok");
  });

  it("removes a filed conversation back to Standalone chat", async () => {
    const fileCalls: DirectionFilingTarget[] = [];
    const onClose = vi.fn();
    const onFile = vi.fn(async (_mid: string, _sid: string, target: DirectionFilingTarget) => {
      fileCalls.push(target);
      return { direction: target, previous: "lead-a", changed: true };
    });

    act(() => {
      root.render(
        <DirectionAssignmentDialog
          open
          session={SESSION}
          leader={false}
          directions={DIRECTIONS}
          currentDirectionId="lead-a"
          canFile
          onClose={onClose}
          onFile={onFile}
          onRefresh={() => {}}
          onNotify={() => {}}
        />,
      );
    });
    await flush();

    expect(document.querySelector('[data-direction-mode="filed"]')?.getAttribute("aria-checked")).toBe("true");
    act(() => { document.querySelector<HTMLButtonElement>('[data-direction-mode="standalone"]')!.click(); });
    await flush();

    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-direction-assign-submit]')!.click();
      await Promise.resolve();
    });
    await flush();

    expect(fileCalls).toEqual([""]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("promotes a chat to a Standalone direction with confirmation copy via onLead(session, true)", async () => {
    const leadCalls: Array<[string, boolean]> = [];
    const notices: Array<{ message: string; tone: string }> = [];
    const onClose = vi.fn();
    const onRefresh = vi.fn();

    act(() => {
      root.render(
        <DirectionAssignmentDialog
          open
          session={SESSION}
          leader={false}
          directions={DIRECTIONS}
          currentDirectionId={null}
          canFile
          onClose={onClose}
          onLead={async (s, on) => { leadCalls.push([s.session_id, on]); }}
          onRefresh={onRefresh}
          onNotify={(message, tone) => notices.push({ message, tone })}
        />,
      );
    });
    await flush();

    act(() => { document.querySelector<HTMLButtonElement>('[data-direction-mode="direction"]')!.click(); });
    await flush();

    const confirmCopy = document.querySelector('[data-direction-confirm-copy]');
    expect(confirmCopy?.textContent).toContain(t("direction-sessions.assign_direction_confirm_detail"));
    const submit = document.querySelector<HTMLButtonElement>('[data-direction-assign-submit]')!;
    expect(submit.textContent).toBe(t("direction-sessions.assign_make_action"));
    expect(submit.disabled).toBe(false);

    await act(async () => {
      submit.click();
      await Promise.resolve();
    });
    await flush();

    expect(leadCalls).toEqual([["conv-1", true]]);
    expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(notices[0]?.tone).toBe("ok");
  });

  it("manages an active direction with Direction details navigation and inline-confirmed End direction without unpinning", async () => {
    const navigated: Route[] = [];
    const leadCalls: Array<[string, boolean]> = [];
    const onClose = vi.fn();
    const onRefresh = vi.fn();

    act(() => {
      root.render(
        <DirectionAssignmentDialog
          open
          session={{ ...SESSION, session_id: "lead-a", title: "Release Rollout" }}
          leader
          directions={DIRECTIONS}
          currentDirectionId={null}
          canFile={false}
          onClose={onClose}
          onNavigate={(r) => navigated.push(r)}
          onLead={async (s, on) => { leadCalls.push([s.session_id, on]); }}
          onRefresh={onRefresh}
          onNotify={() => {}}
        />,
      );
    });
    await flush();

    expect(document.querySelector('[data-direction-active-card]')?.textContent).toContain(t("direction-sessions.assign_active_title"));

    // Quick access to Direction details
    act(() => { document.querySelector<HTMLButtonElement>('[data-direction-open-details]')!.click(); });
    expect(navigated).toEqual([{ name: "todos", direction: "lead-a", manager: undefined }]);
    expect(onClose).toHaveBeenCalledTimes(1);

    // Inline confirmation for End direction…
    onClose.mockClear();
    act(() => { document.querySelector<HTMLButtonElement>('[data-direction-end-trigger]')!.click(); });
    await flush();
    expect(leadCalls).toEqual([]);
    expect(document.querySelector('[data-direction-end-confirm-panel]')?.textContent).toContain(
      t("direction-sessions.assign_end_confirm_detail"),
    );

    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-direction-end-confirm]')!.click();
      await Promise.resolve();
    });
    await flush();

    expect(leadCalls).toEqual([["lead-a", false]]);
    expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("keeps dialog open and shows alert when makeDirection fails", async () => {
    const onClose = vi.fn();
    act(() => {
      root.render(
        <DirectionAssignmentDialog
          open
          session={SESSION}
          leader={false}
          directions={DIRECTIONS}
          currentDirectionId={null}
          canFile
          onClose={onClose}
          onLead={async () => { throw new Error("at most 20 directions"); }}
          onRefresh={() => {}}
          onNotify={() => {}}
        />,
      );
    });
    await flush();

    act(() => { document.querySelector<HTMLButtonElement>('[data-direction-mode="direction"]')!.click(); });
    await flush();
    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-direction-assign-submit]')!.click();
      await Promise.resolve();
    });
    await flush();

    expect(onClose).not.toHaveBeenCalled();
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("at most 20 directions");
  });
});
