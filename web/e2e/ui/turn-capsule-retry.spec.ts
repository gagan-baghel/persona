import { test, expect, AGENT_SESSION, AT, MACHINE, MAIN_ID, MAIN_SESSION, type OpenAppFn } from "./fixtures/mock-hub";

// A Persona conversation whose model request failed and is being retried (#30411): its live capsule says so in place of
// "Replying…". In a narrow chat column the steps done and the time give their place to the retry and its reason.

const WORKING = { ...MAIN_SESSION, state: "working", status: "working", state_since: AT };
const ITEMS = [
  { id: "u1", seq: 1, role: "user", kind: "text", text: "Plan a weekend trip", ts: AT },
  { id: "t1", seq: 2, role: "assistant", kind: "tool_use", tool_use_id: "call-1", tool_name: "WebSearch", tool_input: { query: "weekend trips" }, ts: AT },
  { id: "r1", seq: 3, role: "user", kind: "tool_result", tool_use_id: "call-1", text: "Three ideas.", ts: AT },
];
const RETRY_LINE = {
  en: "Retrying (#1) · The connection to the model service dropped…",
  "zh-Hans": "正在重试（第 1 次）· 和模型服务的连接断了…", // i18n-ignore: the zh-Hans catalog's words
};
// What a phone-width line still shows: the retry and the start of its reason. Beside the progress it showed only
// "Retrying (#1)…" (#30411).
const NARROW_SHOWS = { en: "Retrying (#1) · The connection", "zh-Hans": "正在重试（第 1 次）· 和模型服务的连接" }; // i18n-ignore

async function openRetryingChat(openApp: OpenAppFn, width: number, language: keyof typeof RETRY_LINE) {
  let push: ((message: Record<string, unknown>) => void) | undefined;
  const page = await openApp({
    viewport: { width, height: 800 },
    features: ["session_live"],
    storage: { "persona.language": language },
    apiOverride(path) {
      if (path === "/sessions") return { sessions: [WORKING, AGENT_SESSION] };
      if (path === "/assistant") return { machine_id: MACHINE.id, main: MAIN_ID, conversations: [WORKING], tasks: [], memory: [] };
      if (path === `/sessions/${MACHINE.id}/${MAIN_ID}`) return { session: WORKING };
      if (path === `/sessions/${MACHINE.id}/${MAIN_ID}/items`) return { items: ITEMS, has_more: false };
      return undefined;
    },
    onSocketMessage(_, send) {
      push = send;
    },
  });
  const capsule = page.locator('[data-work-group="live"] .turn-capsule').first();
  await expect(capsule).toBeVisible();
  await expect.poll(() => Boolean(push)).toBe(true);
  const progress = capsule.locator('[data-slot="meta"]');
  // the steps done and the time are shown before any retry, whatever the width
  await expect(progress).toHaveAttribute("data-open", "true");
  await expect.poll(() => progress.evaluate((el) => el.getBoundingClientRect().width)).toBeGreaterThan(0);
  push!({
    type: "live",
    machine_id: MACHINE.id,
    session_id: MAIN_ID,
    live: { verb: "Generating", at: AT, retry_error: "stream reading error: unexpected EOF", retry_attempt: 2 },
  });
  const label = capsule.locator(".turn-verb-box > span:not([aria-hidden])");
  await expect(label).toHaveText(RETRY_LINE[language]);
  return { capsule, progress, label };
}

for (const language of ["en", "zh-Hans"] as const) {
  test(`a phone-width chat gives the progress's place to the retry and its reason (${language})`, async ({ openApp }) => {
    const { capsule, progress, label } = await openRetryingChat(openApp, 390, language);
    await expect.poll(() => progress.evaluate((el) => el.getBoundingClientRect().width)).toBe(0);
    // nothing is left between the line and the disclosure arrow, and the capsule stays on screen
    const chevron = capsule.locator('[data-slot="chev"]');
    const [box, line, arrow] = await Promise.all([capsule.boundingBox(), label.boundingBox(), chevron.boundingBox()]);
    expect(arrow!.x - (line!.x + line!.width)).toBeLessThanOrEqual(8);
    expect(box!.x + box!.width).toBeLessThanOrEqual(390);
    // the line's room holds the retry and the start of its reason before the ellipsis
    const room = await label.evaluate((el, shows) => {
      const probe = el.cloneNode() as HTMLElement;
      probe.textContent = `${shows}…`;
      Object.assign(probe.style, { position: "absolute", visibility: "hidden", maxWidth: "none" });
      el.parentElement!.append(probe);
      const need = probe.scrollWidth;
      probe.remove();
      return { have: el.clientWidth, need };
    }, NARROW_SHOWS[language]);
    expect(room.have).toBeGreaterThanOrEqual(room.need);
  });
}

test("a wide chat keeps the progress beside the retry", async ({ openApp }) => {
  const { progress, label } = await openRetryingChat(openApp, 1280, "en");
  await expect(progress).toHaveAttribute("data-open", "true");
  await expect.poll(() => progress.evaluate((el) => el.getBoundingClientRect().width)).toBeGreaterThan(0);
  await expect.poll(() => label.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
});
