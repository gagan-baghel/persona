// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import fixture from "../../../../spec/fixtures/hub-upgrade/events.json";
import { initI18n } from "../../i18n";
import { ApiError } from "../../lib/api";
import { dropToastsSaying, Toasts } from "../../ui/atoms";
import {
  type HubUpdateBackup,
  type HubUpdateEvent,
  type HubUpdateStatus,
  type HubUpgradeCheck,
  type HubUpgradeStatus,
} from "../../lib/hub-update";
import {
  hubUpgradeAttemptID,
  hubUpgradeCandidateID,
  hubUpgradeEpoch,
} from "../../lib/hub-upgrade-wire";
import {
  groupUpgradeChecks,
  hasHubUpgradeDisplay,
  hasInitiatingClientIncompatibility,
  hubUpgradeGateReason,
} from "./HubUpgradeStatus";

let current: HubUpdateStatus;
let backups: HubUpdateBackup[] = [];
let onGetUpdate: ((opts?: { signal?: AbortSignal }) => HubUpdateStatus | Promise<HubUpdateStatus>) | undefined;
let onCheck: (() => HubUpdateStatus | Promise<HubUpdateStatus>) | undefined;
const events = new Map<string, Set<(msg: Record<string, unknown>) => void>>();

const updateApi = vi.fn(async (path: string, opts?: { method?: string; signal?: AbortSignal; json?: unknown }) => {
  switch (path) {
    case "/hub/update":
      if (opts?.method === "POST") return { ...current, state: "downloading" };
      return onGetUpdate ? onGetUpdate(opts) : current;
    case "/hub/update/check":
      return onCheck ? onCheck() : current;
    case "/hub/update/backups":
      return { backups };
    case "/hub/update/history":
      return { history: [] };
    default:
      return {};
  }
});

vi.mock("../../lib/api", async (original) => ({
  ...(await original<typeof import("../../lib/api")>()),
  api: (...args: Parameters<typeof updateApi>) => updateApi(...args),
}));

vi.mock("../../lib/store", async (original) => ({
  ...(await original<typeof import("../../lib/store")>()),
  onHubEvent: (type: string, fn: (msg: Record<string, unknown>) => void) => {
    const listeners = events.get(type) ?? new Set();
    listeners.add(fn);
    events.set(type, listeners);
    return () => { listeners.delete(fn); };
  },
}));

await initI18n("en");
const { HubSettings } = await import("./HubSettings");

let root: Root;
let host: HTMLDivElement;

const EPOCH = hubUpgradeEpoch("11111111111111111111111111111111");
const CANDIDATE = hubUpgradeCandidateID("22222222222222222222222222222222");
const ATTEMPT = hubUpgradeAttemptID("33333333333333333333333333333333");

function baseStatus(overrides: Partial<HubUpdateStatus> = {}): HubUpdateStatus {
  return {
    version: "v1.0.0",
    build: 100,
    channel: "release",
    source: "release",
    can_update: true,
    state: "available",
    busy: [],
    auto: false,
    auto_notice: false,
    confirmed: true,
    last_check: "2026-12-02T10:00:00Z",
    latest: {
      version: "v2.0.0",
      build: 200,
      released: "2026-12-02T09:00:00Z",
      notes: "Release notes for v2.0.0",
      newer: true,
      bad: false,
    },
    process: {
      started_at: "2026-12-01T00:00:00Z",
      errors: 0,
      errors_hours: 24,
    },
    ...overrides,
  };
}

const updateCard = () => host.querySelector('[data-settings-group="hub-update"]')!;
const button = (label: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === label);

async function mount(status: HubUpdateStatus) {
  current = status;
  await act(async () => root.render(<HubSettings />));
}

async function emitHubEvent(type: string, fields: Record<string, unknown>) {
  await act(async () => {
    for (const listener of events.get(type) ?? []) listener({ type, ...fields });
  });
}

function pushHubUpdate(update: HubUpdateStatus, redacted = true) {
  return emitHubEvent("hub_update", { redacted, update });
}

beforeEach(async () => {
  await initI18n("en");
  backups = [];
  onGetUpdate = undefined;
  onCheck = undefined;
  events.clear();
  updateApi.mockClear();
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

describe("HubUpgradeStatus helpers", () => {
  it("reports no display when upgrade is absent or has empty checks and no attempt", () => {
    expect(hasHubUpgradeDisplay(undefined)).toBe(false);
    expect(hasHubUpgradeDisplay({ epoch: EPOCH, revision: 1 })).toBe(false);
    expect(hasHubUpgradeDisplay({ epoch: EPOCH, revision: 2, checks: [] })).toBe(false);
    expect(hubUpgradeGateReason({ epoch: EPOCH, revision: 2, checks: [] })).toBeUndefined();
  });

  it("orders check groups by severity and canonical category", () => {
    const checks: HubUpgradeCheck[] = [
      { category: "config", severity: "info", code: "configuration_incompatible", next_step: "review_configuration" },
      { category: "client", severity: "blocking", code: "client_incompatible", next_step: "update_client" },
      { category: "api_mcp", severity: "warning", code: "api_mcp_change", next_step: "review_api_mcp" },
      { category: "db", severity: "blocking", code: "database_incompatible", next_step: "check_backup" },
      { category: "extension", severity: "warning", code: "extension_incompatible", next_step: "update_extension" },
    ];
    const groups = groupUpgradeChecks(checks);
    expect(groups.map((g) => g.severity)).toEqual(["blocking", "warning", "info"]);
    expect(groups[0].checks.map((c) => c.category)).toEqual(["db", "client"]);
    expect(groups[1].checks.map((c) => c.category)).toEqual(["extension", "api_mcp"]);
    expect(groups[2].checks.map((c) => c.category)).toEqual(["config"]);
  });

  it("detects initiating_client incompatibility in upgrade.checks", () => {
    expect(hasInitiatingClientIncompatibility(undefined)).toBe(false);
    expect(hasInitiatingClientIncompatibility({
      epoch: EPOCH,
      revision: 1,
      checks: [{ category: "client", severity: "warning", code: "client_incompatible", affected: ["active_clients", "offline_clients"], next_step: "update_client" }],
    })).toBe(false);
    expect(hasInitiatingClientIncompatibility({
      epoch: EPOCH,
      revision: 2,
      checks: [{ category: "client", severity: "warning", code: "client_incompatible", affected: ["initiating_client"], next_step: "update_client" }],
    })).toBe(true);
  });
});

describe("Settings › Hub controlled upgrade status UI", () => {
  it.each(["reconnect", "manual retry", "redacted status refresh"] as const)("recovers from a transient 404 after a %s", async (trigger) => {
    const status = baseStatus();
    const getStatus = vi.fn()
      .mockRejectedValueOnce(new ApiError(404, "Not found", {}))
      .mockResolvedValue(status);
    onGetUpdate = getStatus;

    await mount(status);
    expect(host.textContent).toContain("This Persona server is too old to check and update its version here.");
    expect(button("Check for updates")).toBeUndefined();

    if (trigger === "reconnect") {
      await emitHubEvent("hello", { resumed: false });
    } else if (trigger === "redacted status refresh") {
      await pushHubUpdate(status);
    } else {
      const retry = button("Retry");
      expect(retry?.disabled).toBe(false);
      await act(async () => retry?.click());
    }

    expect(getStatus).toHaveBeenCalledTimes(2);
    expect(host.textContent).not.toContain("This Persona server is too old to check and update its version here.");
    expect(button("Check for updates")?.disabled).toBe(false);
    expect(button("Update Persona server")?.disabled).toBe(false);
  });

  it("renders zero extra DOM for legacy Hubs without upgrade and for empty upgrade snapshots", async () => {
    await mount(baseStatus({ upgrade: undefined }));
    expect(updateCard().querySelector("[data-upgrade-status]")).toBeNull();
    expect(updateCard().querySelector("[data-upgrade-gate-reason]")).toBeNull();
    expect(button("Update Persona server")?.disabled).toBe(false);
    expect(button("Check for updates")?.disabled).toBe(false);

    await pushHubUpdate(baseStatus({ upgrade: { epoch: EPOCH, revision: 1, checks: [] } }), false);
    expect(updateCard().querySelector("[data-upgrade-status]")).toBeNull();
    expect(updateCard().querySelector("[data-upgrade-gate-reason]")).toBeNull();
    expect(button("Update Persona server")?.disabled).toBe(false);
  });

  it("blocks an unknown upgrade risk even when the Hub allows updates and sends no checks", async () => {
    await mount(baseStatus({
      upgrade: { epoch: EPOCH, revision: 1, risk: "future_database_lock" as HubUpgradeStatus["risk"] },
    }));

    const update = button("Update Persona server")!;
    const reason = updateCard().querySelector("[data-upgrade-gate-reason]")!;
    expect(update.disabled).toBe(true);
    expect(reason.textContent).toBe("This update is blocked by a safety check and cannot be skipped.");
    expect(update.getAttribute("aria-describedby")).toBe(reason.id);
    expect(button("Check for updates")?.disabled).toBe(false);
  });

  it("renders tiered blocking, warning, and info checks across all five categories and gates Update hub", async () => {
    const upgrade: HubUpgradeStatus = {
      epoch: EPOCH,
      revision: 1,
      candidate_id: CANDIDATE,
      checks: [
        {
          category: "config",
          severity: "info",
          code: "configuration_incompatible",
          affected: ["configuration"],
          next_step: "review_configuration",
        },
        {
          category: "client",
          severity: "warning",
          code: "client_incompatible",
          affected: ["active_clients", "offline_clients"],
          next_step: "update_client",
        },
        {
          category: "db",
          severity: "blocking",
          code: "database_incompatible",
          affected: ["hub_database", "manager_database"],
          next_step: "check_backup",
        },
        {
          category: "extension",
          severity: "blocking",
          code: "extension_incompatible",
          affected: ["extensions"],
          next_step: "update_extension",
        },
        {
          category: "api_mcp",
          severity: "info",
          code: "api_mcp_change",
          affected: ["hub_api", "mcp_tools"],
          next_step: "review_api_mcp",
        },
      ],
    };

    await mount(baseStatus({ upgrade }));

    const panel = updateCard().querySelector("[data-upgrade-status]")!;
    expect(panel).not.toBeNull();
    expect(panel.textContent).toContain("Update checks");
    expect(panel.textContent).toContain("2 blocking");
    expect(panel.textContent).toContain("1 warning");
    expect(panel.textContent).toContain("2 notices");

    const groupOrder = [...panel.querySelectorAll("[data-upgrade-severity-group]")].map((el) =>
      el.getAttribute("data-upgrade-severity-group"),
    );
    expect(groupOrder).toEqual(["blocking", "warning", "info"]);

    const categoryOrder = [...panel.querySelectorAll("li[data-upgrade-category]")].map((el) =>
      `${el.getAttribute("data-upgrade-severity")}:${el.getAttribute("data-upgrade-category")}`,
    );
    expect(categoryOrder).toEqual([
      "blocking:db",
      "blocking:extension",
      "warning:client",
      "info:api_mcp",
      "info:config",
    ]);

    expect(panel.textContent).toContain("Database");
    expect(panel.textContent).toContain("Extensions");
    expect(panel.textContent).toContain("Clients");
    expect(panel.textContent).toContain("API & MCP");
    expect(panel.textContent).toContain("Configuration");
    expect(panel.textContent).toContain("Affected: Persona server database, Assistant database");
    expect(panel.textContent).toContain("Affected: Active clients, Offline clients");
    expect(panel.textContent).toContain("Affected: Persona server API, MCP tools");
    expect(panel.textContent).toContain("Check backup storage, permissions, and free disk space before retrying.");

    const updateBtn = button("Update Persona server")!;
    expect(updateBtn.disabled).toBe(true);
    const gateReason = updateCard().querySelector("[data-upgrade-gate-reason]")!;
    expect(gateReason.textContent).toContain("Resolve 2 blocking issues above before updating.");
    expect(updateBtn.getAttribute("aria-describedby")).toBe(gateReason.id);

    // Check for updates must remain available so the owner can re-verify after resolving blockers.
    const checkBtn = button("Check for updates")!;
    expect(checkBtn.disabled).toBe(false);

    // Clicking disabled Update hub does not trigger POST /hub/update.
    await act(async () => updateBtn.click());
    expect(updateApi.mock.calls.filter(([path, opts]) => path === "/hub/update" && opts?.method === "POST")).toHaveLength(0);

    // Re-checking and getting cleared checks removes the upgrade panel and re-enables Update hub.
    onCheck = () => baseStatus({ upgrade: { epoch: EPOCH, revision: 2, candidate_id: CANDIDATE, checks: [] } });
    await act(async () => checkBtn.click());
    expect(updateCard().querySelector("[data-upgrade-status]")).toBeNull();
    expect(button("Update Persona server")?.disabled).toBe(false);
  });

  it.each([
    ["database_incompatible", "This version cannot be installed until its compatibility checks are resolved."],
    ["check_required", "The compatibility check could not finish."],
  ] as const)("keeps candidate check %s separate from missing source guidance", async (code, error) => {
    await mount(baseStatus({
      source: "beta",
      can_update: false,
      error,
      upgrade: { epoch: EPOCH, revision: 1, candidate_id: CANDIDATE, risk: "hard_block", checks: [
        { category: code === "check_required" ? "config" : "db", severity: "blocking", code, next_step: "review_update" },
      ] },
    }));

    expect(updateCard().textContent).toContain("v2.0.0");
    expect(updateCard().querySelector('[role="alert"]')?.textContent).toContain(error);
    expect(updateCard().textContent).not.toMatch(/update\.url|automatic updates/i);
    expect(host.textContent).not.toContain("Checking isn't available for this source.");
    expect(button("Update Persona server")).toBeUndefined();

    const check = button("Check for updates")!;
    expect(check.disabled).toBe(false);
    onCheck = () => baseStatus({ source: "beta", upgrade: { epoch: EPOCH, revision: 2, checks: [] } });
    await act(async () => check.click());
    expect(updateApi.mock.calls.some(([path]) => path === "/hub/update/check")).toBe(true);
    expect(button("Update Persona server")?.disabled).toBe(false);
  });

  it("keeps Update hub enabled when only warning and info checks are present", async () => {
    await mount(baseStatus({
      upgrade: {
        epoch: EPOCH,
        revision: 1,
        candidate_id: CANDIDATE,
        checks: [
          { category: "extension", severity: "warning", code: "extension_incompatible", affected: ["extensions"], next_step: "update_extension" },
          { category: "api_mcp", severity: "info", code: "api_mcp_change", affected: ["mcp_tools"], next_step: "review_api_mcp" },
        ],
      },
    }));

    expect(updateCard().querySelector("[data-upgrade-status]")).not.toBeNull();
    expect(updateCard().querySelector("[data-upgrade-gate-reason]")).toBeNull();
    const updateBtn = button("Update Persona server")!;
    expect(updateBtn.disabled).toBe(false);

    await act(async () => updateBtn.click());
    expect(updateApi).toHaveBeenCalledWith("/hub/update", { method: "POST", json: {} });
  });

  it("displays controlled backup, switching, commit-boundary migration, confirmation, and recovery-blocked states", async () => {
    await mount(baseStatus({
      state: "downloading",
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        attempt: { id: ATTEMPT, phase: "backing_up", percent: 0 },
      },
    }));

    const backupCard = updateCard().querySelector('[data-upgrade-attempt="backing_up"]')!;
    expect(backupCard).not.toBeNull();
    expect(backupCard.querySelector('[data-upgrade-stage="backing_up"]')?.getAttribute("data-state")).toBe("active");
    expect(backupCard.querySelector('[data-upgrade-stage="switching"]')?.getAttribute("data-state")).toBe("pending");
    const bar0 = backupCard.querySelector('[role="progressbar"]')!;
    expect(bar0.getAttribute("aria-valuenow")).toBe("0");
    expect(backupCard.textContent).toContain("0%");

    await pushHubUpdate(baseStatus({
      state: "downloading",
      upgrade: {
        epoch: EPOCH,
        revision: 3,
        candidate_id: CANDIDATE,
        attempt: { id: ATTEMPT, phase: "backing_up", percent: 65 },
      },
    }), false);
    expect(updateCard().querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")).toBe("65");
    expect(updateCard().textContent).toContain("65%");

    await pushHubUpdate(baseStatus({
      state: "restarting",
      upgrade: {
        epoch: EPOCH,
        revision: 4,
        candidate_id: CANDIDATE,
        attempt: { id: ATTEMPT, phase: "switching" },
      },
    }), false);
    const switchCard = updateCard().querySelector('[data-upgrade-attempt="switching"]')!;
    expect(switchCard.querySelector('[data-upgrade-stage="backing_up"]')?.getAttribute("data-state")).toBe("done");
    expect(switchCard.querySelector('[data-upgrade-stage="switching"]')?.getAttribute("data-state")).toBe("active");

    await pushHubUpdate(baseStatus({
      state: "confirming",
      upgrade: {
        epoch: EPOCH,
        revision: 5,
        candidate_id: CANDIDATE,
        attempt: { id: ATTEMPT, phase: "may_commit" },
      },
    }), false);
    const migrateCard = updateCard().querySelector('[data-upgrade-attempt="may_commit"]')!;
    expect(migrateCard.querySelector('[data-upgrade-stage="may_commit"]')?.getAttribute("data-state")).toBe("active");
    expect(migrateCard.textContent).toContain("Automatic rollback is disabled once migration changes commit.");

    await pushHubUpdate(baseStatus({
      state: "confirming",
      upgrade: {
        epoch: EPOCH,
        revision: 6,
        candidate_id: CANDIDATE,
        attempt: { id: ATTEMPT, phase: "confirming" },
      },
    }), false);
    const confirmCard = updateCard().querySelector('[data-upgrade-attempt="confirming"]')!;
    expect(confirmCard.querySelector('[data-upgrade-stage="may_commit"]')?.getAttribute("data-state")).toBe("done");
    expect(confirmCard.querySelector('[data-upgrade-stage="confirming"]')?.getAttribute("data-state")).toBe("active");

    // Recovery blocked: shows alert guidance, disables Update hub, keeps Check for updates enabled.
    await pushHubUpdate(baseStatus({
      state: "failed",
      error: "The Persona server needs recovery. Check the recovery instructions on the computer running the Persona server.",
      upgrade: {
        epoch: EPOCH,
        revision: 7,
        candidate_id: CANDIDATE,
        attempt: { id: ATTEMPT, phase: "recovery_blocked", next_step: "inspect_local_recovery" },
      },
    }), false);
    const recoveryAlert = updateCard().querySelector('[data-upgrade-attempt="recovery_blocked"]')!;
    expect(recoveryAlert.getAttribute("role")).toBe("alert");
    expect(recoveryAlert.textContent).toContain("Automatic rollback is blocked");
    expect(recoveryAlert.textContent).toContain("Do not force a downgrade.");
    expect(recoveryAlert.textContent).toContain("Inspect the local recovery checklist on the computer running the Persona server.");
    expect(button("Update Persona server")?.disabled).toBe(true);
    expect(button("Check for updates")?.disabled).toBe(false);
    expect(updateCard().querySelector("[data-upgrade-gate-reason]")?.textContent).toContain(
      "Updating is disabled until recovery is completed on the computer running the Persona server.",
    );
  });

  it("gates Apply backup and suppresses Up to date during recovery_blocked", async () => {
    backups = [{
      id: "snap-1",
      version: "web-dev-111111111111-202612010000",
      build: 90,
      commit: "1".repeat(40),
      updated_at: "2026-12-01T00:00:00Z",
      created_at: "2026-12-01T01:00:00Z",
    }];
    await mount(baseStatus({
      source: "web-dev",
      state: "idle",
      error: undefined,
      latest: { version: "v1.0.0", build: 100, newer: false, bad: false, commit: "a".repeat(40) },
      development: { configured: true, branch: "main", current_commit: "a".repeat(40) },
      upgrade: {
        epoch: EPOCH,
        revision: 1,
        attempt: { id: ATTEMPT, phase: "recovery_blocked", next_step: "inspect_local_recovery" },
      },
    }));

    expect(updateCard().textContent).not.toContain("Up to date");
    const select = host.querySelector<HTMLSelectElement>('select[aria-label="Update version"]')!;
    await act(async () => {
      select.value = "snap-1";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(button("Apply backup")?.disabled).toBe(true);
    expect(button("Inspect backup contents")?.disabled).toBe(false);
    expect(button("Check for updates")?.disabled).toBe(false);
  });

  it("replays every cross-client hub-upgrade fixture case without errors", async () => {
    const cases = fixture.cases as { name: string; event: HubUpdateEvent }[];
    await mount(cases[0].event.update);
    expect(updateCard().querySelector("[data-upgrade-status]")).toBeNull();

    for (const sample of cases.slice(1)) {
      await pushHubUpdate(sample.event.update, false);
      if (sample.name === "pinned Docker") {
        expect(updateCard().querySelector("[data-upgrade-status]")).toBeNull();
        expect(updateCard().textContent).toContain("ghcr.io/nwverse/persona:2.0.0");
      } else {
        expect(updateCard().querySelector("[data-upgrade-status]")).not.toBeNull();
      }
      if (sample.name === "candidate checks" || sample.name === "recovery") {
        expect(button("Update Persona server")?.disabled).toBe(true);
        expect(button("Check for updates")?.disabled).toBe(false);
      }
    }
  });

  it("preserves authorized GET private details when redacted pushes deliver upgrade status and ignores stale GET replies", async () => {
    const fullAuthorized = baseStatus({
      source: "web-dev",
      source_behind: true,
      update_url: "https://updates.example.com/releases",
      update_url_from: "hub.json",
      development: {
        configured: true,
        branch: "main",
        current_commit: "a".repeat(40),
        backup_directory: "/srv/private-backups",
        backup_default_directory: "/var/default-backups",
        backup_directory_is_default: false,
        backup_retain: 5,
        builtin_quiesce: true,
      },
      latest: {
        version: "v2.0.0",
        build: 200,
        notes: "Authorized candidate release notes",
        newer: true,
        bad: false,
        commit: "b".repeat(40),
      },
      upgrade: {
        epoch: EPOCH,
        revision: 1,
        candidate_id: CANDIDATE,
      },
    });

    let resolveRefresh!: (s: HubUpdateStatus) => void;
    let getCount = 0;
    onGetUpdate = () => {
      getCount++;
      if (getCount === 1) return fullAuthorized;
      return new Promise<HubUpdateStatus>((resolve) => {
        resolveRefresh = resolve;
      });
    };

    await mount(fullAuthorized);
    const folderInput = host.querySelector<HTMLInputElement>('[data-settings-group="hub-dev-backup"] input')!;
    expect(folderInput.value).toBe("/srv/private-backups");
    expect(updateCard().textContent).toContain("Authorized candidate release notes");

    // Redacted push omits backup_directory, backup_default_directory, latest.notes, update_url, and adds upgrade checks.
    const redactedPush: HubUpdateStatus = {
      ...fullAuthorized,
      update_url: undefined,
      update_url_from: undefined,
      development: {
        configured: true,
        branch: "main",
        current_commit: "a".repeat(40),
        backup_directory_is_default: false,
        backup_retain: 5,
        builtin_quiesce: true,
      },
      latest: {
        version: "v2.0.0",
        build: 200,
        newer: true,
        bad: false,
        commit: "b".repeat(40),
      },
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        checks: [
          { category: "db", severity: "blocking", code: "database_incompatible", affected: ["hub_database"], next_step: "check_backup" },
        ],
      },
    };
    await pushHubUpdate(redactedPush, true);

    // Private fields survive immediately while new upgrade checks render and gate Update hub.
    expect(folderInput.value).toBe("/srv/private-backups");
    expect(updateCard().textContent).toContain("Authorized candidate release notes");
    expect(updateCard().querySelector('[data-upgrade-category="db"]')).not.toBeNull();
    expect(button("Update Persona server")?.disabled).toBe(true);

    // A newer push overtakes the in-flight GET refresh; when the stale GET resolves later it must not revert the UI.
    const staleResolve = resolveRefresh;
    await pushHubUpdate({
      ...redactedPush,
      state: "downloading",
      upgrade: {
        epoch: EPOCH,
        revision: 3,
        candidate_id: CANDIDATE,
        attempt: { id: ATTEMPT, phase: "backing_up", percent: 40 },
      },
    }, true);
    expect(updateCard().querySelector('[data-upgrade-attempt="backing_up"]')).not.toBeNull();
    expect(updateCard().textContent).toContain("40%");

    await act(async () => staleResolve(fullAuthorized));
    expect(updateCard().querySelector('[data-upgrade-attempt="backing_up"]')).not.toBeNull();
    expect(folderInput.value).toBe("/srv/private-backups");
  });

  it("preserves the authorized update source warning across a redacted push with upgrade checks", async () => {
    const authorizedBehind = baseStatus({
      source: "release",
      source_behind: true,
      update_url: "https://updates.example.com/custom-feed",
      update_url_from: "hub.json",
      latest: { version: "v0.9.0", build: 90, newer: false, bad: false },
    });
    onGetUpdate = () => new Promise<HubUpdateStatus>(() => {});
    await mount(authorizedBehind);
    // Initial mount uses our stubbed GET; drive via pushHubUpdate(full, false) then redacted push.
    await pushHubUpdate(authorizedBehind, false);
    expect(updateCard().textContent).toContain("https://updates.example.com/custom-feed");

    await pushHubUpdate({
      ...authorizedBehind,
      update_url: undefined,
      update_url_from: undefined,
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        checks: [
          { category: "config", severity: "warning", code: "configuration_incompatible", affected: ["configuration"], next_step: "review_configuration" },
        ],
      },
    }, true);
    expect(updateCard().textContent).toContain("https://updates.example.com/custom-feed");
    expect(updateCard().querySelector('[data-upgrade-category="config"]')).not.toBeNull();
  });

  it("degrades gracefully when a future Hub sends unknown enum values", async () => {
    const futureUpgrade = {
      epoch: EPOCH,
      revision: 1,
      checks: [
        {
          category: "future_subsystem",
          severity: "future_level",
          code: "future_code",
          affected: ["future_target"],
          next_step: "future_action",
        },
      ],
      attempt: {
        id: ATTEMPT,
        phase: "future_phase",
        percent: 120,
      },
    } as unknown as HubUpgradeStatus;

    await mount(baseStatus({ upgrade: futureUpgrade }));
    const text = updateCard().textContent ?? "";
    expect(text).not.toContain("settings-hubsettings.");
    expect(text).toContain("Other");
    expect(text).toContain("Review this compatibility finding before updating.");
    expect(text).toContain("future target");
    expect(text).toContain("future phase");
    expect(updateCard().querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")).toBe("100");
  });

  it("localizes checks and recovery guidance cleanly in en, zh-Hans, and ja with no raw keys", async () => {
    const sample = baseStatus({
      state: "failed",
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        checks: [
          { category: "db", severity: "blocking", code: "database_incompatible", affected: ["hub_database"], next_step: "check_backup" },
          { category: "extension", severity: "warning", code: "extension_incompatible", affected: ["extensions"], next_step: "update_extension" },
          { category: "api_mcp", severity: "info", code: "api_mcp_change", affected: ["mcp_tools"], next_step: "review_api_mcp" },
        ],
        attempt: { id: ATTEMPT, phase: "recovery_blocked", next_step: "inspect_local_recovery" },
      },
    });

    const expected: Record<"en" | "zh-Hans" | "ja", string[]> = {
      en: ["Update checks", "Database", "Automatic rollback is blocked", "Do not force a downgrade."],
      "zh-Hans": ["更新前检查", "数据库迁移", "已阻断自动回退，需先完成恢复", "切勿强行降级"],
      ja: ["アップデート前チェック", "データベース", "自動ロールバックがブロックされました", "強制ダウングレードは行わないでください"],
    };

    for (const lang of ["en", "zh-Hans", "ja"] as const) {
      await initI18n(lang);
      await mount(sample);
      const text = updateCard().textContent ?? "";
      expect(text).not.toContain("settings-hubsettings.");
      for (const phrase of expected[lang]) {
        expect(text, `${lang} missing ${phrase}`).toContain(phrase);
      }
      await act(async () => root.unmount());
      root = createRoot(host);
    }
  });

  it("does not show a false copied toast when copying a Docker update command fails", async () => {
    await initI18n("en");
    dropToastsSaying("Copied");
    dropToastsSaying("Couldn't copy");
    const prevClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    const prevExecCommand = document.execCommand;
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: vi.fn(async () => { throw new Error("denied"); }) },
    });
    document.execCommand = vi.fn(() => false);
    try {
      current = baseStatus({ channel: "docker", can_update: false });
      await act(async () => root.render(<><HubSettings /><Toasts /></>));
      const copyBtn = updateCard().querySelector<HTMLButtonElement>('button[aria-label="Copy"]');
      expect(copyBtn).not.toBeNull();
      await act(async () => {
        copyBtn!.click();
        await Promise.resolve();
      });
      const toasts = [...document.querySelectorAll('[aria-live="polite"] > div')].map((el) => el.textContent);
      expect(toasts).toEqual(["Couldn't copy"]);
    } finally {
      if (prevClipboard) Object.defineProperty(navigator, "clipboard", prevClipboard);
      else Reflect.deleteProperty(navigator, "clipboard");
      document.execCommand = prevExecCommand;
      act(() => {
        dropToastsSaying("Copied");
        dropToastsSaying("Couldn't copy");
      });
    }
  });

  it("shows affected devices (online first, long-offline collapsed), opens confirmation dialog, and sends confirm_client_compat", async () => {
    const compatStatus = baseStatus({
      auto: true,
      confirm_client_compat: "tok-confirm-1",
      upgrade: {
        epoch: EPOCH,
        revision: 4,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 2,
        previously_incompatible_count: 1,
        affected_clients: [
          {
            name: "Archive iPad",
            platform: "ipados",
            version: "1.1.0",
            build: "110",
            online: false,
            previously_incompatible: false,
            collapsed: true,
            last_seen: "2026-10-01T00:00:00Z",
          },
          {
            name: "Studio Mac",
            platform: "macos",
            version: "1.2.0",
            build: "120",
            online: false,
            previously_incompatible: false,
            collapsed: false,
            last_seen: "2026-12-11T10:00:00Z",
          },
          {
            name: "Pocket iPhone",
            platform: "ios",
            version: "1.2.0",
            build: "120",
            online: true,
            previously_incompatible: false,
            collapsed: false,
            last_seen: "2026-12-12T10:00:00Z",
          },
        ],
      },
    });

    await mount(compatStatus);

    const warningCard = updateCard().querySelector("[data-upgrade-client-warning]")!;
    expect(warningCard).not.toBeNull();
    expect(warningCard.textContent).toContain("Automatic updates are paused");

    // Primary devices appear online-first; collapsed long-offline device is folded by default.
    const primaryNames = [...warningCard.querySelectorAll('[data-affected-client][data-client-collapsed="false"] .truncate.font-medium')].map((el) => el.textContent);
    expect(primaryNames).toEqual(["Pocket iPhone", "Studio Mac"]);
    expect(warningCard.querySelector('[data-affected-client][data-client-collapsed="true"]')).toBeNull();

    const toggle = warningCard.querySelector<HTMLButtonElement>("[data-affected-clients-collapsed] button")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await act(async () => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(warningCard.querySelector('[data-affected-client][data-client-collapsed="true"]')?.textContent).toContain("Archive iPad");

    // Manual update stays enabled and opens the confirmation dialog instead of posting directly.
    const updateBtn = button("Update Persona server")!;
    expect(updateBtn.disabled).toBe(false);
    await act(async () => updateBtn.click());
    expect(updateApi.mock.calls.filter(([path, opts]) => path === "/hub/update" && opts?.method === "POST")).toHaveLength(0);

    const dialog = document.querySelector("[data-upgrade-client-confirm]")!;
    expect(dialog).not.toBeNull();
    expect(dialog.closest('[role="dialog"]')?.textContent).toContain("Update apps first");
    expect(dialog.closest('[role="dialog"]')?.textContent).toContain("Upgrade server anyway");

    // Clicking "Update apps first" closes the dialog without upgrading.
    const dialogRoot = dialog.closest('[role="dialog"]')!;
    const cancelBtn = [...dialogRoot.querySelectorAll("button")].find((b) => b.textContent === "Update apps first")!;
    await act(async () => cancelBtn.click());
    expect(document.querySelector("[data-upgrade-client-confirm]")).toBeNull();

    // Opening again and confirming sends POST /hub/update with confirm_client_compat.
    await act(async () => updateBtn.click());
    const confirmRoot = document.querySelector("[data-upgrade-client-confirm]")!.closest('[role="dialog"]')!;
    const confirmBtn = [...confirmRoot.querySelectorAll("button")].find((b) => b.textContent === "Upgrade server anyway")!;
    await act(async () => confirmBtn.click());
    expect(updateApi).toHaveBeenCalledWith("/hub/update", {
      method: "POST",
      json: { confirm_client_compat: "tok-confirm-1" },
    });
  });

  it("refreshes authorized details when a redacted push lacks confirm_client_compat and handles 409 re-challenge", async () => {
    const redactedWarning = baseStatus({
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
      },
    });
    const authorizedWarning = baseStatus({
      confirm_client_compat: "tok-fresh-1",
      upgrade: {
        epoch: EPOCH,
        revision: 2,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
        affected_clients: [{ name: "Pocket iPhone", platform: "ios", version: "1.2.0", online: true, previously_incompatible: false, collapsed: false }],
      },
    });
    const refreshedConflict = baseStatus({
      confirm_client_compat: "tok-fresh-2",
      upgrade: {
        epoch: EPOCH,
        revision: 3,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 2,
        affected_clients: [
          { name: "Pocket iPhone", platform: "ios", version: "1.2.0", online: true, previously_incompatible: false, collapsed: false },
          { name: "Travel Android", platform: "android", version: "1.1.0", online: true, previously_incompatible: false, collapsed: false },
        ],
      },
    });

    let gets = 0;
    onGetUpdate = () => {
      gets++;
      return gets === 1 ? redactedWarning : authorizedWarning;
    };
    await mount(redactedWarning);

    // Opening confirmation auto-fetches authorized details with the confirmation token.
    await act(async () => button("Update Persona server")!.click());
    expect(gets).toBe(2);
    expect(document.querySelector("[data-upgrade-client-confirm]")?.textContent).toContain("Pocket iPhone");

    // Simulate a 409 because a second device connected before confirmation.
    updateApi.mockImplementationOnce(async () => {
      throw new ApiError(409, "Client compatibility confirmation required", refreshedConflict as unknown as Record<string, unknown>, true);
    });
    const confirmRoot = document.querySelector("[data-upgrade-client-confirm]")!.closest('[role="dialog"]')!;
    const confirmBtn = [...confirmRoot.querySelectorAll("button")].find((b) => b.textContent === "Upgrade server anyway")!;
    await act(async () => confirmBtn.click());

    const dialog = document.querySelector("[data-upgrade-client-confirm]")!;
    expect(dialog).not.toBeNull();
    expect(dialog.querySelector("[data-upgrade-confirm-notice]")).not.toBeNull();
    expect(dialog.textContent).toContain("Travel Android");

    // Confirming again sends the refreshed token from the 409 response.
    const nextConfirmBtn = [...dialog.closest('[role="dialog"]')!.querySelectorAll("button")].find((b) => b.textContent === "Upgrade server anyway")!;
    await act(async () => nextConfirmBtn.click());
    expect(updateApi).toHaveBeenLastCalledWith("/hub/update", {
      method: "POST",
      json: { confirm_client_compat: "tok-fresh-2" },
    });
  });

  it("never offers confirmation skip on hard_block and disables both Update and Update now", async () => {
    await mount(baseStatus({
      state: "waiting_idle",
      busy: [{ machine_id: "m1", machine: "Mac", title: "Running agent" }],
      upgrade: {
        epoch: EPOCH,
        revision: 5,
        candidate_id: CANDIDATE,
        risk: "hard_block",
        checks: [{ category: "db", severity: "blocking", code: "database_incompatible", next_step: "check_backup" }],
      },
    }));

    expect(updateCard().querySelector("[data-upgrade-client-warning]")).toBeNull();
    expect(document.querySelector("[data-upgrade-client-confirm]")).toBeNull();
    expect(button("Update now…")?.disabled).toBe(true);
    expect(host.textContent).not.toContain("Upgrade server anyway");
  });

  it("shows an honest pre-build compatibility hint for web-dev discovered updates before checks exist", async () => {
    await mount(baseStatus({
      source: "web-dev",
      state: "available",
      development: { configured: true, branch: "main", current_commit: "a".repeat(40) },
      latest: { version: "web-dev-new", build: 202612120001, newer: true, bad: false, commit: "b".repeat(40) },
      upgrade: undefined,
    }));

    expect(updateCard().querySelector("[data-webdev-compat-hint]")?.textContent).toBe(
      "Compatibility will be checked after building.",
    );
  });

  it("preserves line breaks in candidate release notes with whitespace-pre-line", async () => {
    const multilineNotes = "Bridge release required.\n\nRun:\npersonad upgrade --bridge\n\nChangelog:\n- Compatibility check";
    await mount(baseStatus({
      latest: {
        version: "v2.0.0",
        build: 200,
        released: "2026-12-02T09:00:00Z",
        notes: multilineNotes,
        newer: true,
        bad: false,
      },
    }));

    const notesEl = [...updateCard().querySelectorAll("p")].find((el) => el.textContent === multilineNotes);
    expect(notesEl).toBeDefined();
    expect(notesEl!.className).toContain("whitespace-pre-line");
    expect(notesEl!.className).toContain("leading-relaxed");
    expect(notesEl!.className).toContain("break-words");
  });

  it("shows a prominent self-lockout alert at the top of confirm_client_compat when upgrade.checks affects initiating_client", async () => {
    const selfLockoutStatus = baseStatus({
      confirm_client_compat: "tok-self-1",
      upgrade: {
        epoch: EPOCH,
        revision: 6,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
        checks: [
          {
            category: "client",
            severity: "warning",
            code: "client_incompatible",
            affected: ["initiating_client"],
            next_step: "update_client",
          },
        ],
        affected_clients: [
          { name: "This Browser", platform: "web", version: "1.2.0", online: true, previously_incompatible: false, collapsed: false },
        ],
      },
    });

    const expected: Record<"en" | "zh-Hans" | "ja", [string, string]> = {
      en: ["This device will be disconnected after upgrading", "cannot roll back from here"],
      "zh-Hans": ["当前正在操作的设备将在升级后断开", "无法在此页面回滚"],
      ja: ["操作中のこのデバイスはアップデート後に切断されます", "ロールバックできなくなります"],
    };

    for (const lang of ["en", "zh-Hans", "ja"] as const) {
      await initI18n(lang);
      await mount(selfLockoutStatus);
      const updateBtn = [...host.querySelectorAll("button")].find((b) =>
        b.className.includes("bg-accent") && !b.disabled,
      )!;
      await act(async () => updateBtn.click());

      const dialog = document.querySelector("[data-upgrade-client-confirm]")!;
      const alert = dialog.querySelector("[data-upgrade-self-lockout]")!;
      expect(alert, `${lang} missing self-lockout alert`).not.toBeNull();
      expect(alert.getAttribute("role")).toBe("alert");
      expect(dialog.firstElementChild).toBe(alert);
      expect(alert.textContent).toContain(expected[lang][0]);
      expect(alert.textContent).toContain(expected[lang][1]);
      expect(alert.textContent).not.toContain("settings-hubsettings.");

      await act(async () => root.unmount());
      root = createRoot(host);
    }

    // Without initiating_client in checks, no self-lockout alert is shown.
    await initI18n("en");
    await mount(baseStatus({
      confirm_client_compat: "tok-other-1",
      upgrade: {
        epoch: EPOCH,
        revision: 7,
        candidate_id: CANDIDATE,
        risk: "client_compat_warning",
        newly_incompatible_count: 1,
        checks: [
          {
            category: "client",
            severity: "warning",
            code: "client_incompatible",
            affected: ["active_clients"],
            next_step: "update_client",
          },
        ],
        affected_clients: [
          { name: "Pocket iPhone", platform: "ios", version: "1.2.0", online: true, previously_incompatible: false, collapsed: false },
        ],
      },
    }));
    await act(async () => button("Update Persona server")!.click());
    expect(document.querySelector("[data-upgrade-client-confirm]")).not.toBeNull();
    expect(document.querySelector("[data-upgrade-self-lockout]")).toBeNull();
  });
});
