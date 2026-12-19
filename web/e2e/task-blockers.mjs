// Tasks that wait for other tasks, and a to-do with no other home (#26743): the Tasks list says what a task is blocked
// by, its page links the task it waits for and the tasks it blocks, the owner adds a blocker by picking a task, and a
// to-do the assistant made while Personal To-dos is off opens in Tasks.
//
// Start the mock hub with MOCK_CORE_TASKS=1 MOCK_TASK_BLOCKERS=1 MOCK_PERSONAL_TODOS=off and `npx vite` against it, then
//
//   node web/e2e/task-blockers.mjs <web URL> [--shots <dir>] [--before] [--lang <language>] [--executable <chromium>]
//
// --before only takes the screenshots (MOCK_TASK_BLOCKERS=before, an app from before #26743): nothing is checked.
// --lang zh-Hans (or ja) takes the screenshots in that language, checking nothing either.
// Screenshots: wide (1440×900) and phone (390×844), light and dark.
import { chromium } from "playwright-core";
import { mkdirSync } from "node:fs";
import { join } from "node:path";

const args = process.argv.slice(2);
const base = (args.find((a) => !a.startsWith("--") && /^https?:/.test(a)) || "http://127.0.0.1:5173").replace(/\/$/, "");
const opt = (name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : undefined;
};
const shots = opt("--shots");
const lang = opt("--lang") || "en";
const before = args.includes("--before");
const shotsOnly = before || lang !== "en";
const executablePath = opt("--executable") || process.env.PERSONA_E2E_CHROMIUM || "/usr/bin/google-chrome";
if (shots) mkdirSync(shots, { recursive: true });

const failures = [];
const check = (ok, what) => {
  if (!ok) failures.push(what);
  console.log(`${ok ? "ok  " : "FAIL"} ${what}`);
};

const sizes = [
  { name: "wide", width: 1440, height: 900 },
  { name: "phone", width: 390, height: 844 },
];
const browser = await chromium.launch({ executablePath, headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
try {
  for (const theme of ["light", "dark"]) {
    for (const size of sizes) {
      const ctx = await browser.newContext({ viewport: { width: size.width, height: size.height }, deviceScaleFactor: 2, colorScheme: theme });
      await ctx.addInitScript(([t, l]) => {
        localStorage.setItem("persona.token", "mock");
        localStorage.setItem("persona.language", l);
        localStorage.setItem("persona.theme", t);
      }, [theme, lang]);
      const page = await ctx.newPage();
      const tag = `${before ? "before" : "after"}${lang === "en" ? "" : `-${lang}`}-${size.name}-${theme}`;
      const shot = async (what) => {
        if (shots) await page.screenshot({ path: join(shots, `${tag}-${what}.png`) });
      };
      const settle = () => page.waitForTimeout(600);
      await mock(page, "/mock/reset");

      // The list: the blocked task says what blocks it; the to-do the assistant made is there too.
      await page.goto(`${base}/tasks`);
      await page.getByText("Generate the report").first().waitFor({ timeout: 15000 });
      await settle();
      await shot("list");
      if (!shotsOnly) {
        const row = page.locator("[data-task-row='todo_demo_report']").first();
        check(/Blocked by Organize the test data/.test(await row.innerText()), `${tag}: the list row says what blocks it`);
        check(await page.getByText("Release check").count() > 0, `${tag}: the to-do made while Personal To-dos is off is listed`);
        check(await page.getByText(/gate/i).count() === 0, `${tag}: the list never says gate`);
      }

      // Search finds it.
      const search = page.getByPlaceholder(/Search tasks/i).first();
      if (await search.count()) {
        await search.fill("Release");
        await settle();
        await shot("search");
        if (!shotsOnly) check(await page.getByText("Release check").count() > 0, `${tag}: title search finds it`);
        await search.fill("");
      }

      // Its link opens it where the owner looks.
      await page.goto(`${base}/todos?id=todo_demo_release`);
      await (before
        ? page.waitForTimeout(3000)
        : page.getByRole("heading", { name: "Release check" }).first().waitFor({ timeout: 15000 }).catch(() => undefined));
      await settle();
      await shot("release-link");
      if (!shotsOnly) {
        check(/\/tasks\/todo_demo_release/.test(page.url()), `${tag}: the to-do's link opens Tasks (${page.url()})`);
        check(await page.getByText(/isn't on yet/i).count() === 0, `${tag}: no "isn't on yet" page`);
      }

      // The blocked task's page: Blocked by <title>, a link; plain buttons.
      await page.goto(`${base}/tasks/todo_demo_report`);
      await page.getByRole("heading", { name: "Generate the report" }).first().waitFor({ timeout: 15000 });
      await settle();
      await shot("blocked-detail");
      if (!shotsOnly) {
        const link = page.getByRole("link", { name: "Organize the test data" }).first();
        check(await link.count() > 0, `${tag}: the page links the task it waits for`);
        check(await page.getByText(/todo_demo_prep/).count() === 0, `${tag}: no raw id on the page`);
        for (const word of [/\bgate\b/i, /Satisfy/, /Bind external run/]) {
          check(await page.getByText(word).count() === 0, `${tag}: the page never says ${word}`);
        }
        if (await link.count()) {
          await link.click();
          await page.waitForTimeout(800);
          check(/\/tasks\/todo_demo_prep/.test(page.url()), `${tag}: the link opens the prerequisite (${page.url()})`);
          const blocks = page.getByTestId("task-blocks-section");
          check(/Generate the report/.test(await blocks.innerText().catch(() => "")), `${tag}: the prerequisite's page lists what it blocks`);
          await settle();
          await shot("prerequisite-detail");
        }

        // The owner makes the waiting task wait for another task: pick it by title, no id to type.
        await page.goto(`${base}/tasks/todo_demo_release`);
        await page.getByRole("heading", { name: "Release check" }).first().waitFor({ timeout: 15000 });
        await page.getByRole("button", { name: /Add blocker/ }).first().click();
        await page.getByPlaceholder(/Search tasks/i).last().fill("Generate");
        await settle();
        await shot("picker");
        await page.getByRole("option", { name: /Generate the report/ }).first().click();
        await page.waitForTimeout(1200);
        const section = page.getByTestId("task-gates-section");
        check(/Generate the report/.test(await section.innerText().catch(() => "")), `${tag}: the picked task shows as a blocker`);
        await shot("picked");
      }
      await ctx.close();
    }
  }
} finally {
  await browser.close();
}

async function mock(page, path) {
  const hub = process.env.MOCK_HUB_URL;
  if (hub) await page.request.get(`${hub}${path}`).catch(() => undefined);
}

if (failures.length) {
  console.log(`task-blockers: FAIL (${failures.length})`);
  process.exit(1);
}
console.log(`task-blockers: ${shotsOnly ? "screenshots taken" : "all checks pass"}`);
