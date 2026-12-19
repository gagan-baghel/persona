// A reply translated block by block in a real browser (#20453): the hub's polls answered here at a model's pace, the
// Bilingual and Translation-only displays, switching while it streams, frame times on a long reply and the time from
// the click to the first translated word. REPLY_TRANSLATION_SHOTS=<dir> also writes the screenshots for review.
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Page, Route } from "@playwright/test";
import { expect, MACHINE, MAIN_ID, test, AT } from "./fixtures/mock-hub";

interface Block { id: string; kind: string; prefix: string; source: string; cont?: string }

/** A reply as the hub splits it: its blocks give the text back exactly (prefix + source, then the suffix). */
function layout(parts: [kind: string, prefix: string, source: string, translation: string, cont?: string][], suffix: string) {
  const blocks: Block[] = parts.map(([kind, prefix, source, , cont], i) => ({ id: String(i + 1), kind, prefix, source, ...(cont ? { cont } : {}) }));
  const translations = new Map(parts.map(([, , , translation], i) => [String(i + 1), translation]));
  const text = blocks.map((b) => b.prefix + b.source).join("") + suffix;
  return { blocks, translations, text, suffix };
}

const REPLY = layout([
  ["heading", "## ", "Set up the release checklist", "设置发布检查清单", "   "],
  ["paragraph", "\n\n", "Run `npm run build` first, then open [the deploy guide](https://example.com/deploy) and follow its steps.", "先运行 `npm run build`，然后打开[部署指南](https://example.com/deploy)并按步骤操作。"],
  ["item", "\n\n- ", "Check that **every test** passes on the branch.", "确认分支上**所有测试**都通过。", "  "],
  ["item", "\n- ", "Ask a reviewer to read the change.", "请一位评审读一下改动。", "  "],
  ["item", "\n  - ", "Small changes need one reviewer.", "小改动只需要一位评审。", "    "],
  ["quote", "\n\n> ", "Ship on Thursday unless the build is red.", "除非构建失败，否则周四发布。", "> "],
  ["cell", "\n\n| ", "Step", "步骤"],
  ["cell", " | ", "Owner", "负责人"],
  ["cell", " |\n|---|---|\n| ", "Build", "构建"],
  ["cell", " | ", "Release team", "发布小组"],
], " |\n\n```sh\nnpm run build && npm test\n```\n");

/** A long reply: many sections of a heading, a paragraph and a list. */
function longReply(sections: number) {
  const parts: [string, string, string, string, string?][] = [];
  for (let i = 0; i < sections; i++) {
    const lead = i ? "\n\n" : "";
    parts.push(["heading", `${lead}### `, `Section ${i + 1}: what changed and why`, `第 ${i + 1} 节：改了什么，为什么`, "    "]);
    parts.push(["paragraph", "\n\n", `This paragraph explains part ${i + 1} of the change in plain words, with \`code_${i}\` and a [link](https://example.com/${i}) inside it so the text has some inline structure to draw.`, `这一段用平实的话解释改动的第 ${i + 1} 部分，里面有 \`code_${i}\` 和一个[链接](https://example.com/${i})，让文字带一些行内结构。`]);
    parts.push(["item", "\n\n- ", `First point of section ${i + 1}`, `第 ${i + 1} 节的第一点`, "  "]);
    parts.push(["item", "\n- ", `Second point of section ${i + 1}`, `第 ${i + 1} 节的第二点`, "  "]);
  }
  return layout(parts, "\n");
}

/**
 * The hub's translate route: the start answers with the blocks at once, then each poll is held until the "model" wrote
 * more (`piece` characters every `pace` ms after `firstToken` ms), as the manager's hold does.
 */
async function serveTranslation(page: Page, reply: ReturnType<typeof layout>, { firstToken = 300, pace = 40, piece = 6 } = {}) {
  const events: Record<string, unknown>[] = [];
  let startedAt = 0;
  let cancelled = false;
  const sent: Record<string, unknown>[] = [];
  // What the model has written by `now`: every block's text in order, cut into pieces.
  const pieces: { id: string; text?: string; end?: string }[] = [];
  for (const b of reply.blocks) {
    const tr = reply.translations.get(b.id)!;
    for (let i = 0; i < tr.length; i += piece) pieces.push({ id: b.id, text: tr.slice(i, i + piece) });
    pieces.push({ id: b.id, end: tr });
  }
  const written = () => (cancelled ? 0 : Math.max(0, Math.min(pieces.length, Math.floor((Date.now() - startedAt - firstToken) / pace) + 1)));
  let taken = 0;
  const take = () => {
    for (const n = written(); taken < n; taken++) {
      const p = pieces[taken];
      events.push(p.end !== undefined ? { type: "end", id: p.id, text: p.end } : { type: "delta", id: p.id, text: p.text });
    }
    if (taken === pieces.length && events.at(-1)?.type !== "done") events.push({ type: "done" });
  };
  await page.route("**/api/v1/translate/message", async (route: Route) => {
    const body = route.request().postDataJSON() as Record<string, unknown>;
    sent.push(body);
    const answer = (after: number) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ id: "t1", events: events.slice(after), next: events.length }) });
    if (body.cancel) {
      cancelled = true;
      return answer(events.length);
    }
    if (body.stream) {
      startedAt = Date.now();
      taken = 0;
      events.length = 0;
      cancelled = false;
      events.push({ type: "start", target: "zh-Hans", blocks: reply.blocks, suffix: reply.suffix });
      return answer(0);
    }
    const after = Number(body.after ?? 0);
    for (const until = Date.now() + 1500; ; await new Promise((done) => setTimeout(done, 15))) {
      take();
      if (events.length > after || Date.now() >= until) break;
    }
    return answer(after);
  });
  return { sent };
}

/** Opens the main chat with `reply` as its last answer, the interface in Chinese. */
async function openWithReply(openApp: (o?: object) => Promise<Page>, reply: ReturnType<typeof layout>, options: { theme?: "light" | "dark"; viewport?: { width: number; height: number } } = {}) {
  const page = await openApp(options);
  await page.addInitScript(() => localStorage.setItem("persona.language", "zh-Hans"));
  await page.route(`**/api/v1/sessions/${MACHINE.id}/${MAIN_ID}/items**`, (route) => route.fulfill({
    status: 200,
    contentType: "application/json",
    body: JSON.stringify({ items: [
      { id: "u1", seq: 1, role: "user", kind: "text", text: "How do I release this?", ts: AT },
      { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: reply.text, ts: AT },
    ], has_more: false }),
  }));
  await page.reload();
  await page.locator('[data-items="a1#0"]').first().waitFor({ state: "visible" });
  return page;
}

// The reply bar's own translate button, by its id: the bar also has other pressable buttons (the pin, #25432).
const translateButton = (page: Page) => page.locator("[data-reply-bar]").getByTestId("reply-translate");

async function shot(page: Page, name: string) {
  const dir = process.env.REPLY_TRANSLATION_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  const answer = page.locator('[data-items="a1#0"]').last().locator("xpath=ancestor::*[contains(@class,'group/msg')][1]");
  await answer.scrollIntoViewIfNeeded();
  await page.screenshot({ path: join(dir, `${name}.png`) });
}

for (const theme of ["light", "dark"] as const) {
  for (const [size, viewport] of [["wide", { width: 1280, height: 900 }], ["narrow", { width: 390, height: 844 }]] as const) {
    test(`Bilingual and Translation only, ${theme} ${size}`, async ({ openApp }) => {
      const page = await openWithReply(openApp, REPLY, { theme, viewport });
      await serveTranslation(page, REPLY, { firstToken: 200, pace: 60 });
      await shot(page, `${theme}-${size}-0-original`);
      const press = translateButton(page);
      await press.click();
      // Mid-stream: some blocks translated, the next ones waiting.
      await expect(page.locator('[data-reply-translation-slot="3"][lang="zh-Hans"]')).toBeVisible();
      await shot(page, `${theme}-${size}-1-streaming`);
      await expect(page.locator('[data-reply-translation-slot="10"][lang="zh-Hans"]')).toHaveText("发布小组", { timeout: 15_000 });
      await expect(press).toHaveAttribute("aria-label", "查看原文");
      // The original is still the reply's own drawing; code and the link's address are unchanged.
      await expect(page.locator('[data-items="a1#0"] h2').first()).toContainText("Set up the release checklist");
      await expect(page.locator('[data-reply-translation-slot="2"] a')).toHaveAttribute("href", "https://example.com/deploy");
      await expect(page.locator('[data-reply-translation-slot="2"] code')).toHaveText("npm run build");
      await shot(page, `${theme}-${size}-2-bilingual`);
      // Translation only, from the menu beside the button.
      await page.getByRole("button", { name: "译文显示方式" }).last().click();
      await page.getByRole("menuitemradio", { name: "只看译文" }).click();
      const only = page.locator('[data-reply-translation="zh-Hans"][lang="zh-Hans"]');
      await expect(only.locator("h2")).toHaveText("设置发布检查清单");
      await expect(only).not.toContainText("Set up the release checklist");
      await shot(page, `${theme}-${size}-3-translation-only`);
      await page.getByRole("button", { name: "译文显示方式" }).last().click();
      await page.getByRole("menuitemradio", { name: "原文和译文" }).click();
    });
  }
}

test("switching mid-stream asks nothing again, and stopping tells the hub", async ({ openApp }) => {
  const page = await openWithReply(openApp, REPLY, { viewport: { width: 1280, height: 900 } });
  const hub = await serveTranslation(page, REPLY, { firstToken: 100, pace: 120 });
  await translateButton(page).click();
  await expect(page.locator('[data-reply-translation-slot="1"]')).toHaveText("设置发布检查清单");
  await page.getByRole("button", { name: "译文显示方式" }).click();
  await page.getByRole("menuitemradio", { name: "只看译文" }).click();
  await expect(page.locator('[data-reply-translation="zh-Hans"] h2')).toHaveText("设置发布检查清单");
  await page.getByRole("button", { name: "译文显示方式" }).click();
  await page.getByRole("menuitemradio", { name: "原文和译文" }).click();
  await expect(translateButton(page)).toHaveAttribute("aria-label", "停止翻译");
  await translateButton(page).click();
  await expect.poll(() => hub.sent.at(-1)).toEqual({ id: "t1", cancel: true });
  await expect(page.locator("[data-reply-translation-slot]")).toHaveCount(0);
  expect(hub.sent.filter((s) => s.stream)).toHaveLength(1);
});

/** Frame times while a long reply streams, from requestAnimationFrame. */
async function frames(page: Page, during: () => Promise<void>) {
  await page.evaluate(() => {
    const w = window as unknown as { __frames: number[]; __frameLoop: boolean };
    w.__frames = [];
    w.__frameLoop = true;
    let last = performance.now();
    const loop = (now: number) => {
      w.__frames.push(now - last);
      last = now;
      if (w.__frameLoop) requestAnimationFrame(loop);
    };
    requestAnimationFrame(loop);
  });
  await during();
  const list = await page.evaluate(() => {
    const w = window as unknown as { __frames: number[]; __frameLoop: boolean };
    w.__frameLoop = false;
    return w.__frames.slice(1);
  });
  const sorted = [...list].sort((a, b) => a - b);
  const at = (q: number) => sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))];
  return { frames: list.length, p50: at(0.5), p95: at(0.95), max: sorted.at(-1) ?? 0, over50: list.filter((f) => f > 50).length };
}

test("a long reply streams without long frames, in both displays", async ({ openApp }) => {
  test.setTimeout(120_000);
  const reply = longReply(60); // 240 blocks, about 14,000 characters
  const results: Record<string, unknown> = { characters: reply.text.length, blocks: reply.blocks.length };
  for (const mode of ["bilingual", "translation"] as const) {
    const page = await openWithReply(openApp, reply, { viewport: { width: 1280, height: 900 } });
    await page.evaluate((m) => localStorage.setItem("translate.replyMode", m), mode);
    await serveTranslation(page, reply, { firstToken: 100, pace: 8, piece: 8 });
    results[mode] = await frames(page, async () => {
      await translateButton(page).click();
      await expect(translateButton(page)).toHaveAttribute("aria-label", "查看原文", { timeout: 90_000 });
    });
  }
  writeFileSync(test.info().outputPath("frames.json"), JSON.stringify(results, null, 2));
  console.log(`reply translation frames: ${JSON.stringify(results)}`);
  for (const mode of ["bilingual", "translation"] as const) {
    const r = results[mode] as { p95: number; over50: number; frames: number };
    expect(r.p95, `${mode} p95 frame`).toBeLessThan(50);
    expect(r.over50 / r.frames, `${mode} share of frames over 50 ms`).toBeLessThan(0.05);
  }
});

test("time from the click to the first translated word", async ({ openApp }) => {
  const page = await openWithReply(openApp, REPLY, { viewport: { width: 1280, height: 900 } });
  const modelFirstToken = 300;
  await serveTranslation(page, REPLY, { firstToken: modelFirstToken, pace: 40 });
  await page.evaluate(() => {
    const w = window as unknown as { __clicked?: number; __first?: number };
    document.addEventListener("click", () => { w.__clicked ??= performance.now(); }, { capture: true });
    new MutationObserver(() => {
      if (w.__first === undefined && document.querySelector("[data-reply-translation-slot][lang]")?.textContent) w.__first = performance.now();
    }).observe(document.body, { subtree: true, childList: true, characterData: true });
  });
  await translateButton(page).click();
  await expect(page.locator("[data-reply-translation-slot][lang]").first()).not.toBeEmpty();
  const ms = await page.evaluate(() => {
    const w = window as unknown as { __clicked: number; __first: number };
    return Math.round(w.__first - w.__clicked);
  });
  writeFileSync(test.info().outputPath("first-word.json"), JSON.stringify({ ms, modelFirstToken }));
  console.log(`reply translation first word: ${ms} ms after the click (the mock model's first token comes ${modelFirstToken} ms after the start)`);
  expect(ms).toBeLessThan(modelFirstToken + 700);
});


for (const theme of ["light", "dark"] as const) {
  test(`Settings › Translation sets how a reply's translation shows, ${theme}`, async ({ openApp }) => {
    const page = await openApp({ theme, viewport: { width: 1280, height: 900 } });
    await page.addInitScript(() => localStorage.setItem("persona.language", "zh-Hans"));
    await page.goto("/settings?tab=general");
    const select = page.getByRole("combobox", { name: "译文显示方式" });
    await expect(select).toHaveValue("bilingual");
    await expect(select.locator("option:checked")).toHaveText("原文和译文");
    const dir = process.env.REPLY_TRANSLATION_SHOTS;
    if (dir) {
      // From the Translation heading to the note under its groups, the heading at the top of the view.
      const heading = page.getByRole("heading", { name: "翻译", exact: true });
      await heading.evaluate((el) => el.scrollIntoView({ block: "center" }));
      const note = page.getByText("这些设置仅保存在当前浏览器中", { exact: false });
      const top = (await heading.boundingBox())!;
      const bottom = (await note.boundingBox())!;
      mkdirSync(dir, { recursive: true });
      await page.screenshot({ path: join(dir, `${theme}-settings.png`), clip: { x: top.x - 24, y: top.y - 20, width: bottom.x + bottom.width - top.x + 48, height: bottom.y + bottom.height - top.y + 40 } });
    }
    await select.selectOption("translation");
    expect(await page.evaluate(() => localStorage.getItem("translate.replyMode"))).toBe("translation");
  });
}
