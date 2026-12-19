// The Inbox History list under the keyboard (#23907), as evidence for a reviewer: the same three moments on both
// sides of a change — walk down two rows, Enter, Esc.
//
//   web/e2e/capture/before-after.sh <before worktree> <after worktree> web/e2e/inbox-history-keys.mjs <out directory>
//
// with MOCK_NOTIFICATIONS=1 MOCK_ANSWERED_VIA=1 in the environment, so the list holds routine runs, a notice and
// answered permission cards. Called directly it takes <origin> <out directory> <tag>.
import { outDir, shoot } from "./capture/browser.mjs";

const [origin, out, tag = "after"] = process.argv.slice(2);
if (!origin || !out) {
  console.log("usage: node web/e2e/inbox-history-keys.mjs <origin> <out directory> [before|after]");
  process.exit(2);
}
outDir(out);

const ready = async (page) => {
  await page.locator("[data-notifications-list], [data-notifications-empty]").first().waitFor({ timeout: 30000 });
  await page.waitForTimeout(1800);
  // the reader's hands are on the keyboard from the first row on
  await page.locator("[data-notification-open]").first().focus();
};
const down2 = async (page) => {
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("ArrowDown");
  await page.waitForTimeout(400);
};
const moment = (name, act) => ({ name: `${tag}-keys-${name}`, out, path: "/inbox?view=history", ready, act });

let ok = true;
ok = (await shoot(origin, moment("walk", down2))) && ok;
ok = (await shoot(origin, moment("enter", async (page) => {
  await down2(page);
  await page.keyboard.press("Enter");
  await page.waitForTimeout(700);
}))) && ok;
ok = (await shoot(origin, moment("esc", async (page) => {
  await down2(page);
  await page.keyboard.press("Enter");
  await page.waitForTimeout(700);
  await page.keyboard.press("Escape");
  await page.waitForTimeout(500);
}))) && ok;
console.log(ok ? "SHOOT: OK" : "SHOOT: FAIL");
process.exit(ok ? 0 : 1);
