// The Machines page's alert model (#8037): which alerts a computer has, worst first; none for a computer the card
// explains itself (pending, never connected, its assistant offline); the cards' order (the apps' MachineConcern);
// and how far apart two builds are.
import { afterEach, describe, expect, it } from "vitest";
import { initI18n } from "../i18n";
import {
  LAUNCHER_HEALTH_STALE_MS, alertLabel, alertTitle, buildGap, buildTime, concernOf, gapText,
  launcherFailing, launcherHealthStale, loadDefinition, machineAlerts, offlineReason, orderMachines,
  perCoreLabel, perCoreText, readings, worst, type LauncherHealthRecord, type MachineAlert,
} from "./machine-alerts";
import type { Machine, MachineMetrics } from "./types";

const GB = 1024 ** 3;
const machine = (over: Partial<Machine> = {}): Machine => ({ id: "m", name: "Studio", online: true, system: { cores: 8, memory: 16 * GB }, ...over });
const metrics = (latest: NonNullable<MachineMetrics["latest"]>, over: Partial<MachineMetrics> = {}): MachineMetrics => ({ machine_id: "m", online: true, points: [], latest, ...over });
const kinds = (a: MachineAlert[]) => a.map((x) => `${x.kind}:${x.severity}`);

describe("machineAlerts", () => {
  it("has none for a healthy computer", () => {
    expect(machineAlerts({ machine: machine(), metrics: metrics({ t: 1, cpu: 20, mem_used: 4 * GB, mem_total: 16 * GB, disk_used: 10, disk_total: 100, load: 2 }) })).toEqual([]);
  });

  it("reads the thresholds of docs/server/machines.md, at and over each line", () => {
    const at = (latest: NonNullable<MachineMetrics["latest"]>) => kinds(machineAlerts({ machine: machine(), metrics: metrics(latest) }));
    expect(at({ t: 1, cpu: 74.9 })).toEqual([]);
    expect(at({ t: 1, cpu: 75 })).toEqual(["cpu:warning"]);
    expect(at({ t: 1, cpu: 90 })).toEqual(["cpu:critical"]);
    expect(at({ t: 1, mem_used: 12.8 * GB, mem_total: 16 * GB })).toEqual(["memory:warning"]);
    expect(at({ t: 1, mem_used: 14.4 * GB, mem_total: 16 * GB })).toEqual(["memory:critical"]);
    expect(at({ t: 1, disk_used: 80, disk_total: 100 })).toEqual(["disk:warning"]);
    expect(at({ t: 1, disk_used: 95, disk_total: 100 })).toEqual(["disk:critical"]);
    // load per core: 8 cores, 8 is 1× (warning), 16 is 2× (critical)
    expect(at({ t: 1, load: 7.9 })).toEqual([]);
    expect(at({ t: 1, load: 8 })).toEqual(["load:warning"]);
    expect(at({ t: 1, load: 16 })).toEqual(["load:critical"]);
  });

  it("takes the memory total from the sample, then the metrics' system, then the machine's", () => {
    const a = machineAlerts({ machine: machine({ system: { memory: 100 } }), metrics: metrics({ t: 1, mem_used: 95 }) });
    expect(kinds(a)).toEqual(["memory:critical"]);
    expect(a[0].value).toBe(95);
  });

  it("puts the worst first: critical, warning, info, then by kind", () => {
    const a = machineAlerts({
      machine: machine({ node_mismatch: true }),
      metrics: metrics({ t: 1, cpu: 80, mem_used: 15 * GB, mem_total: 16 * GB, disk_used: 85, disk_total: 100 }),
      launchers: 2,
    });
    expect(kinds(a)).toEqual(["memory:critical", "disk:warning", "cpu:warning", "launcher:warning", "mismatch:info"]);
    expect(a.find((x) => x.kind === "launcher")?.count).toBe(2);
    expect(worst(a)).toBe("critical");
  });

  it("gives an offline computer its reason and no metric alerts", () => {
    const m = machine({ online: false, error: "ssh: connect to host nas port 22: Operation timed out" });
    const a = machineAlerts({ machine: m, metrics: metrics({ t: 1, cpu: 99 }, { online: false }) });
    expect(a).toEqual([{ kind: "offline", severity: "critical", reason: "timeout" }]);
    expect(offlineReason(machine({ online: false, error_code: "node_service_down", error: "timed out" }))).toBe("node_service_down");
    expect(offlineReason(machine({ online: false, error: "something else" }))).toBe("unknown");
  });

  it("has none for a computer the card explains itself", () => {
    expect(machineAlerts({ machine: machine({ trust: "pending", online: false }) })).toEqual([]);
    expect(machineAlerts({ machine: machine({ online: false, error_code: "never_connected" }) })).toEqual([]);
    expect(machineAlerts({ machine: machine({ online: false, error: "timed out" }), managerOffline: true })).toEqual([]);
  });

  it("does not call a planned restart offline, and says a failed update", () => {
    expect(machineAlerts({ machine: machine({ online: false, deploy_phase: "restarting", deploying: true, node_mismatch: true }) })).toEqual([{ kind: "mismatch", severity: "info", busy: true }]);
    expect(kinds(machineAlerts({ machine: machine({ node_mismatch: true, deploy_error: "copy failed" }) }))).toEqual(["deploy_failed:warning"]);
  });

  it("marks draining deployments as waiting to restart while online, and still reports unexpected disconnects", () => {
    const draining = machineAlerts({ machine: machine({ online: true, deploy_phase: "draining", deploying: true, node_mismatch: true }) });
    expect(draining).toEqual([{ kind: "mismatch", severity: "info", busy: true, draining: true }]);
    expect(alertTitle(draining[0]!)).toBe("待空闲重启");
    expect(alertLabel(draining[0]!)).toBe("待空闲重启");

    const dropped = machineAlerts({ machine: machine({ online: false, deploy_phase: "draining", deploying: true, node_mismatch: true, error: "link offline" }) });
    expect(kinds(dropped)).toEqual(["offline:critical", "mismatch:info"]);
  });

  it("labels each alert with its number, and an offline card's chip with what it opens", () => {
    expect(alertLabel({ kind: "memory", severity: "critical", value: 95.2 })).toBe("内存占用 · 95%");
    expect(alertLabel({ kind: "launcher", severity: "warning", count: 2 })).toBe("启动器异常 · 2");
    expect(alertLabel({ kind: "load", severity: "warning", value: 1.24 })).toBe("负载偏高 · 每核 1.2");
    expect(alertLabel({ kind: "offline", severity: "critical" })).toBe("离线");
    expect(alertLabel({ kind: "offline", severity: "critical" }, true)).toBe("离线 · 排查建议");
  });
});

describe("one meaning for load (#12519)", () => {
  // switching languages loads their catalogs, which takes a few seconds on a busy machine
  afterEach(async () => {
    await initI18n("zh-Hans");
  }, 30_000);

  it("writes load per core with one decimal everywhere, the figure the alert goes by", () => {
    expect(perCoreText(25.4 / 18)).toBe("1.4");
    expect(perCoreText(0.04)).toBe("0.0");
    expect(perCoreLabel(1.43)).toBe("每核 1.4");
    const studio = machine({ system: { cores: 18, memory: 16 * GB } });
    const now = metrics({ t: 1, cpu: 41, load: 25.4 });
    const r = readings(studio, now);
    expect(perCoreText(r.load!)).toBe("1.4");
    const [load] = machineAlerts({ machine: studio, metrics: now });
    expect(load.kind).toBe("load");
    expect(alertLabel(load)).toBe(`负载偏高 · ${perCoreLabel(r.load!)}`);
  });

  it("defines load in one sentence, and calls the used-memory alert what it counts", async () => {
    expect(loadDefinition()).toMatch(/^负载指过去 1 分钟内正在运行及等待 CPU 的平均线程数/);
    await initI18n("en");
    expect(loadDefinition()).toMatch(/^Load is the number of threads running or waiting for a CPU/);
    expect(perCoreLabel(1.43)).toBe("1.4 per core");
    expect(alertLabel({ kind: "memory", severity: "critical", value: 95.2 })).toBe("Memory used · 95%");
    expect(alertLabel({ kind: "load", severity: "warning", value: 1.24 })).toBe("High load · 1.2 per core");
  }, 30_000);

  it("lets no alert other than load call itself load, in any language", async () => {
    // the word for load in each language; ja's CPU alert used to read "CPU 高負荷", CPU high load
    for (const [lang, word] of [["zh-Hans", "负载"], ["en", "load"], ["ja", "負荷"]] as const) {
      await initI18n(lang);
      expect(alertTitle({ kind: "load" }).toLowerCase()).toContain(word);
      for (const kind of ["memory", "disk", "cpu", "launcher", "offline", "deploy_failed", "mismatch"] as const) {
        expect(alertTitle({ kind }).toLowerCase()).not.toContain(word);
      }
    }
  }, 30_000);
});

describe("the cards' order", () => {
  const list = [
    machine({ id: "ok", name: "ok" }),
    machine({ id: "mismatch", node_mismatch: true }),
    machine({ id: "needs" }),
    machine({ id: "warn" }),
    machine({ id: "crit" }),
    machine({ id: "off", online: false, error: "timed out" }),
    machine({ id: "pending", trust: "pending" }),
    machine({ id: "ok2" }),
  ];
  const alertsOf: Record<string, MachineAlert[]> = {
    warn: [{ kind: "disk", severity: "warning" }],
    crit: [{ kind: "memory", severity: "critical" }],
    mismatch: [{ kind: "mismatch", severity: "info" }],
  };
  const concern = (m: Machine) => concernOf(m, alertsOf[m.id] ?? [], m.id === "needs" ? 1 : 0);

  it("follows MachineConcern: pending, offline, critical, warning, needs you, mismatch, then the rest in the hub's order", () => {
    expect(orderMachines(list, concern).map((m) => m.id)).toEqual(["pending", "off", "crit", "warn", "needs", "mismatch", "ok", "ok2"]);
  });

  it("keeps the same array when nothing moves", () => {
    const calm = [machine({ id: "a" }), machine({ id: "b" })];
    expect(orderMachines(calm, () => null)).toBe(calm);
  });
});

describe("builds", () => {
  it("reads a build's time off its name", () => {
    expect(buildTime("v0.9.0-14-g1a2b3c4-202611141020")).toBe(Date.UTC(2026, 10, 14, 10, 20));
    expect(buildTime("abc1234-dirty-202611010900")).toBe(Date.UTC(2026, 10, 1, 9, 0));
    expect(buildTime("mock")).toBeUndefined();
    expect(buildTime(undefined)).toBeUndefined();
  });

  it("says how far apart two builds are", () => {
    const gap = buildGap("v1-202611141020", "v1-202611110815");
    expect(gap).toBe(Date.UTC(2026, 10, 14, 10, 20) - Date.UTC(2026, 10, 11, 8, 15));
    expect(gapText(gap!)).toBe("3 天");
    expect(gapText(-5 * 3600_000)).toBe("5 小时");
    expect(gapText(10_000)).toBe("1 分钟");
    expect(buildGap("dev", "v1-202611110815")).toBeUndefined();
  });
});

describe("machine problems from the node (#20496)", () => {
  type Latest = NonNullable<MachineMetrics["latest"]>;
  const latest = (problems: NonNullable<Latest["problems"]>, over: Partial<Latest> = {}) => metrics({ t: 1, disk_used: 10, disk_total: 100, ...over, problems });

  it("turns each problem into an alert with the node's severity, the limits before memory and disk", () => {
    const a = machineAlerts({ machine: machine(), metrics: latest([
      { kind: "disk", severity: "warning", used: 99 * GB, limit: 100 * GB, mount: "/", holds: ["persona"] },
      { kind: "open_files", severity: "warning", used: 930, limit: 1024 },
      { kind: "processes", severity: "critical", used: 2666, limit: 2666, culprit: "Helper", culprit_count: 900 },
    ]) });
    expect(kinds(a)).toEqual(["processes:critical", "open_files:warning", "disk:warning"]);
    expect(a[0]).toMatchObject({ used: 2666, limit: 2666, culprit: "Helper", culpritCount: 900 });
    expect(a[2]).toMatchObject({ used: 99 * GB, limit: 100 * GB, mount: "/" });
  });

  it("lets a full disk the node reports speak for the disks, even when the total looks fine", () => {
    // a large data disk mostly empty and a full root disk: 10% used in all, the root's floor still breached
    const a = machineAlerts({ machine: machine(), metrics: latest([{ kind: "disk", severity: "critical", used: 100 * GB - 100 * 1024 ** 2, limit: 100 * GB, mount: "/" }]) });
    expect(kinds(a)).toEqual(["disk:critical"]);
    expect(alertLabel(a[0])).toBe("磁盘空间不足 · 剩 100 MB");
    // the node's disk replaces the percentage one, never both
    const both = machineAlerts({ machine: machine(), metrics: latest([{ kind: "disk", severity: "warning", used: 99 * GB, limit: 100 * GB }], { disk_used: 95, disk_total: 100 }) });
    expect(kinds(both)).toEqual(["disk:warning"]);
    expect(both[0].used).toBe(99 * GB);
  });

  it("keeps the worse of two disks, and the percentage alert when the node reports none", () => {
    const two = machineAlerts({ machine: machine(), metrics: latest([
      { kind: "disk", severity: "warning", used: 99 * GB, limit: 100 * GB, mount: "/" },
      { kind: "disk", severity: "warning", used: 1999 * GB, limit: 2000 * GB, mount: "/data" },
      { kind: "disk", severity: "critical", used: 8 * GB, limit: 8 * GB, mount: "/tmp" },
    ]) });
    expect(two.map((x) => x.mount)).toEqual(["/tmp"]);
    expect(kinds(machineAlerts({ machine: machine(), metrics: latest([], { disk_used: 95, disk_total: 100 }) }))).toEqual(["disk:critical"]);
  });

  it("ignores a kind or severity it does not know, a problem without a limit, and an offline computer's", () => {
    const odd = latest([
      { kind: "inodes", severity: "critical", used: 1, limit: 1 },
      { kind: "processes", severity: "dire", used: 1, limit: 1 },
      { kind: "open_files", severity: "critical", used: 5, limit: 0 },
    ]);
    expect(machineAlerts({ machine: machine(), metrics: odd })).toEqual([]);
    const off = machineAlerts({ machine: machine({ online: false }), metrics: latest([{ kind: "processes", severity: "critical", used: 1, limit: 1 }]) });
    expect(kinds(off)).toEqual(["offline:critical"]);
  });

  it("names the limits and their counts in the chip, in the reader's language", async () => {
    const processes: MachineAlert = { kind: "processes", severity: "critical", used: 2666, limit: 2666 };
    expect(alertLabel(processes)).toBe("进程太多 · 2,666 / 2,666");
    expect(concernOf(machine(), [processes], 0)).toBe("critical");
    await initI18n("en");
    expect(alertLabel(processes)).toBe("Too many processes · 2,666 of 2,666");
    expect(alertLabel({ kind: "open_files", severity: "warning", used: 9300, limit: 10240 })).toBe("Too many open files · 9,300 of 10,240");
    expect(alertLabel({ kind: "disk", severity: "warning", used: 99 * GB, limit: 100 * GB })).toBe("Disk almost full · 1.00 GB free");
    expect(alertTitle({ kind: "processes" })).toBe("Too many processes");
    await initI18n("zh-Hans");
  }, 30_000);
});

describe("launcherHealthStale and launcherFailing", () => {
  it("treats failures older than HealthStale (6h) as stale while keeping fresh faults, neutral states, and active limits", () => {
    const now = Date.now();
    const fresh = new Date(now - 30 * 60_000).toISOString();
    const stale = new Date(now - LAUNCHER_HEALTH_STALE_MS - 60_000).toISOString();
    const futureReset = new Date(now + 24 * 3600_000).toISOString();
    const pastReset = new Date(now - 10 * 60_000).toISOString();

    const base = (over: Partial<LauncherHealthRecord>): LauncherHealthRecord => ({
      machine: "m1",
      launcher: "claude",
      state: "failing",
      ...over,
    });

    // Fresh failures remain active.
    expect(launcherHealthStale(base({ state: "failing", checked_at: fresh }), now)).toBe(false);
    expect(launcherFailing(base({ state: "failing", checked_at: fresh }))).toBe(true);
    expect(launcherFailing(base({ state: "blocked", kind: "not_in_terminal", checked_at: fresh }))).toBe(true);

    // Non-quota failures older than 6h are stale and excluded from launcherFailing.
    expect(launcherHealthStale(base({ state: "failing", kind: "timeout", checked_at: stale }), now)).toBe(true);
    expect(launcherFailing(base({ state: "failing", kind: "timeout", checked_at: stale }))).toBe(false);
    expect(launcherHealthStale(base({ state: "blocked", kind: "not_in_terminal", checked_at: stale }), now)).toBe(true);
    expect(launcherFailing(base({ state: "blocked", kind: "not_in_terminal", checked_at: stale }))).toBe(false);
    expect(launcherHealthStale(base({ state: "repairing", kind: "auth", checked_at: stale }), now)).toBe(true);

    // OK and neutral not_logged_in never expire as stale failures.
    expect(launcherHealthStale(base({ state: "ok", checked_at: stale }), now)).toBe(false);
    expect(launcherHealthStale(base({ state: "not_logged_in", kind: "not_logged_in", checked_at: stale }), now)).toBe(false);

    // Active usage limits (future resets_at or family limit_resets) stay failing even past 6h.
    const activeLimit = base({ state: "failing", kind: "usage_limit", checked_at: stale, resets_at: futureReset });
    expect(launcherHealthStale(activeLimit, now)).toBe(false);
    expect(launcherFailing(activeLimit)).toBe(true);

    const familyLimit = base({ state: "failing", kind: "usage_limit", checked_at: stale, limit_resets: { opus: futureReset } });
    expect(launcherHealthStale(familyLimit, now)).toBe(false);
    expect(launcherFailing(familyLimit)).toBe(true);

    // Usage limit whose reset has passed is stale.
    const expiredLimit = base({ state: "failing", kind: "usage_limit", checked_at: stale, resets_at: pastReset });
    expect(launcherHealthStale(expiredLimit, now)).toBe(true);
    expect(launcherFailing(expiredLimit)).toBe(false);

    // AGY quota limits stay active past 6h (estimated reset never proves recovery).
    const agyQuota = base({ launcher: "agy", agent: "agy", state: "failing", kind: "usage_limit", checked_at: stale, resets_at: pastReset });
    expect(launcherHealthStale(agyQuota, now)).toBe(false);
    expect(launcherFailing(agyQuota)).toBe(true);

    // Records without checked_at stay compatible with older hubs and minimal fixtures.
    expect(launcherHealthStale({ state: "failing" }, now)).toBe(false);
    expect(launcherFailing({ state: "failing" })).toBe(true);
  });
});
