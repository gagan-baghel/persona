// @vitest-environment jsdom
// Token usage (#10042): the totals, the calendar with only a picked day's line, the last 7 days by the hour, by
// computer (a removed one named so), by agent (marks and names; usage kept before the hub counted agents apart reads
// "not split"; none from an older hub) and by kind; the calendar card's line opens it in a dialog.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hub = vi.hoisted(() => ({ calls: [] as string[], agents: true, projects: true, models: true, down: false, idle: false, dayParts: true, rangeParts: false }));
vi.mock("../../lib/api", async (orig) => {
  const real = await orig<typeof import("../../lib/api")>();
  return {
    ...real,
    api: (path: string) => {
      hub.calls.push(path);
      if (hub.down) return Promise.reject(new Error("hub unreachable"));
      if (path === "/usage/projects") {
        if (!hub.projects) return Promise.reject(new real.ApiError(404, "not found", {}));
        if (!hub.models) return Promise.resolve({ usage: { zone: "UTC", stored: true, ranges: PROJECT_RANGES_FIXTURE.map(({ models: _, ...r }) => r) } });
        if (hub.rangeParts) {
          const parts = { machines: [{ key: "box", name: "Today box", tokens: { cache_read: 100 } }], agents: [{ key: "claude", tokens: { cache_read: 100 } }] };
          return Promise.resolve({ usage: { zone: "UTC", stored: true, ranges: PROJECT_RANGES_FIXTURE.map((r) => ({ ...r, ...parts })) } });
        }
        return Promise.resolve({ usage: { zone: "UTC", stored: true, ranges: PROJECT_RANGES_FIXTURE, model_days: MODEL_DAYS_FIXTURE, model_hours: MODEL_HOURS_FIXTURE } });
      }
      if (path.startsWith("/usage/projects/detail")) return Promise.resolve({ usage: PROJECT_DETAIL_FIXTURE });
      if (path.startsWith("/usage/day?")) {
        if (!hub.dayParts) return Promise.reject(new real.ApiError(404, "not found", {}));
        const date = new URLSearchParams(path.split("?")[1]).get("date")!;
        const tokens = { cache_read: 900_000_000 };
        // the 16th ran on six computers: four slices and Other
        const machines = date === "2026-11-16"
          ? ["Studio", "Server", "Laptop", "Mini", "Pi", "Box"].map((name, i) => ({ key: name, name, tokens: { cache_read: 600_000_000 - i * 100_000_000 } }))
          : [{ key: "a", name: "Studio", tokens }];
        return Promise.resolve({
          usage: { date, zone: "UTC", stored: true, total: tokens, machines, models: [{ key: "claude-opus-5-5", tokens }] },
        });
      }
      if (path === "/launchers") return Promise.resolve({ launchers: [{ name: "claude-max", display_name: "Anthropic 订阅" }, { name: "kimi" }] });
      if (path.startsWith("/usage/days")) {
        const days = hub.idle
          ? [{ date: "2026-11-16" }, { date: "2026-11-17" }]
          : [
              { date: "2026-11-16", in: 1, out: 2_000_000, cache_write: 30_000_000, cache_read: 5_800_000_000 },
              { date: "2026-11-17", cache_read: 3_200_000_000 },
            ];
        return Promise.resolve({ usage: { zone: "UTC", stored: true, days } });
      }
      const hours = [
        { t: 0, date: "2026-11-16", hour: 9, cache_read: 900_000_000 },
        { t: 3600, date: "2026-11-17", hour: 0, cache_read: 100_000_000, out: 5_000 },
      ];
      return Promise.resolve({
        usage: {
          zone: "UTC",
          stored: true,
          hours,
          machines: [
            { id: "a", name: "Studio", cache_read: 700_000_000 },
            { id: "gone", name: "", cache_read: 300_000_000 },
          ],
          ...(hub.agents
            ? {
                agents: [
                  { agent: "claude", cache_read: 600_000_000 },
                  { agent: "codex", cache_read: 250_000_000, out: 5_000 },
                  { agent: "", cache_read: 150_000_000 },
                ],
              }
            : {}),
          total: { in: 10, out: 5_000, cache_write: 2_000, cache_read: 1_000_000_000 },
        },
      });
    },
  };
});

import TokenUsage from "./TokenUsagePage";
import TokenCalendar, { pageCell } from "./TokenCalendar";
import TokenSection from "../machines/TokenSection";

// Today's, the last 3 and the last 7 days' projects (#16530): one repository on two computers, one without a remote,
// a folder, the assistant, and the week's not-split part.
const repo = (tokens: number, share: number, machines = 2) => ({
  key: "git:github.com/acme/app", kind: "repo", group: "development", name: "acme/app", host: "github.com", machines, share, tokens: { cache_read: tokens },
});
// By model (#23284): the week's five largest named models have slots 1–5, the rest and "" are Other (0).
const model = (key: string, slot: number, share: number, tokens: Record<string, number>) => ({ key, slot, share, tokens });
const WEEK_MODELS = [
  model("claude-opus-5-5", 1, 0.5, { in: 2, cache_write: 8, cache_read: 480, out: 10, req: 12 }),
  model("gpt-5.5-codex", 2, 0.2, { cache_read: 200 }),
  model("claude-sonnet-5-5", 3, 0.1, { cache_read: 100 }),
  model("", 0, 0.05, { cache_read: 50 }),
  model("claude-haiku-5-5", 4, 0.05, { cache_read: 50 }),
  model("gemini-3-pro", 5, 0.04, { cache_read: 40 }),
  model("kimi-k3", 0, 0.03, { cache_read: 30 }),
  model("glm-5", 0, 0.03, { cache_read: 30 }),
];
const MODEL_DAYS_FIXTURE = ["2026-11-11", "2026-11-12", "2026-11-13", "2026-11-14", "2026-11-15", "2026-11-16", "2026-11-17"].map((date, i) => ({
  date,
  slots: [10, 100 - 10 * i, 10 * i, 5, 5, 5],
}));
const MODEL_HOURS_FIXTURE = [0, 1, 2].map((hour) => ({ t: hour * 3600, hour, slots: [0, 10, 20 * hour, 0, 0, 0] }));
const PROJECT_RANGES_FIXTURE = [
  { days: 1, total: { cache_read: 100 }, not_split: {}, projects: [repo(100, 1, 1)], models: [model("gpt-5.5-codex", 2, 0.7, { cache_read: 70 }), model("claude-opus-5-5", 1, 0.3, { cache_read: 30 })] },
  {
    days: 3,
    total: { cache_read: 400 },
    not_split: {},
    projects: [repo(300, 0.75), { key: "assistant", kind: "assistant", group: "other", name: "", machines: 1, share: 0.25, tokens: { cache_read: 100 } }],
    models: [model("claude-opus-5-5", 1, 1, { cache_read: 400 })],
  },
  {
    days: 7,
    total: { cache_read: 1000 },
    not_split: { cache_read: 100 },
    models: WEEK_MODELS,
    projects: [
      repo(500, 0.5),
      { key: "folder:trip", kind: "folder", group: "other", name: "Trip", machines: 1, share: 0.2, tokens: { cache_read: 200 } },
      { key: "local:0123", kind: "local", group: "development", name: "scratch", host: "", machines: 1, share: 0.1, tokens: { cache_read: 100 } },
      { key: "home", kind: "home", group: "other", name: "", machines: 1, share: 0.1, tokens: { cache_read: 100 } },
    ],
  },
];
const breakdown = (days: number, tokens: number) => ({
  days,
  total: { in: 10, cache_read: tokens, req: 42 },
  share: 0.5,
  cache_hit: 0.93,
  machines: [{ key: "a", name: "Studio", tokens: { cache_read: tokens - 1 } }, { key: "gone", tokens: { cache_read: 1 } }],
  agents: [{ key: "claude", tokens: { cache_read: tokens } }],
  models: [{ key: "claude-opus-5-5", tokens: { cache_read: tokens } }],
  launchers: [{ key: "claude-max", tokens: { cache_read: tokens - 2 } }, { key: "kimi", tokens: { cache_read: 1 } }, { key: "", tokens: { cache_read: 1 } }],
  places: [
    { machine: "a", machine_name: "Studio", place: "~/code/app", tokens: { cache_read: tokens / 2 } },
    { machine: "a", machine_name: "Studio", place: "~/code/app-wt/feature", worktree: true, tokens: { cache_read: tokens / 2 } },
  ],
});
const PROJECT_DETAIL_FIXTURE = {
  zone: "UTC",
  stored: true,
  project: repo(500, 0.5),
  ranges: [breakdown(1, 100), breakdown(3, 300), breakdown(7, 500)],
  days: ["2026-11-11", "2026-11-12", "2026-11-13", "2026-11-14", "2026-11-15", "2026-11-16", "2026-11-17"].map((date, i) => ({ date, tokens: { cache_read: 10 * i } })),
  hours: [0, 1, 2].map((hour) => ({ t: hour * 3600, hour, tokens: { cache_read: hour } })),
};

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  hub.calls = [];
  hub.agents = true;
  hub.projects = true;
  hub.models = true;
  hub.down = false;
  hub.idle = false;
  hub.dayParts = true;
  hub.rangeParts = false;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  globalThis.ResizeObserver ??= class {
    observe() {}
    disconnect() {}
    unobserve() {}
  } as unknown as typeof ResizeObserver;
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function show(node: React.ReactNode) {
  await act(async () => root.render(node));
  await act(async () => {});
}

describe("TokenUsagePage", () => {
  it("reads a year of days and the week by the hour, and shows every section", async () => {
    await show(<TokenUsage />);
    // the year, the week by the hour, the projects, and the last day's computers and models (the day panel)
    expect(hub.calls.sort()).toEqual(["/usage/day?date=2026-11-17", "/usage/days?days=371", "/usage/hours?days=7", "/usage/projects"]);
    const page = host.querySelector("[data-token-usage-page]")!;
    const text = page.textContent ?? "";
    // the tests run in Chinese; today's total is the summary card's above, not a tile here again
    expect(page.querySelector('[data-tu="tiles"]')).toBeNull();
    expect(page.querySelector('[data-tc-stat="last_7"]')?.textContent).toContain("近 7 天");
    expect(page.querySelector('[data-tc-stat="last_30"]')?.textContent).toContain("近 30 天");
    for (const s of ["今天", "每天", "每小时", "按类别"]) expect(text).toContain(s);
    // one breakdown card, one range picker, every split laid out at once, no tabs (no By project without a project
    // to open): by computer and by agent on the left; by kind, the hours and by model on the right
    const card = page.querySelector<HTMLElement>('[data-tu="breakdown"]')!;
    expect(card.querySelectorAll("[role=radiogroup]")).toHaveLength(1);
    expect(card.querySelector("[data-tu-views]")).toBeNull();
    const parts = (col: string) => [...card.querySelectorAll<HTMLElement>(`${col} > [data-tu]`)].map((p) => p.dataset.tu);
    expect(parts(".tu-break-main")).toEqual(["machines", "agents"]);
    expect(parts(".tu-break-side")).toEqual(["kinds", "hours", "models"]);
    const machines = card.querySelector("[data-tu=machines]")!.textContent;
    expect(machines).toContain("Studio");
    expect(machines).toContain("已移除的电脑");
    const agents = card.querySelector("[data-tu=agents]")!;
    expect(agents.textContent).toContain("Claude Code");
    expect(agents.textContent).toContain("Codex");
    expect(agents.textContent).toContain("未区分（更新前）");
    expect(agents.querySelectorAll("[data-agent-mark]")).toHaveLength(2); // the not-split row has no mark
    // the calendar on the page has no totals line, only a picked day's
    expect(page.querySelector("[data-token-calendar-line]")).toBeNull();
    // what the count is and what an hour's square is: behind an ⓘ by their titles, not lines on the page
    expect(text).not.toContain("与本页顶部「今日 Token」的统计一致");
    expect(text).not.toContain("每个方格代表");
    const tip = page.querySelector<HTMLButtonElement>('[data-tu="kinds"] button[aria-label]')!;
    expect(tip.getAttribute("aria-label")).toContain("按类别");
    await act(async () => tip.click());
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(document.body.textContent).toContain("与本页顶部「今日 Token」的统计一致");
    });
    expect(page.querySelector('[data-tu="hours"] button[aria-label]')).not.toBeNull();
  });

  it("has no By agent from an older hub", async () => {
    hub.agents = false;
    await show(<TokenUsage />);
    expect(host.querySelector("[data-tu=machines]")).not.toBeNull();
    expect(host.querySelector("[data-tu=agents]")).toBeNull();
  });

  it("follows one range everywhere: a hub without the range's computers says so for today and shows the week's", async () => {
    await show(<TokenUsage onProject={() => {}} />);
    const card = host.querySelector<HTMLElement>('[data-tu="breakdown"]')!;
    const range = (name: string) => [...card.querySelectorAll<HTMLButtonElement>("[role=radio]")].find((b) => b.textContent === name)!;
    expect(card.querySelector("[data-tu=machines]")?.textContent).toContain("Studio"); // the week: the hours' computers
    expect(card.querySelectorAll("[data-tu=hours] .tu-grid > span").length).toBe(2 * 24); // the fixture's two days
    await act(async () => range("今天").click());
    expect(card.querySelector("[data-tu=machines] [data-tu-range-needs-update]")).not.toBeNull();
    expect(card.querySelector("[data-tu=agents] [data-tu-range-needs-update]")).not.toBeNull();
    expect(card.querySelectorAll("[data-tu=hours] .tu-grid > span").length).toBe(24); // today's row alone
    // by kind is the range's, from the projects' answer
    expect(card.querySelector("[data-tu=kinds]")?.textContent).toContain("100");
  });

  it("shows a range's computers and agents when the hub sends them", async () => {
    hub.rangeParts = true;
    await show(<TokenUsage onProject={() => {}} />);
    const card = host.querySelector<HTMLElement>('[data-tu="breakdown"]')!;
    const range = (name: string) => [...card.querySelectorAll<HTMLButtonElement>("[role=radio]")].find((b) => b.textContent === name)!;
    await act(async () => range("今天").click());
    expect(card.querySelector("[data-tu-range-needs-update]")).toBeNull();
    expect(card.querySelector("[data-tu=machines]")?.textContent).toContain("Today box");
    expect(card.querySelector("[data-tu=agents]")?.textContent).toContain("Claude Code");
  });

  it("an hour under the pointer or clicked says its tokens", async () => {
    await show(<TokenUsage />);
    const busy = [...host.querySelectorAll<HTMLElement>("span[data-tokens]")].find((s) => s.dataset.tokens === "900M")!;
    expect(busy).toBeDefined();
    act(() => busy.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    expect(host.textContent).toContain("900M token");
    act(() => busy.parentElement!.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: host })));
    expect(host.textContent).not.toContain("900M token");
    act(() => busy.click());
    expect(host.textContent).toContain("900M token");
  });
});

describe("Token usage's states", () => {
  it("shows the finished layout's shapes while it loads, not a spinner", async () => {
    act(() => root.render(<TokenUsage />));
    expect(host.querySelector("[data-token-skeleton]")?.getAttribute("role")).toBe("status");
    await act(async () => {});
    expect(host.querySelector("[data-token-skeleton]")).toBeNull();
  });

  it("says it could not reach the hub in a card with Retry, and reads again on it", async () => {
    hub.down = true;
    await show(<TokenUsage />);
    const card = host.querySelector("[data-token-failed]")!;
    expect(card.textContent).toContain("无法连接 Persona 服务器");
    hub.down = false;
    hub.calls = [];
    await act(async () => [...card.querySelectorAll("button")].find((b) => b.textContent === "重试")!.click());
    await act(async () => {});
    expect(hub.calls).toContain("/usage/days?days=371");
    expect(host.querySelector("[data-token-failed]")).toBeNull();
    expect(host.querySelector('[data-tu="days"]')).not.toBeNull();
  });

  it("says Each day has nothing yet inside its card when no day used any", async () => {
    hub.idle = true;
    await show(<TokenUsage />);
    const days = host.querySelector('[data-tu="days"]')!;
    expect(days.querySelector("[data-token-days-none]")?.textContent).toBe("这一年还没有 token 用量");
    expect(days.querySelector("[data-token-calendar]")).toBeNull();
  });
});

describe("the calendar on the page", () => {
  it("sizes its squares to a year of weeks across, within 12 to 18 px", () => {
    expect(pageCell(0)).toBe(12);
    expect(pageCell(500)).toBe(12); // a narrow card shows fewer weeks instead
    expect(pageCell(1000)).toBe(15);
    expect(pageCell(2400)).toBe(18);
  });

  it("names the day under the pointer over its square", async () => {
    await show(<TokenUsage />);
    const day = host.querySelector<HTMLElement>('[data-token-calendar] [data-day="2026-11-16"]')!;
    act(() => day.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    const tip = host.querySelector(".tc-tip");
    expect(tip?.getAttribute("data-tc-tip")).toBe("2026-11-16");
    expect(tip?.textContent).toContain("5.83B");
    act(() => day.closest("[role=img]")!.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: host })));
    expect(host.querySelector(".tc-tip")).toBeNull();
  });

  it("shows the last day in depth beside the squares, and a clicked one instead: its kinds, hours, computers and models", async () => {
    await show(<TokenUsage />);
    const panel = () => host.querySelector<HTMLElement>("[data-tc-panel]")!;
    expect(panel().getAttribute("data-tc-panel")).toBe("2026-11-17");
    expect(panel().textContent).toContain("今天");
    expect(hub.calls).toContain("/usage/day?date=2026-11-17");
    // the picked day: read from the hub, by computer first, by model behind the switch
    await act(async () => host.querySelector<HTMLElement>('[data-token-calendar] [data-day="2026-11-16"]')!.click());
    await act(async () => {});
    expect(panel().getAttribute("data-tc-panel")).toBe("2026-11-16");
    expect(hub.calls).toContain("/usage/day?date=2026-11-16");
    expect(panel().textContent).toContain("5.83B");
    expect(panel().textContent).toContain("缓存读取");
    expect(panel().querySelector("[data-day-hour='9']")).not.toBeNull(); // one of the page's 7 days by the hour
    // by computer and by model: two rings side by side, no switch; each names its parts with their shares
    const machines = panel().querySelector("[data-tc-donut=machines]")!;
    const models = panel().querySelector("[data-tc-donut=models]")!;
    expect(machines.textContent).toContain("Studio");
    expect([...machines.querySelectorAll(".tc-donut-row")].map((r) => r.textContent)).toEqual(["Studio600M", "Server500M", "Laptop400M", "Mini300M", "其他300M"]);
    expect(machines.querySelectorAll("circle[data-slice]")).toHaveLength(5);
    expect(models.textContent).toContain("Opus 5.5");
    expect(panel().querySelectorAll("button")).toHaveLength(0);
  });

  it("leaves out computers and models from a hub without the day's parts, with no error", async () => {
    hub.dayParts = false;
    await show(<TokenUsage />);
    const panel = host.querySelector<HTMLElement>("[data-tc-panel]")!;
    expect(panel.querySelector("[data-tc-panel-parts]")).toBeNull();
    expect(panel.querySelector(".tc-panel-failed")).toBeNull();
  });
});

describe("the calendar card's line", () => {
  it("opens the Resources page at its token usage (#21789), no dialog", async () => {
    await show(<TokenCalendar />);
    expect(hub.calls).toEqual(["/usage/days?days=280"]);
    const line = host.querySelector<HTMLButtonElement>("[data-token-calendar-line]")!;
    expect(line.hasAttribute("aria-haspopup")).toBe(false);
    await act(async () => line.click());
    expect(location.pathname).toBe("/machines");
    expect(history.state?.resourcesSection).toBe("tokens");
    expect(document.querySelector("[role=dialog]")).toBeNull();
  });
});

describe("By project (#16530)", () => {
  const open = async () => {
    const picked: { key: string }[] = [];
    await show(<TokenUsage onProject={(p) => p && picked.push(p)} />);
    return picked;
  };

  it("shows the last 7 days by project under the totals, development and non-development apart", async () => {
    await open();
    const page = host.querySelector("[data-token-usage-page]")!;
    const text = page.textContent ?? "";
    expect(text).toContain("按项目");
    expect(text.indexOf("每天")).toBeLessThan(text.indexOf("按项目")); // under the calendar and its totals
    for (const s of ["开发", "非开发", "acme/app", "scratch", "Trip", "主目录", "未区分（更新前）", "50%"]) expect(text).toContain(s);
    // the repository ran on two computers: a count with its words, the others none
    expect(page.querySelector('[title="2 台电脑"]')).not.toBeNull();
    // the github.com host is not repeated
    expect(text).not.toContain("github.com");
  });

  it("switches its range without asking the hub again", async () => {
    await open();
    const calls = hub.calls.length;
    const today = [...host.querySelectorAll<HTMLButtonElement>("[role=radio]")].find((b) => b.textContent === "今天")!;
    await act(async () => today.click());
    expect(hub.calls.length).toBe(calls);
    const text = host.querySelector("[data-token-projects]")?.textContent ?? "";
    expect(text).toContain("acme/app");
    expect(text).not.toContain("Trip");
    expect(text).not.toContain("未区分（更新前）");
  });

  it("opens a project with a click", async () => {
    const picked = await open();
    const row = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("acme/app"))!;
    act(() => row.click());
    expect(picked.map((p) => p.key)).toEqual(["git:github.com/acme/app"]);
  });

  it("is not there from an older hub", async () => {
    hub.projects = false;
    await open();
    expect(host.textContent).toContain("每天");
    expect(host.textContent).not.toContain("按项目");
  });

  it("shows a project's breakdown in a dialog: totals, by day, its worktrees and folders, computers, Agents, models, launchers", async () => {
    await show(<TokenUsage project={repo(500, 0.5) as never} onProject={() => {}} />);
    await act(async () => {});
    expect(hub.calls).toContain("/usage/projects/detail?key=git%3Agithub.com%2Facme%2Fapp");
    // over the page, which stays: the dialog is the document's, not the section's
    expect(host.querySelector("[data-tu=breakdown]")).not.toBeNull();
    expect(host.querySelector("[data-token-project]")).toBeNull();
    const page = document.querySelector("[role=dialog] [data-token-project]")!;
    const text = page.textContent ?? "";
    for (const s of ["占全部", "请求", "42", "缓存命中", "93%", "每天", "目录与 worktree", "~/code/app", "~/code/app-wt/feature", "按电脑", "Studio", "已移除的电脑", "按 Agent", "Claude Code", "按模型", "按启动器"]) {
      expect(text).toContain(s);
    }
    expect(page.querySelector('[title="关联的 worktree"]')).not.toBeNull();
    // a model by the name the model pickers use, its id on hover
    const model = page.querySelector<HTMLElement>('[title="claude-opus-5-5"]')!;
    expect(model.textContent).toBe("Opus 5.5");
    // a launcher by its display name (its own name on hover), one without by its name, none: opened in a terminal
    expect(hub.calls).toContain("/launchers");
    expect(page.querySelector<HTMLElement>('[title="claude-max"]')?.textContent).toBe("Anthropic 订阅");
    for (const s of ["kimi", "终端直接打开"]) expect(text).toContain(s);
    // the chart's line: the largest day at first (11月17日, today), then the one hovered, then the one tapped
    const line = () => page.querySelector("[data-token-project-line]")!.textContent ?? "";
    expect(line()).toContain("今天");
    expect(line()).toContain("60");
    const bars = [...page.querySelectorAll<HTMLButtonElement>("button[aria-pressed]")];
    expect(bars).toHaveLength(7);
    act(() => bars[2].dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    expect(line()).toContain("20");
    act(() => bars[4].click());
    act(() => bars[4].parentElement!.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: document.body })));
    expect(line()).toContain("40");
    expect(bars[4].getAttribute("aria-pressed")).toBe("true");
    // today: by the hour
    const today = [...page.querySelectorAll<HTMLButtonElement>("[role=radio]")].find((b) => b.textContent === "今天")!;
    await act(async () => today.click());
    expect(document.querySelector("[role=dialog] [data-token-project]")?.textContent).toContain("每小时");
  });
});

describe("By model (#23284)", () => {
  const card = () => host.querySelector<HTMLElement>("[data-token-projects]")!;
  const section = () => card().querySelector<HTMLElement>("[data-tu=models]")!;
  const byModel = async () => {
    await show(<TokenUsage onProject={() => {}} />);
  };
  const markOf = (key: string) => section().querySelector(`[title="${key}"]`)!.closest("button")!.querySelector<HTMLElement>("[aria-hidden]")!;

  it("lays the week's models out beside the projects in the same rows, Other folded", async () => {
    await show(<TokenUsage onProject={() => {}} />);
    expect(card().querySelector("[data-tu=projects]")?.textContent).toContain("acme/app");
    const text = section().textContent ?? "";
    expect(text).not.toContain("acme/app");
    expect(section().querySelector('[title="claude-opus-5-5"]')?.textContent).toBe("Opus 5.5");
    for (const s of ["50%", "其他 2 个模型", "6%", "未知模型"]) expect(text).toContain(s);
    // the unknown model's row says what it is on hover
    expect(section().querySelector('[title="这部分用量的记录里没有写模型名"]')?.textContent).toContain("未知模型");
    // the five slots' colors, then Other's grey; kimi and glm only once Other opens
    expect(markOf("claude-opus-5-5").style.background).toBe("var(--series-1)");
    expect(markOf("gemini-3-pro").style.background).toBe("var(--model-5)");
    expect(section().querySelector('[title="kimi-k3"]')).toBeNull();
    const other = [...section().querySelectorAll<HTMLButtonElement>("button[aria-expanded]")].find((b) => b.textContent?.includes("其他 2 个模型"))!;
    expect(other.getAttribute("aria-expanded")).toBe("false");
    act(() => other.click());
    expect(other.getAttribute("aria-expanded")).toBe("true");
    expect(section().querySelector('[title="kimi-k3"]')).not.toBeNull();
    expect(markOf("glm-5").style.background).toContain("var(--ink-3)");
  });

  it("keeps each model's color whatever the range", async () => {
    await byModel();
    const today = [...card().querySelectorAll<HTMLButtonElement>("[role=radio]")].find((b) => b.textContent === "今天")!;
    await act(async () => today.click());
    const rows = [...section().querySelectorAll<HTMLElement>("[title]")].map((e) => e.getAttribute("title"));
    expect(rows).toEqual(["gpt-5.5-codex", "claude-opus-5-5"]); // today's largest first
    expect(markOf("gpt-5.5-codex").style.background).toBe("var(--series-2)"); // the week's second keeps its color
  });

  it("stacks the range's days by model over the list, today by the hour", async () => {
    await byModel();
    const columns = () => [...section().querySelectorAll<HTMLButtonElement>("button[aria-pressed]")];
    expect(columns()).toHaveLength(7);
    // every day 125 tokens: the first is the largest; a column has a part for each slot with tokens, Other on top
    expect(section().querySelector("[data-token-project-line]")?.textContent).toContain("125");
    expect(columns()[0].firstElementChild!.childElementCount).toBe(5); // nothing for slot 2 that day
    const parts = [...columns()[1].firstElementChild!.children].map((p) => (p as HTMLElement).style.background);
    expect(parts).toEqual(["var(--series-1)", "var(--series-2)", "var(--series-3)", "var(--series-4)", "var(--model-5)", expect.stringContaining("var(--ink-3)")]);
    const today = [...card().querySelectorAll<HTMLButtonElement>("[role=radio]")].find((b) => b.textContent === "今天")!;
    await act(async () => today.click());
    expect(columns()).toHaveLength(3);
    expect(section().querySelector("[data-token-project-line]")?.textContent).toContain("50");
  });

  it("shows a model's kinds, requests and cache hits on hover, and on a tap until one outside", async () => {
    await byModel();
    const row = section().querySelector('[title="claude-opus-5-5"]')!.closest("button")!;
    act(() => row.dispatchEvent(new MouseEvent("mouseover", { bubbles: true })));
    const tip = () => section().querySelector<HTMLElement>("[role=tooltip]");
    expect(row.getAttribute("aria-describedby")).toBe(tip()?.id);
    for (const s of ["缓存读取", "480", "缓存写入", "输出", "输入", "请求", "12", "缓存命中", "98%"]) expect(tip()?.textContent).toContain(s);
    act(() => row.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: document.body })));
    expect(tip()).toBeNull();
    act(() => row.click());
    act(() => row.dispatchEvent(new MouseEvent("mouseout", { bubbles: true, relatedTarget: document.body })));
    expect(tip()).not.toBeNull();
    act(() => document.body.dispatchEvent(new Event("pointerdown", { bubbles: true })));
    expect(tip()).toBeNull();
  });

  it("has no By model from a hub that sends no models", async () => {
    hub.models = false;
    await show(<TokenUsage onProject={() => {}} />);
    expect(card().querySelector("[data-tu=models]")).toBeNull();
    expect([...card().querySelectorAll<HTMLElement>(".tu-break-main > [data-tu]")].map((p) => p.dataset.tu)).toEqual(["projects", "machines", "agents"]);
    expect(card().querySelector("[data-tu=projects]")?.textContent).toContain("acme/app");
  });
});

describe("a project on the Resources page", () => {
  it("opens over the page, steps to the next and back, and closes leaving the page where it was", async () => {
    await show(<TokenSection />);
    const section = () => host.querySelector<HTMLElement>("[data-resources-tokens]")!;
    const dialog = () => document.querySelector<HTMLElement>("[role=dialog]");
    const row = [...section().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("acme/app"))!;
    await act(async () => row.click());
    await act(async () => {});
    expect(dialog()?.querySelector("[data-token-project]")?.getAttribute("data-token-project")).toBe("git:github.com/acme/app");
    expect(section().querySelector("[data-tu=breakdown]")).not.toBeNull(); // the list stays under it
    const button = (label: string) => dialog()!.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
    expect(button("上一个项目").disabled).toBe(true); // the first of the list
    await act(async () => button("下一个项目").click());
    await act(async () => {});
    expect(dialog()?.querySelector("[data-token-project-title]")?.textContent).not.toContain("acme/app");
    await act(async () => button("上一个项目").click());
    await act(async () => {});
    expect(dialog()?.querySelector("[data-token-project-title]")?.textContent).toContain("acme/app");
    await act(async () => button("关闭").click());
    await act(async () => new Promise((r) => setTimeout(r, 400)));
    expect(dialog()).toBeNull();
    expect(section().textContent).toContain("按项目");
  });
});
