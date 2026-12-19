import { test, expect, AGENT_SESSION, AT, MACHINE, type OpenAppFn, type OpenAppOptions } from "./fixtures/mock-hub";

async function openRunningAgent(openApp: OpenAppFn, options: Pick<OpenAppOptions, "reducedMotion" | "viewport">) {
  let push: ((message: Record<string, unknown>) => void) | undefined;
  const page = await openApp({
    ...options,
    path: `/s/${MACHINE.id}/${AGENT_SESSION.session_id}`,
    features: ["session_live"],
    onSocketMessage(_, send) {
      push = send;
    },
  });
  const bar = page.locator("main [data-running-status]");
  await expect(bar).toHaveAttribute("data-running-status", "on");
  await expect.poll(() => Boolean(push)).toBe(true);
  return {
    bar,
    async reportTokens(seconds: number, paused = false) {
      const at = new Date(Date.parse(AT) + seconds * 1000);
      await page.clock.setFixedTime(at);
      push!({
        type: "live",
        machine_id: MACHINE.id,
        session_id: AGENT_SESSION.session_id,
        live: { verb: "Generating", elapsed_s: seconds, tokens_down: seconds * 50, at: at.toISOString(), paused },
      });
    },
    finishTurn() {
      push!({ type: "session", session: { ...AGENT_SESSION, state: "idle", status: "idle" } });
    },
  };
}

test("Done reaches full size in 200 ms without overshooting", async ({ openApp }) => {
  const { bar, finishTurn } = await openRunningAgent(openApp, { reducedMotion: "no-preference" });
  finishTurn();
  const done = bar.locator("[data-running-done]");
  await expect(done).toHaveText("Done");

  // Seek the actual CSS animation so even a slow browser samples the entire curve, including the first frame.
  const { duration, scales } = await done.evaluate((el) => {
    const animation = el.getAnimations().find((candidate) => candidate instanceof CSSAnimation);
    if (!animation?.effect) throw new Error("Expected a Done animation");
    animation.pause();
    const duration = animation.effect.getComputedTiming().activeDuration;
    const steps = Math.ceil(duration * 60 / 1000);
    const scales = Array.from({ length: steps + 1 }, (_, i) => {
      animation.currentTime = i * duration / steps;
      return new DOMMatrixReadOnly(getComputedStyle(el).transform).a;
    });
    return { duration, scales };
  });
  expect(Math.max(...scales)).toBeLessThanOrEqual(1);
  expect(duration).toBe(200);
  expect(scales[0]).toBeCloseTo(0.96, 3);
  expect(scales.at(-1)).toBe(1);
});

test("Done appears without animation under reduced motion", async ({ openApp }) => {
  const { bar, finishTurn } = await openRunningAgent(openApp, { reducedMotion: "reduce" });
  finishTurn();
  const done = bar.locator("[data-running-done]");
  await expect(done).toHaveText("Done");
  await expect(done).toHaveCSS("animation-name", "none");
  await expect(done).toHaveCSS("transform", "none");
});

for (const width of [1280, 360]) {
  test(`the status bar stays in place when switching between count and rate at ${width}px`, async ({ openApp }) => {
    const { bar, reportTokens } = await openRunningAgent(openApp, {
      reducedMotion: "no-preference",
      viewport: { width, height: 800 },
    });
    const count = bar.locator("[data-running-tokens]");
    const rate = bar.locator("[data-running-rate]");
    await reportTokens(1);
    await expect(count).toHaveText("50 tok");

    const geometry = await bar.evaluateHandle((row) => {
      const frames: number[][] = [];
      let frame = 0;
      const record = () => {
        const { x, y, width, height } = row.getBoundingClientRect();
        const right = row.querySelector("[data-status-card]")!.getBoundingClientRect().right;
        frames.push([x, y, width, height, right]);
      };
      const sample = () => {
        record();
        frame = requestAnimationFrame(sample);
      };
      sample();
      return {
        record,
        stop() {
          cancelAnimationFrame(frame);
          return frames;
        },
      };
    });
    let readings: number[][];
    try {
      for (let second = 2; second <= 4; second++) {
        await reportTokens(second);
        await expect(count).toHaveText(`${second * 50} tok`);
      }
      await reportTokens(5);
      await expect(rate).toHaveText("50 tok/s");
      await expect(count).toHaveCount(0);
      await geometry.evaluate((sampler) => sampler.record());
      await reportTokens(6, true);
      await expect(count).toHaveText("300 tok");
      await expect(rate).toHaveCount(0);
      await geometry.evaluate((sampler) => sampler.record());
    } finally {
      readings = await geometry.evaluate((sampler) => sampler.stop());
      await geometry.dispose();
    }
    const [start, ...frames] = readings;
    expect(frames.length).toBeGreaterThan(1);
    for (const frame of frames) expect(frame).toEqual(start);
  });
}
