// The one time rule for past moments (#23234; docs/design/DESIGN_SYSTEM.md "5.8 Times"): the shared case table
// spec/fixtures/time-rule/cases.json, which the iPhone tests too, gives each moment's form; the words in each
// language are this client's and are asserted here.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { when, whenExact, whenForm, type WhenForm } from "./format";

type Case = {
  name: string;
  input: { now: string; time_zone: string; at: string };
  expected: { form: "just_now" | "minutes" | "hours" | "date"; count?: number; date?: string; shows_year?: boolean };
};
const { cases } = JSON.parse(readFileSync(join(__dirname, "../../../spec/fixtures/time-rule/cases.json"), "utf8")) as { version: number; cases: Case[] };

const LANGS = ["en", "zh-Hans", "ja"] as const;
type Lang = (typeof LANGS)[number];

/** The words each language writes for a form (the date ones: Dec 4 and Dec 30, 2025, the only dates in the table). */
function words(e: Case["expected"], lang: Lang): string {
  const n = e.count ?? 0;
  switch (e.form) {
    case "just_now":
      return { en: "Just now", "zh-Hans": "刚刚", ja: "たった今" }[lang];
    case "minutes":
      return { en: n === 1 ? "1 minute ago" : `${n} minutes ago`, "zh-Hans": `${n} 分钟前`, ja: `${n}分前` }[lang];
    case "hours":
      return { en: n === 1 ? "1 hour ago" : `${n} hours ago`, "zh-Hans": `${n} 小时前`, ja: `${n}時間前` }[lang];
    case "date": {
      const [y, m, d] = e.date!.split("-").map(Number);
      const month = new Date(Date.UTC(y, m - 1, 15)).toLocaleString("en-US", { month: "short", timeZone: "UTC" });
      return e.shows_year
        ? { en: `${month} ${d}, ${y}`, "zh-Hans": `${y}年${m}月${d}日`, ja: `${y}年${m}月${d}日` }[lang]
        : { en: `${month} ${d}`, "zh-Hans": `${m}月${d}日`, ja: `${m}月${d}日` }[lang];
    }
  }
}

function form(e: Case["expected"]): WhenForm {
  if (e.form === "date") return { form: "date", showsYear: e.shows_year! };
  if (e.form === "just_now") return { form: "just_now" };
  return { form: e.form, count: e.count! };
}

const savedTZ = process.env.TZ;
beforeEach(() => {
  // dates follow the system's region when its language is the interface's: pin it, as inbox-now.time.test.ts does
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["en-US"]);
});
afterEach(async () => {
  vi.restoreAllMocks();
  await initI18n("zh-Hans");
});
afterAll(() => {
  if (savedTZ === undefined) delete process.env.TZ;
  else process.env.TZ = savedTZ;
});

describe("time rule (shared cases.json)", () => {
  it("has the decided cases: the eight moments of the design and the edges", () => {
    expect(cases.length).toBeGreaterThanOrEqual(12);
    expect(new Set(cases.map((c) => c.name)).size).toBe(cases.length);
  });

  for (const c of cases) {
    describe(c.name, () => {
      it("has its form", () => {
        process.env.TZ = c.input.time_zone;
        expect(whenForm(Date.parse(c.input.at), Date.parse(c.input.now))).toEqual(form(c.expected));
      });
      for (const lang of LANGS) {
        it(`reads in ${lang}`, async () => {
          process.env.TZ = c.input.time_zone;
          await initI18n(lang);
          expect(when(c.input.at, Date.parse(c.input.now))).toBe(words(c.expected, lang));
        });
      }
    });
  }
});

describe("when", () => {
  it("is empty without a valid time", () => {
    expect(when(undefined)).toBe("");
    expect(when("not a time")).toBe("");
    expect(whenExact(undefined)).toBe("");
  });

  it("treats Go zero time, year 1 dates, and Unix epoch sentinel as empty", async () => {
    process.env.TZ = "America/Los_Angeles";
    for (const lang of LANGS) {
      await initI18n(lang);
      for (const bad of ["0001-01-01T00:00:00Z", "0001-12-31T23:59:59Z", "1970-01-01T00:00:00Z"]) {
        expect(when(bad, Date.parse("2026-12-06T10:00:00Z")), `${lang} ${bad}`).toBe("");
        expect(whenExact(bad), `${lang} exact ${bad}`).toBe("");
      }
    }
  });

  // The owner's screenshot (2026-12-07): a sidebar row drew "2001年1月1日". That is the Apple reference date's zero
  // (`Date(timeIntervalSinceReferenceDate: 0)`), a placeholder an Apple client sends for "no time"; Apple's own
  // `isMeaningful` floors at 2000-01-01 and lets it through, so the web floors later (lib/times.ts, 2020) and a row
  // never draws a pseudo-date. Any real placeholder before 2020 is a "no time" too.
  it("treats the Apple reference-date zero (2001-01-01) and other pre-2020 placeholders as empty", async () => {
    process.env.TZ = "Asia/Shanghai";
    for (const lang of LANGS) {
      await initI18n(lang);
      for (const bad of ["2001-01-01T00:00:00Z", "2001-12-31T23:59:59Z", "2019-12-31T23:59:59Z"]) {
        expect(when(bad, Date.parse("2026-12-06T10:00:00Z")), `${lang} ${bad}`).toBe("");
        expect(whenExact(bad), `${lang} exact ${bad}`).toBe("");
      }
    }
  });

  it("gives the exact moment for hover and screen readers", async () => {
    process.env.TZ = "Asia/Shanghai";
    await initI18n("en");
    expect(whenExact("2026-12-04T14:41:00+08:00")).toBe("Dec 4, 2026, 2:41 PM");
  });
});
