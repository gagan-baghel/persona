import { chromium, type FullConfig } from "@playwright/test";

// A Chromium that finds no fonts draws no text: every text element is 0 px wide, Playwright reads it as hidden, and the
// specs fail as ten-second timeouts far from the cause (in 2026-12 a Linux test machine failed 24 of them this way,
// with fontconfig unable to find its configuration in a cleared environment). This draws one line before any spec runs
// and stops the run with what is missing.
export default async function fontsCheck(config: FullConfig): Promise<void> {
  const use = config.projects[0]?.use ?? {};
  const browser = await chromium.launch({ ...use.launchOptions, channel: use.channel });
  try {
    const page = await browser.newPage();
    await page.setContent('<span id="line" style="font: 16px sans-serif">Persona</span>');
    const width = await page.locator("#line").evaluate((element) => element.getBoundingClientRect().width);
    if (width === 0) {
      throw new Error(
        "Missing fonts: Chromium drew no text, so every spec would time out. Install fonts on this machine, or point " +
          "FONTCONFIG_FILE at a fonts.conf that lists some (fontconfig finds none when the environment is cleared).",
      );
    }
  } finally {
    await browser.close();
  }
}
