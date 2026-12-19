import { afterEach, expect, it, vi } from "vitest";
import { glide } from "./glide";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("ends where the row is when it gets there, not where it was when it set off", () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "performance"] });
  vi.stubGlobal("requestAnimationFrame", (f: () => void) => setTimeout(f, 16));
  vi.stubGlobal("cancelAnimationFrame", (id: number) => clearTimeout(id));
  const el = { scrollTop: 50_000 } as HTMLElement;
  let target = 2_000;
  let done = 0;
  glide(el, () => target, () => done++);
  vi.advanceTimersByTime(300);
  expect(el.scrollTop).toBeLessThan(50_000);
  expect(el.scrollTop).toBeGreaterThan(target);
  target = 1_400; // exchanges above the row drawn on the way, smaller than guessed
  vi.advanceTimersByTime(1_500);
  expect(el.scrollTop).toBe(1_400);
  expect(done).toBe(1);
});

it("glides downward monotonically without reversing when aim shifts mid-glide", () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "performance"] });
  vi.stubGlobal("requestAnimationFrame", (f: () => void) => setTimeout(f, 16));
  vi.stubGlobal("cancelAnimationFrame", (id: number) => clearTimeout(id));
  const writes: number[] = [];
  let current = 200;
  const el = {
    get scrollTop() {
      return current;
    },
    set scrollTop(v: number) {
      current = v;
    },
  } as HTMLElement;
  let target = 1_200;
  let done = 0;
  glide(
    el,
    () => target,
    () => done++,
    {
      maxMs: 220,
      monotonicDown: true,
      onWrite: (top) => writes.push(top),
    },
  );
  vi.advanceTimersByTime(80);
  // Target grows mid-glide (e.g. streaming chunk appended).
  target = 1_650;
  vi.advanceTimersByTime(64);
  // Small transient target contraction still ahead of current scrollTop must not reverse scrollTop upward.
  target = Math.max(current + 20, 1_500);
  vi.advanceTimersByTime(160);
  expect(done).toBe(1);
  expect(current).toBe(target);
  expect(writes.length).toBeGreaterThan(3);
  for (let i = 1; i < writes.length; i++) {
    expect(writes[i]).toBeGreaterThanOrEqual(writes[i - 1]!);
  }
});
