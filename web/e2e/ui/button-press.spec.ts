import type { Locator } from "@playwright/test";
import { expect, test, type OpenAppFn } from "./fixtures/mock-hub";

async function sampleScaleTransition(button: Locator, change: () => Promise<void>) {
  // Pause the real CSS transition as it starts so a slow runner cannot miss the 80 ms press.
  const capture = await button.evaluateHandle((element) => {
    const state = { transition: null as CSSTransition | null };
    const onRun = (event: TransitionEvent) => {
      if (event.target !== element || event.propertyName !== "scale") return;
      const transition = element.getAnimations().find(
        (animation): animation is CSSTransition => animation instanceof CSSTransition && animation.transitionProperty === "scale",
      );
      if (!transition) return;
      element.removeEventListener("transitionrun", onRun);
      transition.pause();
      state.transition = transition;
    };
    element.addEventListener("transitionrun", onRun);
    return state;
  });
  await change();
  await expect.poll(() => capture.evaluate((state) => state.transition !== null), {
    message: "The scale property starts a CSS transition",
    timeout: 3_000,
  }).toBe(true);

  const result = await capture.evaluate(({ transition }) => {
    const effect = transition!.effect as KeyframeEffect;
    const duration = Number(effect.getTiming().duration);
    const scales = Array.from({ length: 21 }, (_, step) => {
      transition!.currentTime = duration * step / 20;
      const scale = getComputedStyle(effect.target!).scale;
      return scale === "none" ? 1 : Number.parseFloat(scale);
    });
    transition!.currentTime = duration / 4;
    return { duration, scales };
  });
  return {
    ...result,
    finish: async () => {
      await capture.evaluate(({ transition }) => transition!.finish());
      await capture.dispose();
    },
  };
}

async function observePressOnly(button: Locator) {
  // Keep the control mounted through release to measure the animation independently of the click action.
  await button.evaluate((element) => element.addEventListener("click", (event) => {
    event.preventDefault();
    event.stopPropagation();
  }, { once: true }));
  await button.hover();
}

async function openComposer(openApp: OpenAppFn, theme: "light" | "dark", width: number, reducedMotion: "reduce" | "no-preference") {
  const page = await openApp({
    theme,
    reducedMotion,
    viewport: { width, height: width === 390 ? 844 : 800 },
    storage: width === 390 ? { "persona.text-size": "large" } : {},
  });
  const main = page.locator("[data-app-shell] > main");
  const collapsed = main.locator("[data-composer-collapsed-bar]");
  const draft = main.locator("textarea").first();
  await expect(draft.or(collapsed).first()).toBeVisible();
  if (await collapsed.isVisible()) await collapsed.click();
  const send = main.getByTestId("composer-send");
  await expect(send).toBeDisabled();
  await draft.fill("Review the button feedback");
  await expect(send).toBeEnabled();
  return { page, send };
}

for (const theme of ["light", "dark"] as const) {
  for (const width of [1280, 390]) {
    test(`Send eases in both directions at ${width}px in ${theme}`, async ({ openApp }, testInfo) => {
      const { page, send } = await openComposer(openApp, theme, width, "no-preference");
      const shot = (state: string) => page.screenshot({ path: testInfo.outputPath(`send-${width}-${theme}-${state}.png`) });
      if (width === 1280) await shot("rest");
      await observePressOnly(send);

      const down = await sampleScaleTransition(send, () => page.mouse.down());
      expect(down.duration).toBe(80);
      expect(down.scales[5]).toBeGreaterThan(0.94);
      expect(down.scales[5]).toBeLessThan(1);
      expect(down.scales.at(-1)).toBeCloseTo(0.94, 4);
      await shot("press");
      await down.finish();

      const up = await sampleScaleTransition(send, () => page.mouse.up());
      expect(up.duration).toBe(220);
      expect(up.scales[5]).toBeGreaterThan(0.94);
      expect(up.scales[5]).toBeLessThan(1);
      expect(Math.max(...up.scales)).toBeLessThanOrEqual(1.01);
      expect(up.scales.at(-1)).toBe(1);
      await up.finish();
      if (width === 1280) {
        await page.mouse.move(0, 0);
        await expect(send).toHaveCSS("opacity", "1");
        await shot("released");
      }
      await testInfo.attach("scale samples", {
        body: JSON.stringify({ downMs: down.duration, upMs: up.duration, downAt20Ms: down.scales[5], peakScale: Math.max(...up.scales) }),
        contentType: "application/json",
      });
    });

    test(`Send changes brightness at ${width}px in ${theme} with reduced motion`, async ({ openApp }, testInfo) => {
      const { page, send } = await openComposer(openApp, theme, width, "reduce");
      await observePressOnly(send);
      await expect(send).toHaveCSS("filter", "none");
      await page.mouse.down();
      const frames = await send.evaluate(async (element) => {
        const read = () => {
          const style = getComputedStyle(element);
          return { scale: style.scale === "none" ? 1 : Number.parseFloat(style.scale), filter: style.filter };
        };
        const samples = [read()];
        for (let frame = 0; frame < 8; frame++) {
          await new Promise(requestAnimationFrame);
          samples.push(read());
        }
        return samples;
      });
      expect(frames.every(({ scale, filter }) => scale === 1 && filter === "brightness(0.85)")).toBe(true);
      await page.screenshot({ path: testInfo.outputPath(`send-${width}-${theme}-reduced.png`) });
      await page.mouse.up();
      expect(await send.evaluate((element) => getComputedStyle(element).filter)).toBe("none");
    });
  }
}

test("shared icon and text buttons use the same timing with their own press scales", async ({ openApp }) => {
  const page = await openApp({ reducedMotion: "no-preference" });
  // Share is in the conversation menu since #30799; New chat is a header icon button of the same shared kind.
  const header = page.locator("[data-app-shell] > main [data-chat-header]");
  const newChat = header.getByRole("button", { name: "New chat", exact: true });
  const done = page.getByRole("dialog").getByRole("button", { name: "Done", exact: true });

  for (const [button, scale] of [[newChat, 0.94], [done, 0.96]] as const) {
    await observePressOnly(button);
    const down = await sampleScaleTransition(button, () => page.mouse.down());
    expect(down.duration).toBe(80);
    expect(down.scales.at(-1)).toBeCloseTo(scale, 4);
    await down.finish();
    const up = await sampleScaleTransition(button, () => page.mouse.up());
    expect(up.duration).toBe(220);
    await up.finish();
    if (button === newChat) {
      await header.getByRole("button", { name: "Persona", exact: true }).click();
      await page.getByRole("menuitem", { name: "Share…" }).click();
    }
  }
});
