// @vitest-environment jsdom
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

afterEach(async () => {
  const { initI18n } = await import("../../i18n");
  await initI18n("zh-Hans");
  document.body.replaceChildren();
});

it("updates the effort pill when a late catalog arrives without reopening it or changing props", async () => {
  vi.resetModules();
  const React = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { initI18n } = await import("../../i18n");
  const { ModelPill } = await import("./ModelPill");

  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const current = { engine: "codex", provider: "codex", model: "GPT-6 Luna", effort: "medium" };
  try {
    await act(async () => {
      root.render(React.createElement(ModelPill, { current }));
    });
    expect(host.querySelector("[data-pill-effort]")?.textContent).toBe("lib-session-actions.effort_medium");

    await act(async () => {
      await initI18n("en");
    });

    // No click, panel opening or prop change: the catalog notification itself must redraw the pill.
    expect(host.querySelector("[data-pill-effort]")?.textContent).toBe("Medium");
    expect(host.textContent).not.toContain("lib-session-actions.");
  } finally {
    await act(async () => root.unmount());
  }
});
