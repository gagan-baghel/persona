import { test, expect, AT, MACHINE, MAIN_ID, MAIN_SESSION, AGENT_ID, AGENT_SESSION } from "./fixtures/mock-hub";

// Classic non-overlay scrollbar rules matching Windows Chromium: resetting standard scrollbar properties lets
// ::-webkit-scrollbar allocate real gutters so any 1px perpendicular overflow surfaces immediately (#32047).
const CLASSIC_SCROLLBAR_CSS = `
  * { scrollbar-width: auto !important; scrollbar-color: auto !important; }
  ::-webkit-scrollbar { width: 12px; height: 12px; }
  ::-webkit-scrollbar-thumb { background: rgba(128, 128, 128, 0.55); border-radius: 6px; }
  ::-webkit-scrollbar-track { background: rgba(128, 128, 128, 0.14); }
  .scrollbar-none { scrollbar-width: none !important; }
  .scrollbar-none::-webkit-scrollbar { display: none !important; width: 0 !important; height: 0 !important; }
`;

function makeConversations() {
  const list = [
    {
      ...MAIN_SESSION,
      model: "claude-sonnet-4-5",
      context_tokens: 46_000,
      context_window: 200_000,
    },
  ];
  for (let i = 1; i <= 18; i++) {
    list.push({
      ...MAIN_SESSION,
      session_id: `chat-${i}`,
      title: `前端经典滚动条与布局回归验证长标题条目 ${i}`,
      state: i % 3 === 0 ? "working" : i % 3 === 1 ? "unread" : "idle",
      status: i % 3 === 0 ? "working" : "idle",
      started_by_persona: false,
      updated_at: AT,
    });
  }
  return list;
}

const RICH_AGENT = {
  ...AGENT_SESSION,
  title: "排查经典滚动条与状态栏裁切",
  name: "排查经典滚动条与状态栏裁切",
  agent: "claude",
  agent_label: "Claude Code",
  source_kind: "runtime",
  repo_root: "/demo/workspace/persona-web",
  current_cwd: "/demo/workspace/persona-web/web",
  current_branch: "fix/web-classic-scrollbar-and-statusline-clip",
  model: "claude-sonnet-4-5",
  context_tokens: 82_000,
  context_window: 200_000,
};

function makeApiOverride(convs: ReturnType<typeof makeConversations>) {
  return (apiPath: string) => {
    if (apiPath === "/sessions") return { sessions: [...convs, RICH_AGENT] };
    if (apiPath === "/assistant") {
      return {
        machine_id: MACHINE.id,
        main: MAIN_ID,
        conversations: convs,
        leaders: ["chat-1", "chat-2", "chat-3"],
        pinned_conversations: ["chat-4", "chat-5"],
        tasks: [{ id: "t1", title: "Task 1", status: "running", session_id: AGENT_ID, machine_id: MACHINE.id }],
        memory: [],
      };
    }
    if (apiPath === "/usage/windows") {
      return {
        accounts: [
          {
            id: "acc-claude",
            provider: "claude",
            name: "Claude Max",
            windows: [
              { label: "5h", used_percent: 38, resets_at: "2026-12-14T18:00:00Z" },
              { label: "7d", used_percent: 62, resets_at: "2026-12-20T00:00:00Z" },
            ],
          },
        ],
      };
    }
    if (apiPath === `/sessions/${MACHINE.id}/${MAIN_ID}`) return { session: convs[0] };
    if (apiPath === `/sessions/${MACHINE.id}/${AGENT_ID}`) return { session: RICH_AGENT };
    return undefined;
  };
}

test.describe("Classic scrollbars and status-line clipping (#32047)", () => {
  test.use({ locale: "zh-CN", deviceScaleFactor: 1.5 });

  for (const derived of [false, true]) {
    test(`sidebar scroller has zero horizontal overflow after hover and shrink (${derived ? "derived" : "default"})`, async ({ openApp }) => {
      const convs = makeConversations();
      const page = await openApp({
        viewport: { width: 1280, height: 720 },
        storage: {
          "persona.language": "zh-Hans",
          "persona.sidebarWidth": "320",
          "persona.labs.session_insights": "1",
          ...(derived ? { "persona.labs.sidebar_derived_nav": "1" } : {}),
        },
        apiOverride: makeApiOverride(convs),
      });
      await page.addStyleTag({ content: CLASSIC_SCROLLBAR_CSS });

      const scroller = page.locator("[data-sidebar-scroller]");
      await expect(scroller).toBeVisible();

      // Hover an inactive row to populate [data-glide], leave, then narrow the sidebar column to its minimum width.
      const firstNav = scroller.locator("a").first();
      await firstNav.hover();
      await page.mouse.move(700, 300);
      await page.evaluate(() => {
        const col = document.querySelector<HTMLElement>("[data-sidebar-column]");
        if (col) col.style.width = "240px";
      });
      await page.waitForTimeout(220);

      const metrics = await scroller.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          overflowX: cs.overflowX,
          overflowY: cs.overflowY,
          clientWidth: el.clientWidth,
          scrollWidth: el.scrollWidth,
          scrollLeft: el.scrollLeft,
        };
      });
      expect(metrics.overflowX).toBe("hidden");
      expect(metrics.overflowY).toBe("auto");
      expect(metrics.scrollWidth).toBeLessThanOrEqual(metrics.clientWidth);
      expect(metrics.scrollLeft).toBe(0);
    });
  }

  test("composer capsule row and upper dock stay vertically non-scrollable with unclipped focus rings", async ({ openApp }) => {
    const convs = makeConversations();
    const page = await openApp({
      viewport: { width: 1280, height: 720 },
      storage: {
        "persona.language": "zh-Hans",
        "persona.text-size": "large",
        "persona.labs.session_insights": "1",
        "persona.labs.sidebar_derived_nav": "1",
      },
      apiOverride: makeApiOverride(convs),
    });
    await page.addStyleTag({ content: CLASSIC_SCROLLBAR_CSS });

    const dockAbove = page.locator("[data-chat-dock-above]");
    const firstCapsule = dockAbove.locator("[data-tray-entry]").first();
    await expect(firstCapsule).toBeVisible();

    const entriesRow = dockAbove.locator("[data-assistant-actionbar] .overflow-x-auto");
    const box = await entriesRow.boundingBox();
    expect(box).not.toBeNull();
    await page.mouse.move(box!.x + 24, box!.y + box!.height / 2);
    await page.mouse.wheel(0, 120);

    const dockMetrics = await dockAbove.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        overflowX: cs.overflowX,
        overflowY: cs.overflowY,
        clientHeight: el.clientHeight,
        scrollHeight: el.scrollHeight,
        scrollTop: el.scrollTop,
      };
    });
    expect(dockMetrics.overflowX).toBe("hidden");
    expect(dockMetrics.scrollHeight).toBe(dockMetrics.clientHeight);
    expect(dockMetrics.scrollTop).toBe(0);

    const rowMetrics = await entriesRow.evaluate((el) => {
      const cs = getComputedStyle(el);
      const beforeTop = el.scrollTop;
      el.scrollTop = 40;
      const maxScrollTop = el.scrollTop;
      el.scrollTop = beforeTop;
      const capsule = el.querySelector<HTMLElement>("[data-tray-entry]")!;
      const er = el.getBoundingClientRect();
      const cr = capsule.getBoundingClientRect();
      return {
        overflowX: cs.overflowX,
        overflowY: cs.overflowY,
        clientHeight: el.clientHeight,
        scrollHeight: el.scrollHeight,
        scrollTop: el.scrollTop,
        maxScrollTop,
        padLeft: +(cr.left - er.left).toFixed(1),
        padTop: +(cr.top - er.top).toFixed(1),
        padBottom: +(er.bottom - cr.bottom).toFixed(1),
      };
    });
    expect(rowMetrics.overflowX).toBe("auto");
    expect(rowMetrics.overflowY).toBe("hidden");
    expect(rowMetrics.scrollHeight).toBeLessThanOrEqual(rowMetrics.clientHeight);
    expect(rowMetrics.scrollTop).toBe(0);
    expect(rowMetrics.maxScrollTop).toBe(0);
    // Focus ring (2px outline + 1px offset = 3px) fits inside the row's pad-and-pull-back box on all edges.
    expect(rowMetrics.padLeft).toBeGreaterThanOrEqual(3);
    expect(rowMetrics.padTop).toBeGreaterThanOrEqual(3);
    expect(rowMetrics.padBottom).toBeGreaterThanOrEqual(3);
  });

  test.describe("coarse-pointer environments (touch laptops / tablets)", () => {
    test.use({ hasTouch: true, locale: "zh-CN", deviceScaleFactor: 1.5 });

    test("derived sidebar scroller and RefinedAgentStatusLine never overflow or scroll vertically on wheel", async ({ openApp }) => {
      const convs = makeConversations();
      const page = await openApp({
        viewport: { width: 1280, height: 720 },
        path: `/s/${MACHINE.id}/${AGENT_ID}`,
        storage: {
          "persona.language": "zh-Hans",
          "persona.sidebarWidth": "240",
          "persona.labs.session_insights": "1",
          "persona.labs.sidebar_derived_nav": "1",
        },
        apiOverride: makeApiOverride(convs),
      });
      await page.addStyleTag({ content: CLASSIC_SCROLLBAR_CSS });

      const scroller = page.locator("[data-sidebar-scroller]");
      await expect(scroller).toBeVisible();
      const sidebarMetrics = await scroller.evaluate((el) => ({
        overflowX: getComputedStyle(el).overflowX,
        clientWidth: el.clientWidth,
        scrollWidth: el.scrollWidth,
      }));
      expect(sidebarMetrics.overflowX).toBe("hidden");
      expect(sidebarMetrics.scrollWidth).toBeLessThanOrEqual(sidebarMetrics.clientWidth);

      const statusRoot = page.locator("[data-refined-status-line]");
      await expect(statusRoot).toBeVisible();
      const strip = statusRoot.locator(".overflow-x-auto");
      const stripBox = await strip.boundingBox();
      expect(stripBox).not.toBeNull();

      // Passing a vertical wheel over the status line must never scroll the text upward out of view.
      await page.mouse.move(stripBox!.x + 24, stripBox!.y + stripBox!.height / 2);
      await page.mouse.wheel(0, 120);

      const statusMetrics = await strip.evaluate((el) => {
        const cs = getComputedStyle(el);
        const er = el.getBoundingClientRect();
        const firstBtn = el.querySelector<HTMLElement>("button, a")!;
        const br = firstBtn.getBoundingClientRect();
        return {
          overflowX: cs.overflowX,
          overflowY: cs.overflowY,
          clientHeight: el.clientHeight,
          scrollHeight: el.scrollHeight,
          scrollTop: el.scrollTop,
          textFullyInside: br.top >= er.top && br.bottom <= er.bottom,
        };
      });
      expect(statusMetrics.overflowX).toBe("auto");
      expect(statusMetrics.overflowY).toBe("hidden");
      expect(statusMetrics.scrollHeight).toBeLessThanOrEqual(statusMetrics.clientHeight);
      expect(statusMetrics.scrollTop).toBe(0);
      expect(statusMetrics.textFullyInside).toBe(true);

      // Customize status line trigger remains interactive and opens its dialog cleanly.
      await statusRoot.locator("[data-status-line-menu-trigger]").click();
      await expect(page.locator("[data-status-line-menu]")).toBeVisible();
    });

    // The strip's coarse-pointer padding must not let its touch areas reach over the composer above (#34781).
    for (const viewport of [{ width: 1280, height: 720 }, { width: 390, height: 844 }]) {
      test(`composer toolbar keeps its taps over the status line touch areas (${viewport.width}px)`, async ({ openApp }) => {
        const page = await openApp({
          viewport,
          path: `/s/${MACHINE.id}/${AGENT_ID}`,
          storage: { "persona.language": "zh-Hans", "persona.labs.session_insights": "1" },
          apiOverride: makeApiOverride(makeConversations()),
        });
        const statusRoot = page.locator("[data-refined-status-line]");
        const workspace = statusRoot.locator("[data-composer-source]").first();
        await expect(workspace).toBeVisible();

        // While probing, record which control a click reaches and swallow it so nothing opens or sends.
        await page.evaluate(() => {
          const w = window as unknown as { probing: boolean; lastTap: string };
          window.addEventListener("click", (e) => {
            if (!w.probing) return;
            const target = e.target as HTMLElement;
            w.lastTap = target.closest("[data-refined-status-line]") ? "status-line"
              : target.closest<HTMLElement>("[data-probe-control]")?.dataset.probeControl ?? "other";
            e.stopImmediatePropagation();
            e.preventDefault();
          }, { capture: true });
        });
        const tap = async (x: number, y: number) => {
          await page.evaluate(() => Object.assign(window, { probing: true, lastTap: "none" }));
          await page.touchscreen.tap(x, y);
          return page.evaluate(() => Object.assign(window, { probing: false }).lastTap);
        };

        // Every composer control in its bottom row, probed at its center, edges and lower corners.
        const probeBottomRow = async () => {
          const points = await page.evaluate(() => {
            document.querySelectorAll("[data-probe-control]").forEach((el) => el.removeAttribute("data-probe-control"));
            const surface = document.querySelector<HTMLElement>("[data-composer-surface]")!;
            const bottom = surface.getBoundingClientRect().bottom;
            const controls = [...surface.querySelectorAll<HTMLElement>("button")].filter((b) => {
              const r = b.getBoundingClientRect();
              return r.width > 0 && r.height > 0 && r.bottom > bottom - 50;
            });
            return controls.flatMap((b, index) => {
              b.dataset.probeControl = String(index);
              const r = b.getBoundingClientRect();
              const cx = r.left + r.width / 2, cy = r.top + r.height / 2;
              // Lower corners sit just inside the rounded shape (a rounded corner's cut-off is not the control's).
              const radius = Math.min(parseFloat(getComputedStyle(b).borderBottomLeftRadius) || 0, r.width / 2, r.height / 2);
              const c = Math.max(2, Math.ceil(radius * 0.3));
              return ([["center", cx, cy], ["bottom", cx, r.bottom - 1], ["left", r.left + 1, cy], ["right", r.right - 1, cy],
                ["bottom-left", r.left + c, r.bottom - c], ["bottom-right", r.right - c, r.bottom - c]] as const)
                .map(([at, x, y]) => {
                  const hit = document.elementFromPoint(x, y);
                  return { control: index, at, x, y, hitsControl: Boolean(hit && b.contains(hit)) };
                });
            });
          });
          expect(points.length).toBeGreaterThan(0);
          expect(points.filter((p) => !p.hitsControl)).toEqual([]);
          for (const p of points.filter((point) => point.at === "center" || point.at.startsWith("bottom"))) {
            expect(`${p.control}/${p.at}: ${await tap(p.x, p.y)}`).toBe(`${p.control}/${p.at}: ${p.control}`);
          }
        };

        // A narrow screen starts with the composer collapsed to one bar: check the bar, then the expanded toolbar.
        const collapsedBar = page.locator("[data-composer-collapsed-bar]");
        if (await collapsedBar.isVisible()) {
          await probeBottomRow();
          await collapsedBar.click();
        }
        await expect(page.locator("[data-composer-plus]")).toBeVisible();
        await probeBottomRow();

        // The status line keeps its own touch area below its controls.
        const box = (await workspace.boundingBox())!;
        expect(await tap(box.x + box.width / 2, box.y + box.height + 6)).toBe("status-line");
      });
    }
  });
});
