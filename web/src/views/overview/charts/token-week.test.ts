import { describe, expect, it } from "vitest";
import { t } from "../../../i18n";
import { tokenWeekBuckets, tokenWeekChart } from "./token-week";
import type { UsageDay } from "../../../lib/usage-history";

// Fixed "now": 2026-12-05 (a Saturday) local; the seven buckets end on 2026-12-04 (yesterday).
const now = new Date(2026, 11, 5, 10, 0, 0);
const dayKey = (d: Date) => d.toLocaleDateString("sv");

function usageDays(): UsageDay[] {
  // fetchUsageDays(8) returns the last 8 days with the last = today; the window matches the seven ending yesterday.
  return Array.from({ length: 8 }, (_, i) => {
    const at = new Date(now.getTime() - (7 - i) * 86_400_000); // i=7 -> today
    return {
      date: dayKey(at),
      in: 100 + i,
      out: 200 + i,
      cache_write: 300 + i,
      cache_read: 400 + i,
      req: 10 + i,
    };
  });
}

describe("tokenWeekBuckets", () => {
  it("returns seven local days oldest-first ending yesterday and aligns the four kinds", () => {
    const buckets = tokenWeekBuckets(usageDays(), now);
    expect(buckets).toHaveLength(7);
    expect(buckets.map((b) => b.date)).toEqual(
      Array.from({ length: 7 }, (_, i) => dayKey(new Date(now.getTime() - (7 - i) * 86_400_000))),
    );
    expect(buckets.at(-1)!.date).toBe("2026-12-04");
    const last = buckets.at(-1)!;
    expect(last.parts).toEqual({ in: 106, out: 206, cache_write: 306, cache_read: 406 });
    expect(last.total).toBe(106 + 206 + 306 + 406);
    expect(last.label).toBe("12/04");
  });

  it("zero-fills missing days and tolerates a null answer", () => {
    const buckets = tokenWeekBuckets([{ date: "2026-12-04", in: 5 }], now);
    expect(buckets[0]!.total).toBe(0);
    expect(buckets.at(-1)!.parts).toEqual({ in: 5, out: 0, cache_write: 0, cache_read: 0 });
    expect(tokenWeekBuckets(null, now).every((b) => b.total === 0)).toBe(true);
  });
});

describe("tokenWeekChart", () => {
  it("builds a validated stacked bar spec with four aligned series and shared labels", () => {
    const item = tokenWeekChart(tokenWeekBuckets(usageDays(), now));
    expect(item.type).toBe("chart");
    expect(item.kind).toBe("bar");
    expect(item.stacked).toBe(true);
    expect(item.unit).toBe(t("overview-morning.chart_unit_tokens"));
    expect(item.series).toHaveLength(4);
    for (const series of item.series ?? []) {
      expect(series.points).toHaveLength(7);
      expect(series.points.map((p) => p.label)).toEqual(item.series![0]!.points.map((p) => p.label));
    }
    expect(item.series!.map((s) => s.name)).toEqual([
      t("machines-usage.kind_in"),
      t("machines-usage.kind_out"),
      t("machines-usage.kind_cache_write"),
      t("machines-usage.kind_cache_read"),
    ]);
    // the bottom series (in) carries the aligned input values
    expect(item.series![0]!.points.map((p) => p.value)).toEqual([100, 101, 102, 103, 104, 105, 106]);
  });
});
