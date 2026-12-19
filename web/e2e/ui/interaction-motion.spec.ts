import { join } from "node:path";
import type { Locator } from "@playwright/test";
import { AT, MACHINE, MAIN_ID, MAIN_SESSION, expect, test } from "./fixtures/mock-hub";

const session = { ...MAIN_SESSION, model_fallback: {
  subtype: "model_refusal_fallback", original_model: "primary-model", fallback_model: "fallback-model",
  scope: "session", text: "The first model declined the example request. The conversation can continue with the fallback.",
} };

async function holdTransitions(...targets: Locator[]) {
  for (const target of targets) {
    await target.evaluate((el) => {
      el.addEventListener("transitionrun", () => {
        for (const animation of el.getAnimations()) {
          if (animation instanceof CSSTransition) animation.pause();
        }
      }, { once: true });
    });
  }
}

async function finishAnimations(target: Locator) {
  await target.evaluate((el) => {
    for (const animation of el.getAnimations({ subtree: true })) animation.finish();
  });
}

test("the sidebar fold and its chevron use the same direction timing", async ({ openApp }) => {
  const page = await openApp({ viewport: { width: 1280, height: 800 }, reducedMotion: "no-preference" });
  const group = page.locator('[data-page-group="more"]');
  const toggle = group.getByRole("button", { name: "More", exact: true });
  const grid = group.locator(":scope > .grid");
  const chevron = toggle.locator("svg");
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  for (const open of [true, false]) {
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", String(open));
    for (const target of [grid, chevron]) {
      await expect(target).toHaveCSS("transition-duration", open ? "0.25s" : "0.2s");
      await expect(target).toHaveCSS("transition-timing-function", open ? "ease-out" : "ease-in");
    }
    await expect(grid).toHaveCSS("opacity", "1");
  }
});

for (const theme of ["light", "dark"] as const) {
  for (const width of [1280, 360]) {
    for (const reduced of [false, true]) {
      test(`${theme}, ${width}px, ${reduced ? "reduced motion" : "full motion"} for folds, toast exits and picker selection`, async ({ openApp }) => {
        const shots = process.env.PERSONA_INTERACTION_MOTION_SHOTS;
        const keyFrames = shots && theme === "light" && width === 1280 && !reduced;
        const shot = async (state: string) => {
          if (shots) await page.screenshot({ path: join(shots, `${theme}-${width}-${reduced ? "reduced-" : ""}${state}.png`) });
        };
        const page = await openApp({
          theme, viewport: { width, height: 800 }, reducedMotion: reduced ? "reduce" : "no-preference",
          path: `/s/${MACHINE.id}/${MAIN_ID}`,
          storage: reduced ? { "persona.text-size": "large" } : {},
          apiOverride(path) {
            if (path === "/assistant") return {
              machine_id: MACHINE.id, main: MAIN_ID, conversations: [session], tasks: [], memory: [],
              collaboration_roles: true,
            };
            if (path === "/sessions") return { sessions: [session] };
            if (path === `/sessions/${MACHINE.id}/${MAIN_ID}`) return { session };
            if (path.endsWith("/items")) return { items: [
              { id: "request", seq: 1, role: "user", kind: "text", ts: AT, text: "Can you check the dates in the draft?" },
              { id: "reply", seq: 2, role: "assistant", kind: "text", ts: AT, text: "The exhibition opens on Friday." },
            ], has_more: false };
            if (path === "/assistant/skills") return { catalog_version: 1, complete: true, skills: [] };
            if (path === "/model-roles") return { roles: { editor: { display_name: "Editor", description: "Review the draft" } } };
          },
        });
        await page.context().grantPermissions(["clipboard-write"]);
        const notice = page.getByTestId("model-fallback");
        await notice.getByRole("button", { name: "Details", exact: true }).click();
        const disclosure = page.getByTestId("model-fallback-original");
        const toggle = disclosure.getByRole("button", { name: "Original" });
        const grid = disclosure.locator(":scope > div");
        const arrow = toggle.locator("svg");
        await expect(toggle).toHaveAttribute("aria-expanded", "false");

        for (const opening of [true, false]) {
          if (opening && keyFrames) await shot("fold-start");
          if (!reduced) await holdTransitions(grid, arrow);
          await toggle.click();
          await expect(toggle).toHaveAttribute("aria-expanded", String(opening));
          if (reduced) {
            await expect(grid).toHaveCSS("transition-duration", "0.001s");
            expect.soft(await arrow.evaluate((el) => el.getAnimations().length)).toBe(0);
            if (opening) {
              await disclosure.locator("pre").scrollIntoViewIfNeeded();
              await shot("fold");
            } else {
              await expect(disclosure.locator("pre")).toHaveCount(0);
            }
            continue;
          }
          await expect.poll(() => grid.evaluate((el) => el.getAnimations().some(
            (a) => a instanceof CSSTransition && a.transitionProperty === "grid-template-rows",
          ))).toBe(true);
          const duration = opening ? 250 : 200;
          const fold = await disclosure.evaluate((el, middle) => {
            const arrow = el.querySelector("button svg")!;
            const grid = el.querySelector(":scope > div")!;
            const content = grid.getAnimations().find((a) => a instanceof CSSTransition && a.transitionProperty === "grid-template-rows")!;
            const chevron = arrow.getAnimations().find((a) =>
              a instanceof CSSTransition && ["rotate", "transform"].includes(a.transitionProperty),
            )!;
            const sample = (time: number) => {
              for (const animation of [content, chevron]) animation.currentTime = time;
              const height = grid.getBoundingClientRect().height;
              const style = getComputedStyle(arrow);
              const { a, b } = new DOMMatrixReadOnly(style.transform);
              const turn = (Number.parseFloat(style.rotate) || 0) / 90 + Math.atan2(b, a) / (Math.PI / 2);
              return { height, turn };
            };
            const start = sample(0);
            const end = sample(middle * 2);
            const halfway = sample(middle);
            return {
              start, end, halfway,
              durations: [content, chevron].map((a) => a.effect!.getComputedTiming().activeDuration),
              easings: [grid, arrow].map((target) => getComputedStyle(target).transitionTimingFunction),
            };
          }, duration / 2);
          expect.soft(fold.durations).toEqual([duration, duration]);
          expect.soft(fold.easings).toEqual([opening ? "ease-out" : "ease-in", opening ? "ease-out" : "ease-in"]);
          const fraction = fold.halfway.height / Math.max(fold.start.height, fold.end.height);
          expect.soft(fraction).toBeGreaterThan(0);
          expect.soft(fraction).toBeLessThan(1);
          expect.soft(Math.abs(fraction - fold.halfway.turn)).toBeLessThan(0.1);
          if (opening) await shot("fold");
          await finishAnimations(disclosure);
          if (opening && keyFrames) await shot("fold-end");
          if (!opening) await expect(disclosure.locator("pre")).toHaveCount(0);
        }

        await toggle.click();
        await disclosure.locator("[data-copy-original]").click();
        const toast = page.locator("[aria-live=polite] > div").filter({ has: page.getByText("Copied", { exact: true }) });
        await expect(toast).toBeVisible();
        if (!reduced) await toast.evaluate((el) => {
          const observer = new MutationObserver(() => {
            if (!el.hasAttribute("data-closing")) return;
            observer.disconnect();
            el.getAnimations().find((a) => a.constructor === Animation)?.pause();
          });
          observer.observe(el, { attributeFilter: ["data-closing"] });
        });
        if (reduced || keyFrames) {
          await toast.evaluate((el) => Promise.all(el.getAnimations().filter((a) => a instanceof CSSAnimation).map((a) => a.finished)));
          await shot(reduced ? "toast" : "toast-start");
        }
        await toast.getByRole("button", { name: "Close", exact: true }).click();
        if (!reduced) {
          const exit = await toast.evaluate((el) => {
            const animation = el.getAnimations().find((a) => a.constructor === Animation)!;
            const duration = animation.effect!.getComputedTiming().activeDuration;
            const steps = Math.ceil(duration * 60 / 1000);
            const frames = Array.from({ length: steps + 1 }, (_, i) => {
              animation.currentTime = i * duration / steps;
              const style = getComputedStyle(el);
              const { a, d, m42 } = new DOMMatrixReadOnly(style.transform);
              return { scaleX: a, scaleY: d, y: m42, opacity: Number(style.opacity) };
            });
            animation.currentTime = 32;
            return { duration, frames };
          });
          expect.soft(exit.duration).toBe(160);
          expect.soft(exit.frames.every((frame) => frame.scaleX === 1 && frame.scaleY === 1)).toBe(true);
          expect.soft(exit.frames[0]).toMatchObject({ y: 0, opacity: 1 });
          expect.soft(exit.frames.at(-1)).toMatchObject({ y: 6, opacity: 0 });
          await shot("toast");
        }
        await expect(toast).toHaveCount(0);
        if (keyFrames) await shot("toast-end");
        await notice.getByRole("button", { name: "Dismiss", exact: true }).click();

        const collapsedComposer = page.locator("[data-composer-collapsed-bar]");
        if (await collapsedComposer.isVisible()) await collapsedComposer.click();
        const composer = page.locator("[data-composer-input]");
        await page.mouse.move(0, 0);
        await composer.fill("@");
        const list = page.locator('[data-composer-panel="at"]').getByRole("listbox");
        const first = list.getByRole("option").first();
        const second = list.getByRole("option").nth(1);
        const highlight = list.locator(":scope > span[aria-hidden=true]");
        await expect(first).toContainText("@Editor");
        await expect(first).toHaveAttribute("aria-selected", "true");
        await expect(second).toHaveAttribute("data-panel-action", "attach");
        const from = await first.evaluate((el: HTMLElement) => ({ y: el.offsetTop, h: el.offsetHeight }));
        const to = await second.evaluate((el: HTMLElement) => ({ y: el.offsetTop, h: el.offsetHeight }));
        expect(from.h).toBeGreaterThan(to.h);
        await expect.poll(() => highlight.evaluate((el) => el.getAnimations().length)).toBe(0);
        if (keyFrames) await shot("picker-start");
        if (!reduced) await holdTransitions(highlight);
        await page.keyboard.press("ArrowDown");
        await expect(second).toHaveAttribute("aria-selected", "true");
        if (!reduced) await expect.poll(() => highlight.evaluate((el) => el.getAnimations().length)).toBeGreaterThan(0);
        const glide = await highlight.evaluate((el, reduced) => {
          const animations = el.getAnimations().filter((a) => a instanceof CSSTransition);
          const sample = (time: number) => {
            if (!reduced) for (const animation of animations) animation.currentTime = time;
            const { top, height } = el.getBoundingClientRect();
            return { y: top - el.parentElement!.getBoundingClientRect().top + el.parentElement!.scrollTop, h: height };
          };
          return {
            properties: animations.map((a) => a.transitionProperty),
            transition: getComputedStyle(el).transitionProperty,
            start: sample(0), finish: sample(160), middle: sample(80),
          };
        }, reduced);
        expect.soft(glide.properties).toEqual(reduced ? [] : ["transform"]);
        expect.soft(glide.start.h).toBe(to.h);
        expect.soft(glide.middle.h).toBe(to.h);
        expect.soft(glide.finish.y).toBeCloseTo(to.y);
        if (reduced) {
          expect.soft(glide.transition).toBe("none");
          expect.soft(glide.start.y).toBeCloseTo(to.y);
        } else {
          expect.soft(glide.start.y).toBeCloseTo(from.y);
          expect.soft(glide.middle.y).toBeGreaterThan(from.y);
          expect.soft(glide.middle.y).toBeLessThan(to.y);
        }
        await shot("picker");
        await finishAnimations(highlight);
        if (keyFrames) await shot("picker-end");

        await first.hover();
        await expect(first).toHaveAttribute("aria-selected", "true");
        const hover = await highlight.evaluate((el) => ({
          animations: el.getAnimations().length, h: el.getBoundingClientRect().height,
          y: el.getBoundingClientRect().top - el.parentElement!.getBoundingClientRect().top + el.parentElement!.scrollTop,
        }));
        expect(hover).toEqual({ animations: 0, ...from });
      });
    }
  }
}
