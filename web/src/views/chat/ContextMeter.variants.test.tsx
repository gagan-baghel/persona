// @vitest-environment jsdom
// Visual variants (`bar`, `ring`, `percent`) of ContextMeter (#28869 Phase 11-5): verifies shared usage/threshold
// calculation, accessible names, non-color high/critical cues, unknown-window token fallback, empty-usage omission,
// insights popover parity, visible anchors, and reduced-motion CSS contract.
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";
import type { ContextMeterPopoverProps, ContextMeterProps } from "./ContextMeter";
const { ContextMeter } = await import("./ContextMeter");
const { t } = await import("../../i18n");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const baseSession: Session = {
  machine_id: "example-machine",
  session_id: "example-session",
  title: "Session",
  cwd: "/workspace/example",
  status: "idle",
  agent: "claude",
  context_tokens: 74_000,
  context_window: 200_000,
};

const sampleItems: Item[] = [
  { id: "a1", seq: 1, role: "assistant", kind: "text", usage: [{ in: 2500, out: 1500 }] },
];

let host: HTMLDivElement;
let root: Root;

const mount = async (props: Partial<ContextMeterProps> = {}) => {
  await act(async () => {
    root.render(<ContextMeter session={baseSession} {...props} />);
  });
};

const trigger = () => host.querySelector<HTMLButtonElement>('button[data-ui-placement="core/composer.context-meter"]');

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("ContextMeter visual variants (bar / ring / percent)", () => {
  it("keeps default rendering identical to explicit variant='bar'", async () => {
    await mount();
    const defaultHtml = host.innerHTML;

    await mount({ variant: "bar" });
    expect(host.innerHTML).toBe(defaultHtml);
    expect(trigger()?.getAttribute("data-context-variant")).toBe("bar");
    expect(trigger()?.getAttribute("data-context-tier")).toBe("ok");
    expect(host.querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")).toBe("37");
    expect(trigger()?.textContent).toBe(t("context.meter_share", { tokens: "74K", percent: 37 }));
  });

  it("renders a crisp SVG progress ring + percentage for variant='ring'", async () => {
    await mount({ variant: "ring" });
    const btn = trigger()!;
    expect(btn).not.toBeNull();
    expect(btn.getAttribute("data-context-variant")).toBe("ring");
    expect(btn.getAttribute("data-context-tier")).toBe("ok");
    expect(btn.getAttribute("aria-label")).toBe(t("context.summary", { used: 37, left: 63 }));
    expect(btn.getAttribute("aria-description")).toBe(t("context.hint_ok"));
    expect(btn.textContent).toBe("37%");

    const progress = btn.querySelector('[role="progressbar"]')!;
    expect(progress).not.toBeNull();
    expect(progress.getAttribute("aria-valuenow")).toBe("37");
    expect(progress.getAttribute("aria-valuemin")).toBe("0");
    expect(progress.getAttribute("aria-valuemax")).toBe("100");
    expect(progress.getAttribute("aria-label")).toBe(btn.getAttribute("aria-label"));

    const svg = btn.querySelector("svg.context-meter-ring-svg")!;
    expect(svg).not.toBeNull();
    const arc = svg.querySelector("circle.context-meter-ring-arc")!;
    const dashArray = Number(arc.getAttribute("stroke-dasharray"));
    const dashOffset = Number(arc.getAttribute("stroke-dashoffset"));
    expect(dashArray).toBeGreaterThan(40);
    expect(dashOffset).toBeCloseTo(dashArray * (1 - 0.37), 3);
    expect(arc.getAttribute("stroke-opacity")).toBe("1");
    expect(btn.querySelector("[data-context-alert]")).toBeNull();
  });

  it("handles 0% and 100% ring boundaries cleanly without stray arc caps", async () => {
    await mount({ variant: "ring", session: { ...baseSession, context_tokens: 10, context_window: 200_000 } });
    let arc = host.querySelector("circle.context-meter-ring-arc")!;
    expect(trigger()?.textContent).toBe("0%");
    expect(arc.getAttribute("stroke-opacity")).toBe("0");

    await mount({ variant: "ring", session: { ...baseSession, context_tokens: 200_000, context_window: 200_000 } });
    arc = host.querySelector("circle.context-meter-ring-arc")!;
    expect(trigger()?.textContent).toBe("100%");
    expect(Number(arc.getAttribute("stroke-dashoffset"))).toBeCloseTo(0, 5);
    expect(arc.getAttribute("stroke-opacity")).toBe("1");
    expect(trigger()?.querySelector('[data-context-alert="danger"]')).not.toBeNull();
  });

  it("renders a minimal standalone percentage badge for variant='percent'", async () => {
    await mount({ variant: "percent" });
    const btn = trigger()!;
    expect(btn).not.toBeNull();
    expect(btn.getAttribute("data-context-variant")).toBe("percent");
    expect(btn.getAttribute("data-context-tier")).toBe("ok");
    expect(btn.getAttribute("aria-label")).toBe(t("context.summary", { used: 37, left: 63 }));
    expect(btn.getAttribute("aria-description")).toBe(t("context.hint_ok"));
    expect(btn.textContent).toBe("37%");
    expect(btn.querySelector("svg")).toBeNull();
    expect(btn.querySelector('[role="progressbar"]')).toBeNull();
    expect(btn.querySelector("[data-context-alert]")).toBeNull();
  });

  it("shares identical accessible names and tooltips across bar, ring, and percent", async () => {
    const snapshots: Array<{ label: string | null; desc: string | null; title: string | null }> = [];
    for (const variant of ["bar", "ring", "percent"] as const) {
      await mount({ variant });
      const btn = trigger()!;
      snapshots.push({
        label: btn.getAttribute("aria-label"),
        desc: btn.getAttribute("aria-description"),
        title: btn.getAttribute("title"),
      });
    }
    expect(snapshots[1]).toEqual(snapshots[0]);
    expect(snapshots[2]).toEqual(snapshots[0]);
  });

  it.each([
    ["ring", 170_000, 85, "warn"],
    ["ring", 190_000, 95, "danger"],
    ["percent", 170_000, 85, "warn"],
    ["percent", 190_000, 95, "danger"],
  ] as const)("adds non-color status cues for %s at %s tokens (%s%%, tier=%s)", async (variant, contextTokens, pct, expectedTier) => {
    await mount({
      variant,
      session: { ...baseSession, context_tokens: contextTokens, context_window: 200_000 },
    });
    const btn = trigger()!;
    expect(btn.getAttribute("data-context-tier")).toBe(expectedTier);
    expect(btn.textContent).toBe(`${pct}%`);
    expect(btn.getAttribute("aria-label")).toBe(t("context.summary", { used: pct, left: 100 - pct }));
    expect(btn.getAttribute("aria-description")).toBe(t("context.hint_warn"));
    expect(btn.getAttribute("title")).toContain("/compact");
    const cue = btn.querySelector(`[data-context-alert="${expectedTier}"]`);
    expect(cue).not.toBeNull();
    expect(cue?.querySelector("svg")).not.toBeNull();
  });

  it.each(["ring", "percent"] as const)("displays formatted token count without fabricating a percentage when context window is unknown (%s)", async (variant) => {
    await mount({
      variant,
      session: { ...baseSession, context_tokens: 31_800, context_window: undefined },
    });
    let btn = trigger()!;
    expect(btn.textContent).toBe(t("chat-runningstatusbar.token_count", { tokens: "31.8K" }));
    expect(btn.textContent).not.toContain("%");
    expect(btn.querySelector("[data-context-tokens]")).not.toBeNull();
    expect(btn.querySelector('[role="progressbar"]')).toBeNull();
    expect(btn.querySelector("svg.context-meter-ring-svg")).toBeNull();
    expect(btn.getAttribute("data-context-tier")).toBeNull();

    // Item-only token fallback when context_tokens is absent
    await mount({
      variant,
      session: { ...baseSession, context_tokens: undefined, context_window: undefined },
      items: sampleItems,
    });
    btn = trigger()!;
    expect(btn.textContent).toBe(t("chat-runningstatusbar.token_count", { tokens: "4K" }));
    expect(btn.textContent).not.toContain("%");
    expect(btn.querySelector('[role="progressbar"]')).toBeNull();

    // Explicit usage=null + tokens override
    await mount({
      variant,
      session: baseSession,
      usage: null,
      tokens: 4200,
    });
    btn = trigger()!;
    expect(btn.textContent).toBe(t("chat-runningstatusbar.token_count", { tokens: "4.2K" }));
    expect(btn.textContent).not.toContain("%");
  });

  it.each(["bar", "ring", "percent"] as const)("renders nothing when no valid usage data exists (%s)", async (variant) => {
    await mount({
      variant,
      session: { ...baseSession, context_tokens: undefined, context_window: undefined },
    });
    expect(host.innerHTML).toBe("");

    await mount({
      variant,
      session: baseSession,
      usage: null,
      tokens: 0,
    });
    expect(host.innerHTML).toBe("");
  });

  it.each(["bar", "ring", "percent"] as const)("opens the shared insights popover and forwards compact/jump callbacks (%s)", async (variant) => {
    const onCompact = vi.fn();
    const onJumpToItem = vi.fn();
    const seen: ContextMeterPopoverProps[] = [];
    const renderPopover = vi.fn((props: ContextMeterPopoverProps) => {
      seen.push(props);
      return (
        <div data-testid={`popover-${variant}`}>
          <button type="button" data-testid="close-popover" onClick={props.onClose}>Close</button>
        </div>
      );
    });

    await mount({
      variant,
      items: sampleItems,
      assistant: true,
      onCompact,
      compactBlocked: true,
      onJumpToItem,
      renderPopover,
    });

    const btn = trigger()!;
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    act(() => btn.click());

    expect(btn.getAttribute("aria-expanded")).toBe("true");
    expect(btn.getAttribute("title")).toBeNull();
    expect(host.querySelector(`[data-testid="popover-${variant}"]`)).not.toBeNull();
    expect(seen).toHaveLength(1);
    expect(seen[0].anchor.current).toBe(btn);
    expect(seen[0].session).toBe(baseSession);
    expect(seen[0].onCompact).toBe(onCompact);
    expect(seen[0].compactBlocked).toBe(true);
    expect(seen[0].onJumpToItem).toBe(onJumpToItem);

    act(() => host.querySelector<HTMLButtonElement>('[data-testid="close-popover"]')!.click());
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector(`[data-testid="popover-${variant}"]`)).toBeNull();
  });

  it.each(["bar", "ring", "percent"] as const)("anchors overflow details to the visible %s control", async (variant) => {
    const renderPopover = vi.fn(({ onClose }: ContextMeterPopoverProps) => (
      <button type="button" data-testid="close-overflow" onClick={onClose}>Close</button>
    ));
    await mount({ variant, renderPopover });
    act(() => trigger()!.click());
    expect(renderPopover.mock.calls[0][0].anchor.current).toBe(trigger());
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="close-overflow"]')!.click());
    expect(trigger()?.getAttribute("aria-expanded")).toBe("false");
  });

  it("gates ring arc transition on prefers-reduced-motion and uses design tokens only", () => {
    const css = readFileSync(resolve(process.cwd(), "src/views/chat/ContextMeter.css"), "utf8");
    const stripped = css.replace(/\/\*[\s\S]*?\*\//g, "");
    expect(css).toContain("@media (prefers-reduced-motion: no-preference)");
    expect(css).toContain("@media (prefers-reduced-motion: reduce)");
    expect(css).toContain("transition: none;");
    expect(css).toContain("@media (forced-colors: active)");
    expect(stripped).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
    expect(stripped).not.toMatch(/font-size\s*:\s*\d/);
  });
});
