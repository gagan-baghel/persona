// The line about the hub over the Agents list (#2897): which one, in what order, what closing it remembers.
import { describe, expect, it } from "vitest";
import {
  dismissedHubNotices, dismissHubNotice, hubNotice, hubNoticeCandidates, hubNoticeKey, hubNoticeText, hubNoticeTitle,
  isAutoUpdatePausedForClients, mergeRedactedHubUpdate, sortAffectedClients, upgradeRiskOf, type HubUpdateStatus,
} from "./hub-update";
import { hubUpgradeAttemptID, hubUpgradeCandidateID, hubUpgradeEpoch } from "./hub-upgrade-wire";

const hub = (o: Partial<HubUpdateStatus> = {}): HubUpdateStatus => ({
  version: "v1", build: 1, channel: "release", can_update: true, state: "idle", busy: [], auto: false, auto_notice: false, confirmed: true, ...o,
});
const newer = { version: "v2", build: 2, newer: true, bad: false };
const devLatest = { version: "web-dev-1bb7070166b2-202612120419", build: 202612120419, newer: true, bad: false };
const nextDevLatest = { version: "web-dev-9cc8080277c3-202612120930", build: 202612120930, newer: true, bad: false };

describe("hub notice", () => {
  it("says nothing without a status or with nothing to say", () => {
    expect(hubNotice(null)).toBeNull();
    expect(hubNotice(hub())).toBeNull();
    expect(hubNotice(hub({ latest: { ...newer, newer: false } }))).toBeNull();
  });

  it("puts the most pressing first", () => {
    const s = hub({ state: "rolled_back", error: "新版本没起来，已回到 v1", auto: true, auto_notice: true, latest: { ...newer, held: "x" } });
    expect(hubNoticeCandidates(s).map((n) => n.kind)).toEqual(["rolled_back", "auto_on", "available"]);
    expect(hubNoticeCandidates(hub({ state: "downloading", latest: newer })).map((n) => n.kind)).toEqual(["updating", "available"]);
  });

  it("offers a newer release only when it would not install by itself", () => {
    expect(hubNotice(hub({ latest: newer }))?.kind).toBe("available");
    expect(hubNotice(hub({ auto: true, latest: newer }))).toBeNull();
    expect(hubNotice(hub({ auto: true, latest: { ...newer, held: "需要先确认" } }))?.kind).toBe("available");
    expect(hubNotice(hub({ latest: { ...newer, bad: true } }))).toBeNull();
    expect(hubNotice(hub({ can_update: false, latest: newer }))).toBeNull();
  });

  it("tells a Docker hub about a new image", () => {
    expect(hubNotice(hub({ channel: "docker", can_update: false, latest: { ...newer, version: "0.3.1", build: 0 } }))).toEqual({ kind: "new_image", version: "0.3.1" });
  });

  it("skips what the user closed, never the lines that cannot be closed", () => {
    const s = hub({ state: "rolled_back", error: "e", latest: newer });
    expect(hubNoticeKey(hubNotice(s)!)).toBe("rolledBack:2");
    expect(hubNotice(s, ["rolledBack:2"])?.kind).toBe("available");
    expect(hubNotice(s, ["rolledBack:2", "build:2"])).toBeNull();
    expect(hubNoticeKey({ kind: "available", version: "v1.42.0-beta.1", build: 42 })).toBe("build:42");
    expect(hubNoticeKey({ kind: "auto_on" })).toBeNull();
    expect(hubNoticeKey({ kind: "updating", what: "x" })).toBeNull();
    expect(hubNoticeKey({ kind: "new_image", version: "0.3.1" })).toBe("image:0.3.1");
  });

  it("suppresses web-dev available notices per local calendar day without hiding urgent states", () => {
    const today = new Date(2026, 11, 12, 9, 30, 0);
    const laterToday = new Date(2026, 11, 12, 23, 59, 0);
    const tomorrow = new Date(2026, 11, 13, 0, 1, 0);

    const first = hubNotice(hub({ latest: devLatest }), [], today)!;
    expect(first).toEqual({ kind: "available", version: devLatest.version, build: devLatest.build });
    const dayKey = hubNoticeKey(first, today);
    expect(dayKey).toBe("webdev-day:2026-12-12");

    // Another web-dev build on the same local day stays suppressed.
    expect(hubNotice(hub({ latest: nextDevLatest }), [dayKey!], laterToday)).toBeNull();
    // Next local day resurfaces the dev update notice.
    expect(hubNotice(hub({ latest: nextDevLatest }), [dayKey!], tomorrow)).toEqual({
      kind: "available",
      version: nextDevLatest.version,
      build: nextDevLatest.build,
    });
    // Regular release/beta builds still use exact build keys and are not suppressed by webdev-day.
    expect(hubNotice(hub({ latest: newer }), [dayKey!], laterToday)).toEqual({
      kind: "available",
      version: newer.version,
      build: newer.build,
    });
    // Higher-priority updating and rolled_back notices are never suppressed by webdev-day.
    expect(hubNotice(hub({ state: "downloading", latest: nextDevLatest }), [dayKey!], laterToday)?.kind).toBe("updating");
    expect(hubNotice(hub({ state: "rolled_back", error: "回滚原因", latest: nextDevLatest }), [dayKey!], laterToday)).toEqual({
      kind: "rolled_back",
      why: "回滚原因",
      build: nextDevLatest.build,
    });
    expect(hubNoticeKey({ kind: "rolled_back", why: "回滚原因", build: nextDevLatest.build }, today)).toBe(`rolledBack:${nextDevLatest.build}`);
  });

  it("says each in concise sidebar words and preserves full details in the title", () => {
    expect(hubNoticeText(hubNotice(hub({ state: "restarting" }))!)).toBe("正在更新：正在重启，连接将短暂中断");
    expect(hubNoticeText({ kind: "rolled_back", why: "新版本没起来", build: 2 })).toBe("新版本没起来");
    expect(hubNoticeText({ kind: "auto_on" })).toBe("空闲时自动更新");
    expect(hubNoticeText({ kind: "available", version: "v2", build: 2 })).toBe("新版本 v2");
    expect(hubNoticeText({ kind: "available", version: devLatest.version, build: devLatest.build })).toBe("开发版有更新");
    expect(hubNoticeText({ kind: "new_image", version: "0.3.1" })).toBe("新镜像 0.3.1");

    expect(hubNoticeTitle({ kind: "available", version: devLatest.version, build: devLatest.build })).toBe(
      `Persona 服务器有新版本 ${devLatest.version} · 打开设置 › Persona 服务器`,
    );
    expect(hubNoticeTitle({ kind: "available", version: "v1.42.0", build: 42 })).toBe(
      "Persona 服务器有新版本 v1.42.0 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "rolled_back", why: "新版本没起来", build: 2 })).toBe(
      "新版本没起来 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "updating", what: "正在下载" })).toBe(
      "Persona 服务器正在更新：正在下载 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "auto_on" })).toBe(
      "Persona 服务器会在空闲时自动更新 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "new_image", version: "0.3.1" })).toBe(
      "Persona 服务器有新镜像 0.3.1 · 打开设置 › Persona 服务器",
    );
  });

  it("remembers the last eight it closed", () => {
    const kept = new Map<string, string>();
    const store = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) };
    expect(dismissedHubNotices(store)).toEqual([]);
    for (let i = 0; i < 10; i++) dismissHubNotice(`build:${i}`, store);
    expect(dismissHubNotice("build:3", store)).toEqual(["build:2", "build:4", "build:5", "build:6", "build:7", "build:8", "build:9", "build:3"]);
    kept.set("persona.hubNotice.dismissed", "not json");
    expect(dismissedHubNotices(store)).toEqual([]);
  });

  it("emits client_compat_paused when auto-update pauses for client compatibility, even when can_update is false", () => {
    const EPOCH = hubUpgradeEpoch("1".repeat(32));
    const CANDIDATE = hubUpgradeCandidateID("2".repeat(32));
    const paused = hub({
      auto: true,
      can_update: false,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 2,
        previously_incompatible_count: 1,
      },
    });
    expect(isAutoUpdatePausedForClients(paused)).toBe(true);
    const notice = hubNotice(paused)!;
    expect(notice).toEqual({
      kind: "client_compat_paused",
      version: "v2",
      build: 2,
      count: 2,
      candidateId: CANDIDATE,
    });
    expect(hubNoticeKey(notice)).toBe(`compatPaused:${CANDIDATE}:2`);
    expect(hubNoticeText(notice)).toBe("自动更新已暂停 · 2 台设备需更新 App");
    expect(hubNoticeTitle(notice)).toBe("新版本 v2 的自动更新已暂停：2 台设备需更新 App 才能继续使用 · 打开设置 › Persona 服务器");
    expect(hubNotice(paused, [hubNoticeKey(notice)!])).toBeNull();
  });

  it("emits client_compat_warning in manual mode with device counts, fallback copy, and web-dev candidates", () => {
    const EPOCH = hubUpgradeEpoch("1".repeat(32));
    const CANDIDATE = hubUpgradeCandidateID("4".repeat(32));
    const manual = hub({
      auto: false,
      can_update: true,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 2,
        previously_incompatible_count: 0,
      },
    });
    const notice = hubNotice(manual)!;
    expect(notice).toEqual({
      kind: "client_compat_warning",
      version: "v2",
      build: 2,
      count: 2,
      candidateId: CANDIDATE,
    });
    expect(hubNoticeKey(notice)).toBe(`compatWarn:${CANDIDATE}:2`);
    expect(hubNoticeText(notice)).toBe("需先更新 2 台设备 App");
    expect(hubNoticeTitle(notice)).toBe("升级 Persona 服务器到 v2 前，有 2 台设备需先更新 App · 打开设置 › Persona 服务器");
    expect(hubNotice(manual, [hubNoticeKey(notice)!])).toBeNull();

    // Falls back to affected_clients.length when newly_incompatible_count is 0.
    const fromAffected = hub({
      auto: false,
      can_update: true,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 3,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 0,
        affected_clients: [
          { name: "iPhone", platform: "ios", online: true, previously_incompatible: true, collapsed: false },
        ],
      },
    });
    expect(hubNotice(fromAffected)).toEqual({
      kind: "client_compat_warning",
      version: "v2",
      build: 2,
      count: 1,
      candidateId: CANDIDATE,
    });

    // Falls back to count-less copy when count is 0 and no affected_clients are present.
    const zeroCount = hub({
      auto: false,
      can_update: true,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 4,
        risk: "client_compat_warning",
        newly_incompatible_count: 0,
      },
    });
    const zeroNotice = hubNotice(zeroCount)!;
    expect(zeroNotice).toEqual({
      kind: "client_compat_warning",
      version: "v2",
      build: 2,
      count: 0,
      candidateId: undefined,
    });
    expect(hubNoticeKey(zeroNotice)).toBe("compatWarn:2:0");
    expect(hubNoticeText(zeroNotice)).toBe("升级前需先更新设备 App");
    expect(hubNoticeTitle(zeroNotice)).toBe("升级 Persona 服务器到 v2 前，需先更新 Persona App · 打开设置 › Persona 服务器");

    // Manual web-dev candidate with client_compat_warning is not suppressed by webdev-day dismissal.
    const today = new Date(2026, 11, 12, 9, 30, 0);
    const devWarn = hub({
      auto: false,
      can_update: true,
      latest: devLatest,
      upgrade: {
        epoch: EPOCH,
        revision: 5,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
      },
    });
    const devNotice = hubNotice(devWarn, ["webdev-day:2026-12-12"], today)!;
    expect(devNotice).toEqual({
      kind: "client_compat_warning",
      version: devLatest.version,
      build: devLatest.build,
      count: 1,
      candidateId: CANDIDATE,
    });
    expect(hubNoticeKey(devNotice, today)).toBe(`compatWarn:${CANDIDATE}:1`);

    // Respects can_update: false and bad: true in manual mode.
    expect(hubNotice(hub({ ...manual, can_update: false }))).toBeNull();
    expect(hubNotice(hub({ ...manual, latest: { ...newer, bad: true } }))).toBeNull();
  });

  it("emits upgrade_blocked on hard_block even when can_update is false", () => {
    const EPOCH = hubUpgradeEpoch("1".repeat(32));
    const CANDIDATE = hubUpgradeCandidateID("5".repeat(32));
    const ATTEMPT = hubUpgradeAttemptID("6".repeat(32));
    const blocked = hub({
      auto: false,
      can_update: false,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        risk: "hard_block",
      },
    });
    const notice = hubNotice(blocked)!;
    expect(notice).toEqual({
      kind: "upgrade_blocked",
      version: "v2",
      build: 2,
      candidateId: CANDIDATE,
    });
    expect(hubNoticeKey(notice)).toBe(`upgradeBlocked:${CANDIDATE}`);
    expect(hubNoticeText(notice)).toBe("服务器更新受阻");
    expect(hubNoticeTitle(notice)).toBe("Persona 服务器新版本 v2 更新受阻，请在设置中查看详情 · 打开设置 › Persona 服务器");
    expect(hubNotice(blocked, [hubNoticeKey(notice)!])).toBeNull();

    // Works in auto mode, with N-1 blocking checks (no candidate_id / risk), and on recovery_blocked.
    expect(hubNotice(hub({ ...blocked, auto: true }))?.kind).toBe("upgrade_blocked");
    const legacyBlocked = hubNotice(hub({
      can_update: false,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 3,
        checks: [{ category: "db", severity: "blocking", code: "database_incompatible", next_step: "check_backup" }],
      },
    }))!;
    expect(legacyBlocked).toEqual({ kind: "upgrade_blocked", version: "v2", build: 2, candidateId: undefined });
    expect(hubNoticeKey(legacyBlocked)).toBe("upgradeBlocked:2");
    expect(hubNotice(hub({
      can_update: false,
      latest: newer,
      upgrade: { epoch: EPOCH, revision: 4, attempt: { id: ATTEMPT, phase: "recovery_blocked" } },
    }))?.kind).toBe("upgrade_blocked");

    // Bad releases stay hidden; Docker channel stays new_image.
    expect(hubNotice(hub({ ...blocked, latest: { ...newer, bad: true } }))).toBeNull();
    expect(hubNotice(hub({ ...blocked, channel: "docker" }))?.kind).toBe("new_image");
  });

  it("preserves authorized confirm_client_compat and affected_clients across matching redacted pushes and drops them when risk/counts change", () => {
    const EPOCH = hubUpgradeEpoch("1".repeat(32));
    const CANDIDATE = hubUpgradeCandidateID("2".repeat(32));
    const base = hub({
      latest: newer,
      confirm_client_compat: "tok-abc",
      upgrade: {
        epoch: EPOCH,
        revision: 1,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
        previously_incompatible_count: 0,
        affected_clients: [{ name: "iPhone", platform: "ios", online: true, previously_incompatible: false, collapsed: false }],
      },
    });
    const sameRedacted = hub({
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
        previously_incompatible_count: 0,
      },
    });
    const kept = mergeRedactedHubUpdate(base, sameRedacted);
    expect(kept.confirm_client_compat).toBe("tok-abc");
    expect(kept.upgrade?.affected_clients).toEqual([{ name: "iPhone", platform: "ios", online: true, previously_incompatible: false, collapsed: false }]);

    const changedCount = mergeRedactedHubUpdate(base, {
      ...sameRedacted,
      upgrade: { ...sameRedacted.upgrade!, newly_incompatible_count: 2 },
    });
    expect(changedCount.confirm_client_compat).toBeUndefined();
    expect(changedCount.upgrade?.affected_clients).toBeUndefined();
  });

  it("orders affected clients online-first and separates collapsed long-offline devices, while decoding N-1 risks tolerantly", () => {
    const EPOCH = hubUpgradeEpoch("1".repeat(32));
    const ATTEMPT = hubUpgradeAttemptID("3".repeat(32));
    expect(upgradeRiskOf(undefined)).toBeNull();
    expect(upgradeRiskOf({ epoch: EPOCH, revision: 1 })).toBeNull();
    expect(upgradeRiskOf({
      epoch: EPOCH,
      revision: 1,
      checks: [{ category: "db", severity: "blocking", code: "database_incompatible", next_step: "check_backup" }],
    })).toBe("hard_block");
    expect(upgradeRiskOf({ epoch: EPOCH, revision: 1, risk: "client_compat_warning" })).toBe("client_compat_warning");
    expect(upgradeRiskOf({ epoch: EPOCH, revision: 1, attempt: { id: ATTEMPT, phase: "recovery_blocked" } })).toBe("hard_block");

    const { primary, collapsed } = sortAffectedClients([
      { name: "Old iPad", platform: "ipados", online: false, previously_incompatible: false, collapsed: true, last_seen: "2026-11-01T00:00:00Z" },
      { name: "Recent Mac", platform: "macos", online: false, previously_incompatible: false, collapsed: false, last_seen: "2026-12-10T10:00:00Z" },
      { name: "Live Phone", platform: "ios", online: true, previously_incompatible: false, collapsed: false, last_seen: "2026-12-12T10:00:00Z" },
      { name: "Already Old Watch", platform: "watchos", online: false, previously_incompatible: true, collapsed: false, last_seen: "2026-12-12T09:00:00Z" },
    ]);
    expect(primary.map((c) => c.name)).toEqual(["Live Phone", "Recent Mac", "Already Old Watch"]);
    expect(collapsed.map((c) => c.name)).toEqual(["Old iPad"]);
  });

  it("hides routine update notices when hide_update_notice is enabled while keeping updating and rolled_back alerts", () => {
    const EPOCH = hubUpgradeEpoch("1".repeat(32));
    const CANDIDATE = hubUpgradeCandidateID("2".repeat(32));
    // Routine notices are hidden.
    expect(hubNotice(hub({ hide_update_notice: true, latest: newer }))).toBeNull();
    expect(hubNotice(hub({ hide_update_notice: true, auto_notice: true }))).toBeNull();
    expect(hubNotice(hub({ hide_update_notice: true, channel: "docker", can_update: false, latest: { ...newer, version: "0.3.1", build: 0 } }))).toBeNull();
    expect(hubNotice(hub({
      hide_update_notice: true,
      auto: true,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
        previously_incompatible_count: 0,
      },
    }))).toBeNull();
    expect(hubNotice(hub({
      hide_update_notice: true,
      auto: false,
      can_update: true,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 3,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
      },
    }))).toBeNull();
    expect(hubNotice(hub({
      hide_update_notice: true,
      can_update: false,
      latest: newer,
      upgrade: {
        epoch: EPOCH,
        revision: 4,
        candidate_id: CANDIDATE,
        risk: "hard_block",
      },
    }))).toBeNull();

    // Active updates and rollback alerts still show.
    expect(hubNotice(hub({ hide_update_notice: true, state: "downloading", latest: newer }))?.kind).toBe("updating");
    expect(hubNotice(hub({ hide_update_notice: true, state: "rolled_back", error: "rollback reason", latest: newer }))).toEqual({
      kind: "rolled_back",
      why: "rollback reason",
      build: newer.build,
    });

    // Preserves hide_update_notice across redacted pushes if an older push omits it.
    expect(mergeRedactedHubUpdate(hub({ hide_update_notice: true }), hub()).hide_update_notice).toBe(true);
    expect(mergeRedactedHubUpdate(hub({ hide_update_notice: true }), hub({ hide_update_notice: false })).hide_update_notice).toBe(false);
  });
});
