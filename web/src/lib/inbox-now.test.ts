import { registerTestMailbox } from "../test/mailbox-fixture";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { type InboxFilter, type InboxItem } from "./inbox";
import { matches } from "./inbox-list";
import { followWaitTarget, fromLine, nowText, rowMeta } from "./inbox-now";
import { handOffContext, sourceLine } from "./inbox-page";
import { taskID } from "./task-core-wire";

const LANGS = ["en", "zh-Hans", "ja"] as const;
type Lang = (typeof LANGS)[number];
type Follow = { who?: string; next?: string; check_at?: string };
type NowCase = {
  name: string;
  input: { item: InboxItem; follow_by_lang?: Partial<Record<Lang, Follow>> };
  expected: { text: Record<Lang, string>; time?: string };
};
type RowCase = { name: string; input: { item: InboxItem }; expected: { meta: Record<Lang, string> | null } };

const fixture = (name: string) => join(__dirname, "../../../spec/fixtures/inbox", name);
const nowCases = (JSON.parse(readFileSync(fixture("now.json"), "utf8")) as { cases: NowCase[] }).cases;
const rowCases = (JSON.parse(readFileSync(fixture("row.json"), "utf8")) as { cases: RowCase[] }).cases;
const filterCase = (JSON.parse(readFileSync(fixture("filters.json"), "utf8")) as {
  cases: {
    name: string;
    input: { items: InboxItem[]; settings: { source: string; kind: string; query: string } };
    expected: { groups: { rows: { id: string }[] }[] };
  }[];
}).cases.find((c) => c.name === "search_four_fields_only")!;

const item = (patch: Partial<InboxItem> = {}): InboxItem => ({
  id: "n-time", source: "chat", kind: "group", account: "chat", account_name: "Team chat", title: "A matter",
  preview: "Latest line", count: 1, tier: "action", ...patch,
});
const tomorrow: Record<Lang, string> = { en: "tomorrow", "zh-Hans": "明天", ja: "明日" };
const waitingAt = (lang: Lang, time: string) => ({
  en: `Waiting for Alex · look again ${time}`,
  "zh-Hans": `等Alex · ${time} 再看`,
  ja: `Alexを待っています · ${time}に再確認`,
})[lang];
const clock = (d: Date) => `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;

// The text depends on the machine's region and zone (formatLocale keeps the system's region when it is in the interface
// language, so an en_AU machine wrote "3 Jan" where the fixtures say "Jan 3", #7061): pin both for every case.
const realZone = process.env.TZ;
beforeEach(() => {
  vi.stubGlobal("navigator", { language: "en-US", languages: ["en-US"] });
  process.env.TZ = "UTC";
});

afterEach(async () => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  if (realZone === undefined) delete process.env.TZ;
  else process.env.TZ = realZone;
  await initI18n("zh-Hans");
}, 30_000);

registerTestMailbox();

for (const lang of LANGS) {
  describe(`nowText (${lang})`, () => {
    for (const c of nowCases) {
      it(c.name, async () => {
        await initI18n(lang);
        const input = { ...c.input.item };
        const translated = c.input.follow_by_lang?.[lang];
        if (translated) input.follow = { ...input.follow, ...translated };
        let expected = c.expected.text[lang];
        if (c.expected.time) {
          const at = new Date(c.expected.time);
          // Make the fixture's instant tomorrow in every test time zone, then check its local wall clock.
          vi.useFakeTimers();
          vi.setSystemTime(new Date(at.getFullYear(), at.getMonth(), at.getDate() - 1, 12));
          expected = expected.replace("{time}", `${tomorrow[lang]} ${clock(at)}`);
        }
        expect(nowText(input)).toBe(expected);
      });
    }

    it("labels automatically archived noise", async () => {
      await initI18n(lang);
      const words = { en: "Archived after inactivity", "zh-Hans": "因长时间无更新已归档", ja: "更新がないためアーカイブ済み" };
      expect(nowText(item({ now: "done_aged_out", done_by: "aged_out", done_at: "2026-12-05T00:00:00Z" }))).toBe(words[lang]);
    });

    it("uses the local clock today, tomorrow, and a date farther ahead", async () => {
      await initI18n(lang);
      vi.useFakeTimers();
      vi.setSystemTime(new Date(2026, 0, 1, 12));
      const at = (day: number) => new Date(2026, 0, day, 9, 5).toISOString();
      const waiting = (day: number) => nowText(item({ now: "waiting", follow: { who: "Alex", check_at: at(day) } }));
      expect(waiting(1)).toBe(waitingAt(lang, "09:05"));
      expect(waiting(2)).toBe(waitingAt(lang, `${tomorrow[lang]} 09:05`));
      expect(waiting(3)).toBe(waitingAt(lang, `${{ en: "Jan 3", "zh-Hans": "1月3日", ja: "1月3日" }[lang]} 09:05`));
    });

    it("formats explicit task and external_entity follow targets with fallback check_at while keeping counterparty/unknown unchanged", async () => {
      await initI18n(lang);
      vi.useFakeTimers();
      vi.setSystemTime(new Date(2026, 0, 1, 12));
      const tomorrowAt = new Date(2026, 0, 2, 9, 5).toISOString();
      const time = `${tomorrow[lang]} 09:05`;

      const taskLinked = item({
        now: "waiting",
        linked_tasks: [{ id: taskID("task-101"), title: "Ship OAuth fix", phase: "working", via: "link", link_state: "confirmed" }],
        follow: { target_kind: "task", task_id: " task-101 ", who: "OAuth work", check_at: tomorrowAt, next: "Share PR link" },
      });
      expect(nowText(taskLinked)).toBe({
        en: `Waiting on task: Ship OAuth fix · fallback check ${time}: Share PR link`,
        "zh-Hans": `等待任务：Ship OAuth fix · ${time} 兜底检查：Share PR link`,
        ja: `タスク待ち：Ship OAuth fix · ${time}に予備確認：Share PR link`,
      }[lang]);

      const taskNextNoCheckAt = item({
        now: "waiting",
        linked_tasks: [{ id: taskID("task-101"), title: "Ship OAuth fix", phase: "working", via: "link", link_state: "confirmed" }],
        follow: { target_kind: "task", task_id: "task-101", next: "Share PR link" },
      });
      expect(nowText(taskNextNoCheckAt)).toBe({
        en: "Waiting on task: Ship OAuth fix · Share PR link",
        "zh-Hans": "等待任务：Ship OAuth fix · Share PR link",
        ja: "タスク待ち：Ship OAuth fix · Share PR link",
      }[lang]);

      const taskWhoFallback = item({
        now: "waiting",
        follow: { target_kind: "task", task_id: "task-202", who: "Build pipeline" },
      });
      expect(nowText(taskWhoFallback)).toBe({
        en: "Waiting on task: Build pipeline",
        "zh-Hans": "等待任务：Build pipeline",
        ja: "タスク待ち：Build pipeline",
      }[lang]);

      const taskIdFallback = item({
        now: "waiting",
        follow: { target_kind: "task", task_id: "task-303", check_at: "not-a-date" },
      });
      expect(nowText(taskIdFallback)).toBe({
        en: "Waiting on task: task-303",
        "zh-Hans": "等待任务：task-303",
        ja: "タスク待ち：task-303",
      }[lang]);

      const externalNamed = item({
        now: "waiting",
        follow: { target_kind: "external_entity", external_ref: "github:pr/org/repo#88", who: "PR #88 CI", check_at: tomorrowAt, next: "Merge PR" },
      });
      expect(nowText(externalNamed)).toBe({
        en: `Waiting on external update: PR #88 CI · fallback check ${time}: Merge PR`,
        "zh-Hans": `等待外部进展：PR #88 CI · ${time} 兜底检查：Merge PR`,
        ja: `外部の進展待ち：PR #88 CI · ${time}に予備確認：Merge PR`,
      }[lang]);

      const externalNextNoCheckAt = item({
        now: "waiting",
        follow: { target_kind: "external_entity", external_ref: "github:pr/org/repo#88", who: "PR #88 CI", next: "Merge PR" },
      });
      expect(nowText(externalNextNoCheckAt)).toBe({
        en: "Waiting on external update: PR #88 CI · Merge PR",
        "zh-Hans": "等待外部进展：PR #88 CI · Merge PR",
        ja: "外部の進展待ち：PR #88 CI · Merge PR",
      }[lang]);

      const externalRefFallback = item({
        now: "waiting",
        follow: { target_kind: "external_entity", external_ref: "  github:pr/org/repo#99  " },
      });
      expect(nowText(externalRefFallback)).toBe({
        en: "Waiting on external update: github:pr/org/repo#99",
        "zh-Hans": "等待外部进展：github:pr/org/repo#99",
        ja: "外部の進展待ち：github:pr/org/repo#99",
      }[lang]);

      for (const follow of [
        { target_kind: "counterparty" as const, who: "Alex", check_at: tomorrowAt },
        { who: "Alex", check_at: tomorrowAt },
        { target_kind: "future_target" as const, who: "Alex", check_at: tomorrowAt },
        { target_kind: "task" as const, task_id: "   ", who: "Alex", check_at: tomorrowAt },
        { target_kind: "external_entity" as const, external_ref: "  ", who: "Alex", check_at: tomorrowAt },
      ]) {
        const current = item({ now: "waiting", follow });
        expect(followWaitTarget(current)).toBeUndefined();
        expect(nowText(current)).toBe(waitingAt(lang, time));
      }
    });
  });

  describe(`rowMeta (${lang})`, () => {
    for (const c of rowCases) {
      it(c.name, async () => {
        await initI18n(lang);
        expect(rowMeta(c.input.item)).toBe(c.expected.meta?.[lang] ?? fromLine(c.input.item));
      });
    }
  });
}

describe("older and newer hubs", () => {
  it("shows the source mailbox with the mail preview, including its translation", async () => {
    await initI18n("en");
    const mail = (mailbox?: string) => item({ source: "mail", kind: "mail", account: "demo", account_name: "Example mail", sender: "Alex", preview: "Update",
      mail: { account_id: "demo", mailbox, uids: [7] } });
    expect(rowMeta(mail("Projects/通知"))).toBe("Projects/通知 · Alex: Update");
    expect(rowMeta(mail("Projects/通知"), "Translated")).toBe("Projects/通知 · Alex: Translated");
    expect(sourceLine(mail("Projects/通知"))).toBe("Example mail · Projects/通知 · Alex");
    expect(handOffContext(mail()).text).toContain("INBOX");
    expect(rowMeta(mail(" INBOX "))).toBe(" INBOX  · Alex: Update");
    for (const mailbox of [undefined, "INBOX", "InBoX", ""]) {
      expect(rowMeta(mail(mailbox))).toBe("Alex: Update");
    }
  });

  it("leaves the app's own words in place without now or for an unknown key", () => {
    expect(nowText(item())).toBeUndefined();
    for (const now of ["a_future_state", "tomorrow", "next", "look_again", "waiting_anyone", "failed_plain"]) {
      expect(nowText(item({ now })), now).toBeUndefined();
    }
  });
});

describe("search", () => {
  it("adds where without changing the four-fields fixture's other boundaries", () => {
    const settings: InboxFilter = filterCase.input.settings;
    const matched = filterCase.input.items.filter((it) => matches(it, settings)).map((it) => it.id);
    expect(matched).toEqual(filterCase.expected.groups.flatMap((g) => g.rows.map((r) => r.id)));
    const base = filterCase.input.items[0];
    expect(matches({ ...base, where: "Launch group" }, { ...settings, query: "launch" })).toBe(true);
    expect(matches(base, { ...settings, query: "launch" })).toBe(false);
  });
});
