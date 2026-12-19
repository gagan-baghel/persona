// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { mermaidProblem, notifyMermaidPriorityChanged, renderMermaid } from "../lib/mermaid";
import { MermaidBlock } from "./Mermaid";

vi.mock("../lib/mermaid", () => ({
  cachedMermaid: () => undefined,
  mermaidProblem: vi.fn(),
  notifyMermaidPriorityChanged: vi.fn(),
  renderMermaid: vi.fn(),
}));

const render = vi.mocked(renderMermaid);
const code = "graph TD; A-->B";
const svg = "<svg></svg>";
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  host = document.createElement("div");
  host.dataset.chatScroll = "";
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.resetAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("keeps the dimmed source intact and retries a timeout immediately", async () => {
  const timeout = new Error("timeout");
  const problem = { summary: t("lib-mermaid.render_timed_out"), detail: t("lib-mermaid.render_timed_out"), retryable: true };
  vi.mocked(mermaidProblem).mockReturnValue(problem);
  render.mockRejectedValueOnce(timeout).mockResolvedValueOnce(svg);
  act(() => root.render(<MermaidBlock code={code} />));
  expect(host.querySelector("pre.opacity-60")?.textContent).toBe(code);
  expect(host.querySelector("[role=status]")?.textContent).toBe(t("ui-mermaid.rendering"));
  expect(render).not.toHaveBeenCalled();

  await act(async () => vi.advanceTimersByTimeAsync(350));
  expect(mermaidProblem).toHaveBeenCalledWith(timeout);
  expect(host.querySelector("[role=status]")?.textContent).toBe(problem.summary);
  expect(host.querySelector("pre code")?.textContent).toBe(code);
  const retry = [...host.querySelectorAll("button")].find((button) => button.textContent === t("ui-mermaid.retry"));
  expect(retry).toBeDefined();

  await act(async () => retry!.click());
  expect(render).toHaveBeenCalledTimes(2);
  expect(host.querySelector("[data-mermaid-diagram] svg")).not.toBeNull();
  expect(host.querySelector("[role=status]")).toBeNull();
});

it("shows original syntax details and keeps retry for recoverable errors", async () => {
  vi.mocked(mermaidProblem).mockReturnValue({ summary: "Syntax error", detail: "Unexpected character", retryable: false });
  render.mockRejectedValueOnce(new Error("Unexpected character"));
  act(() => root.render(<MermaidBlock code={code} />));
  await act(async () => vi.advanceTimersByTimeAsync(350));
  expect(host.querySelector("[role=status]")?.textContent).toBe("Syntax error");
  const disclosure = host.querySelector<HTMLButtonElement>('button[aria-expanded="false"]');
  expect(disclosure?.textContent).toBe(t("ui-disclosure.raw"));
  act(() => disclosure!.click());
  expect(host.textContent).toContain("Unexpected character");
  expect([...host.querySelectorAll("button")].some((button) => button.textContent === t("ui-mermaid.retry"))).toBe(false);
});

it("shows the current source while a different diagram is pending", async () => {
  render.mockResolvedValue(svg);
  act(() => root.render(<MermaidBlock code={code} />));
  await act(async () => vi.advanceTimersByTimeAsync(350));
  expect(host.querySelector("[data-mermaid-diagram] svg")).not.toBeNull();

  const updated = "graph TD; B-->C";
  act(() => root.render(<MermaidBlock code={updated} />));
  expect(host.querySelector("[data-mermaid-diagram] svg")).toBeNull();
  expect(host.querySelector("pre.opacity-60")?.textContent).toBe(updated);
  expect(host.querySelector("[role=status]")?.textContent).toBe(t("ui-mermaid.rendering"));
});

it("defers offscreen work and updates the priority of a waiting diagram", async () => {
  const observers: MockObserver[] = [];
  class MockObserver {
    readonly targets = new Set<Element>();

    constructor(private readonly callback: IntersectionObserverCallback, readonly options: IntersectionObserverInit) {
      observers.push(this);
    }

    observe = (target: Element) => this.targets.add(target);
    unobserve = (target: Element) => this.targets.delete(target);
    disconnect = vi.fn();

    report(target: Element, isIntersecting: boolean) {
      this.callback([{ target, isIntersecting } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
    }
  }
  vi.stubGlobal("IntersectionObserver", MockObserver);
  render.mockImplementation(() => new Promise(() => {}));
  act(() => root.render(<MermaidBlock code={code} />));
  const target = host.querySelector("[data-mermaid]")!;
  const [visible, near] = observers;
  expect(visible.targets.has(target)).toBe(true);
  expect(near.options).toMatchObject({ root: host, rootMargin: "100% 0px" });

  await act(async () => vi.advanceTimersByTimeAsync(350));
  expect(render).not.toHaveBeenCalled();
  act(() => near.report(target, true));
  expect(render).toHaveBeenCalledTimes(1);
  const [, , signal, priority] = render.mock.calls[0];
  expect(priority?.current).toBe("near");
  act(() => visible.report(target, true));
  expect(priority?.current).toBe("visible");
  expect(notifyMermaidPriorityChanged).toHaveBeenCalledOnce();
  act(() => {
    visible.report(target, false);
    near.report(target, false);
  });
  expect(priority?.current).toBe("offscreen");
  expect(render).toHaveBeenCalledTimes(1);

  act(() => root.render(null));
  expect(signal?.aborted).toBe(true);
  expect(visible.targets.size).toBe(0);
  expect(near.targets.size).toBe(0);
  expect(visible.disconnect).toHaveBeenCalledOnce();
  expect(near.disconnect).toHaveBeenCalledOnce();
});
