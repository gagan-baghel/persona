// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { t } from "../../i18n";
import type { FeedItem } from "../../lib/feed";
import MachineHandoffLine from "./MachineHandoffLine";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

it("keeps one collapsed summary and updates the expanded per-Agent outcomes in place", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const item: FeedItem = {
    id: "move-one", kind: "machine_handoff", at: "2026-11-29T09:00:00Z", conversation: "main",
    body: {
      source_name: "Original computer", target_name: "Backup computer", target_machine_id: "backup",
      total: 2, moved: 0, failed: 0, unconfirmed: 0, state: "pending",
      items: [
        { session_id: "a", title: "Prepare notes", state: "waiting_for_source" },
        { session_id: "b", title: "Review queue", state: "waiting_for_source" },
      ],
    },
  };

  try {
    act(() => root.render(<MachineHandoffLine item={item} />));
    const details = host.querySelector<HTMLElement>("[data-testid=machine-handoff-summary]")!;
    const header = details.querySelector<HTMLButtonElement>(":scope > button[aria-expanded]")!;
    expect(host.querySelector("details, summary")).toBeNull();
    expect(header.getAttribute("aria-expanded")).toBe("false");
    expect(header.textContent).toContain("Backup computer");
    // folded, the per-Agent outcomes are there but inert
    expect(details.querySelector("[data-handoff-state]")?.closest("[inert]")).not.toBeNull();
    act(() => header.click());
    expect(details.querySelector("[data-handoff-state=waiting_for_source]")?.textContent).toContain(t("machines-alerts.handoff_waiting"));

    act(() => root.render(<MachineHandoffLine item={{
      ...item,
      body: {
        ...item.body, state: "finished", moved: 1, failed: 1,
        items: [
          { session_id: "a", title: "Prepare notes", state: "moved", target_session_id: "new-a" },
          { session_id: "b", title: "Review queue", state: "failed", reason: "workspace_unavailable" },
        ],
      },
    }} />));
    expect(host.querySelectorAll("[data-testid=machine-handoff-summary]")).toHaveLength(1);
    expect(host.querySelector("[data-testid=machine-handoff-summary]")).toBe(details);
    expect(header.getAttribute("aria-expanded")).toBe("true");
    expect(details.querySelector("[data-handoff-state=moved] a")?.getAttribute("href")).toBe("/s/backup/new-a");
    expect(details.querySelector("[data-handoff-state=failed]")?.textContent).toContain(t("machines-alerts.handoff_workspace_unavailable"));
    expect(header.textContent).toContain(t("machines-alerts.handoff_moved_count", { count: 1, total: 2 }));
  } finally {
    act(() => root.unmount());
  }
});
