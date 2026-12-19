// The Meetings page's Feishu meeting (docs/web/web.md "Meetings", Feishu meeting), as evidence for a reviewer: the
// picker with the upcoming meetings, with the one-tap calendar grant and while it waits for the owner to allow it in
// Feishu (the page as a link), the join card joining, in the meeting, waiting for the meeting and failed (in the hub's
// words, with what the hub says to offer: Try again, the password, the permissions' apply page as a link), and the bot's
// recording in the "recorded elsewhere" row; light and dark at desktop width, and the picker at phone width. Each moment
// sets the mock's mode first.
//
//   PORT=18760 MOCK_LARK_MEETING_JOIN=1 python3 scripts/mock/mock_hub.py
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18760 npx vite --host 127.0.0.1 --port 5173)
//   node web/e2e/lark-meeting-join.mjs http://127.0.0.1:5173 http://127.0.0.1:18760 <out directory> [en|zh-Hans|ja]
import { outDir, shoot } from "./capture/browser.mjs";

const [origin, hub, out, lang = "en"] = process.argv.slice(2);
if (!origin || !hub || !out) {
  console.log("usage: node web/e2e/lark-meeting-join.mjs <web origin> <mock hub origin> <out directory> [en|zh-Hans|ja]");
  process.exit(2);
}
outDir(out);

/** Sets the mock's mode (scripts/mock/lark_meeting_join_mock.py) after a reset. */
async function mode(query) {
  for (const path of ["/mock/reset", `/mock/lark-meeting-join?${query}`]) {
    const r = await fetch(`${hub}${path}`, { headers: { Authorization: "Bearer mock" } });
    if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`);
  }
}

/** The page with the Feishu meeting as its sound source; nothing may open a tab (window.open stubbed out). */
const setup = (source) => async (ctx) => {
  await ctx.addInitScript((s) => {
    localStorage.setItem("persona.meetings.source", s);
    window.open = () => null;
  }, source);
};

const settled = (page) => page.waitForTimeout(600);
const picker = async (page) => {
  await page.locator('[data-testid="lark-calendar"]').first().waitFor({ timeout: 30000 });
  await page.locator('[data-testid="lark-calendar"]:not([data-state="loading"])').first().waitFor({ timeout: 30000 });
};
const pickFirst = async (page) => {
  await page.locator('[data-testid="lark-event"]').first().click();
};
const join = (phase) => async (page) => {
  await pickFirst(page);
  await page.locator('[data-testid="meeting-start"]').click();
  await page.locator(`[data-testid="lark-join"][data-phase="${phase}"]`).waitFor({ timeout: 30000 });
};

const desktop = { w: 1280, h: 900, lang };
const phone = { w: 390, h: 844, lang };
let ok = true;

async function moment(name, query, { source = "lark", size = desktop, ready = picker, act, themes = ["light", "dark"] } = {}) {
  for (const theme of themes) {
    await mode(query);
    ok = (await shoot(origin, {
      name: `${name}-${lang}-${theme}`, out, path: "/meetings", theme,
      size: { ...size, setup: setup(source) },
      ready,
      act: async (page) => {
        if (act) await act(page);
        await settled(page);
      },
    })) && ok;
  }
}

await moment("a-picker-calendar", "calendar=ready", { act: pickFirst });
await moment("a-picker-phone", "calendar=ready", { size: phone, act: pickFirst });
await moment("b-picker-needs-grant", "calendar=needs_grant&grant_after=600");
await moment("b-picker-grant-pending", "calendar=grant_pending&grant_after=600", {
  ready: async (page) => {
    await picker(page);
    await page.locator('a[data-testid="lark-grant-open"]').waitFor({ timeout: 30000 });
  },
});
await moment("b-picker-number", "calendar=unavailable", {
  act: async (page) => {
    await page.locator('[data-testid="lark-number"]').fill("https://vc.feishu.cn/j/123456789");
    await page.locator('[data-testid="lark-password-toggle"]').click();
  },
});
await moment("c-joining", "join=joined&delay=20", { act: join("joining") });
// the card says it for a moment, then the recording's page opens: taken as soon as it shows
await moment("d-in-meeting", "join=joined", { act: async (page) => {
  await join("joined")(page);
} });
await moment("e-waiting", "join=waiting", { act: join("waiting") });
await moment("f-failed-agents", "join=failed&reason=agents_not_allowed", { act: join("failed") });
await moment("f-failed-password", "join=password", { act: join("failed") });
await moment("f-failed-permission", "join=failed&reason=no_permission", { act: join("failed") });
await moment("f-failed-permission-link", "join=failed&reason=no_permission&permissions=apply", {
  act: async (page) => {
    await join("failed")(page);
    await page.locator('[data-testid="lark-permissions"]').click();
    await page.locator('a[data-testid="lark-permissions-link"]').waitFor({ timeout: 30000 });
  },
});
await moment("g-elsewhere-lark", "join=joined", {
  source: "mic",
  ready: async (page) => {
    // the bot joined from another device: it lists as recording now
    const r = await fetch(`${hub}/api/v1/meetings/lark/join`, {
      method: "POST", headers: { Authorization: "Bearer mock", "Content-Type": "application/json" },
      body: JSON.stringify({ meeting_no: "123456789", event_id: "a1b2c3d4-0000-4000-8000-000000000001_1765785600" }),
    });
    if (!r.ok) throw new Error(`join: ${r.status}`);
    await page.reload();
    await page.locator('[data-testid="meeting-elsewhere"]').waitFor({ timeout: 40000 });
  },
});
console.log(ok ? "SHOOT: OK" : "SHOOT: FAIL");
process.exit(ok ? 0 : 1);
