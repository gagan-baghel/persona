// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  clearRoleIconOverride,
  DEFAULT_ROLE_ICON_PACK,
  MAX_ROLE_ICON_DATA_URL_LENGTH,
  normalizeRoleSlot,
  readRoleIconOverrides,
  resetAllRoleIconOverrides,
  ROLE_ICON_OVERRIDES_KEY,
  ROLE_ICON_SLOTS,
  setRoleIconOverride,
} from "../lib/role-icons";
import RoleIconOverridesPanel from "../views/settings/RoleIconOverridesPanel";
import { isTaskLeaderSession, sessionRpgRole, taskRpgRole } from "./RoleIconImage";
import type { RpgRole } from "../lib/role-icons";
import { RpgRoleIcon, rpgRoleLabel } from "./RoleIconImage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  localStorage.clear();
});

const ALL_ROLES: readonly RpgRole[] = ["wizard", "wraith", "orc", "goblin", "skeleton", "watcher-eye", "courier"];

describe("RpgRoleIcon & rpg_role_icons Lab toggle", () => {
  it("renders all 7 RPG role icons with semantic token backdrop, dimensions, and hover titles", () => {
    act(() => root.render(
      <div>
        {ALL_ROLES.map((role) => <RpgRoleIcon key={role} role={role} size={22} />)}
        <RpgRoleIcon role="goblin" size={16} />
        <RpgRoleIcon role="wizard" size={26} />
        <RpgRoleIcon role="courier" size={24} />
      </div>,
    ));

    for (const role of ALL_ROLES) {
      const img = host.querySelector<HTMLImageElement>(`img[data-rpg-role="${role}"][width="22"]`);
      expect(img).not.toBeNull();
      expect(img!.getAttribute("width")).toBe("22");
      expect(img!.getAttribute("height")).toBe("22");
      expect(img!.title).toBe(rpgRoleLabel(role));
      const classes = [...img!.classList];
      expect(classes).toContain("bg-ink/[0.03]");
      expect(classes.some((c) => c.startsWith("ring-"))).toBe(false);
      expect(classes).toEqual(expect.arrayContaining(["dark:bg-ink/[0.07]", "dark:ring-1", "dark:ring-inset", "dark:ring-line/70"]));
      expect(img!.style.filter).toBe("");
      expect(img!.className).toContain("rounded-tile");
      expect(img!.className).toContain("p-[1.5px]");
      expect(img!.className).toContain("object-contain");
      expect(img!.className).toContain("shrink-0");
      expect(img!.getAttribute("src")).toBeTruthy();
    }
    expect(host.querySelector('img[data-rpg-role="goblin"][width="16"]')?.className).toContain("rounded-tile");
    expect(host.querySelector('img[data-rpg-role="wizard"][width="26"]')?.className).toContain("rounded-tile");
    expect(host.querySelector('img[data-rpg-role="wizard"][width="26"]')?.className).toContain("p-[1px]");
    expect(host.querySelector('img[data-rpg-role="courier"][width="24"]')?.className).toContain("p-[1px]");
    expect(host.querySelector('img[data-rpg-role][class*="rounded-["]')).toBeNull();
  });

  it("classifies task leader sessions vs worker sessions accurately", () => {
    expect(isTaskLeaderSession(undefined)).toBe(false);
    expect(isTaskLeaderSession({})).toBe(false);
    expect(isTaskLeaderSession({ children: { total: 1, sides: 1 } })).toBe(false);
    expect(isTaskLeaderSession({ children: { total: 2, workers: 2 } })).toBe(true);
    expect(isTaskLeaderSession({ children: { total: 2, sides: 1 } })).toBe(false);
    expect(isTaskLeaderSession({ running_subagents: 1 })).toBe(false);
    expect(sessionRpgRole({ subagents: [{ id: "a", session_id: "child" }] })).toBe("goblin");
    expect(sessionRpgRole({ is_subagent: true })).toBe("skeleton");
    expect(sessionRpgRole({ parent_session_id: "parent" })).toBe("skeleton");
    expect(sessionRpgRole({ folded_under: "lead", folded_as: "worker" })).toBe("goblin");
    expect(sessionRpgRole({ folded_under: "lead", folded_as: "side" })).toBe("goblin");
    expect(sessionRpgRole({ space_role: "leader", is_subagent: true })).toBe("orc");
    expect(isTaskLeaderSession({ space_role: "leader" })).toBe(true);
  });

  it("distinguishes task delegation from linked sessions and internal spawns", () => {
    const agent = { machine_id: "m", session_id: "primary", linked_at: "" };
    expect(taskRpgRole({}, [agent, { ...agent, session_id: "child", source: "spawned" }])).toBe("goblin");
    expect(taskRpgRole({}, [{ ...agent, source: "space", released_at: "past" }])).toBe("goblin");
    expect(taskRpgRole({}, [{ ...agent, source: "space" }])).toBe("orc");
    expect(taskRpgRole({}, [], true)).toBe("orc");
  });

  it("resolves semantic role slots and legacy aliases, validates custom overrides, and updates icons reactively", () => {
    const samplePng = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=";
    expect(normalizeRoleSlot("wizard")).toBe("main_chat");
    expect(normalizeRoleSlot("worker")).toBe("worker");
    expect(normalizeRoleSlot("courier")).toBe("scheduled_task");
    expect(normalizeRoleSlot("scheduled_task")).toBe("scheduled_task");
    expect(ROLE_ICON_SLOTS).toEqual(ALL_ROLES.map(normalizeRoleSlot));
    expect(normalizeRoleSlot("skeleton")).toBe("subagent");
    expect(ROLE_ICON_SLOTS).toContain("scheduled_task");

    expect(setRoleIconOverride("worker", "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=")).toEqual({
      ok: false,
      reason: "invalid_format",
    });
    expect(setRoleIconOverride("worker", `data:image/png;base64,${"A".repeat(MAX_ROLE_ICON_DATA_URL_LENGTH)}`)).toEqual({
      ok: false,
      reason: "too_large",
    });

    act(() => root.render(<RpgRoleIcon role="worker" size={20} />));
    const img = () => host.querySelector<HTMLImageElement>('img[data-role-slot="worker"]')!;
    expect(img().getAttribute("data-rpg-role")).toBe("goblin");
    expect(img().getAttribute("src")).toBe(DEFAULT_ROLE_ICON_PACK.assets.worker);

    act(() => {
      expect(setRoleIconOverride("goblin", samplePng)).toEqual({ ok: true });
    });
    expect(img().getAttribute("src")).toBe(samplePng);
    expect(JSON.parse(localStorage.getItem(ROLE_ICON_OVERRIDES_KEY) ?? "{}")).toEqual({ worker: samplePng });

    act(() => {
      clearRoleIconOverride("worker");
    });
    expect(img().getAttribute("src")).toBe(DEFAULT_ROLE_ICON_PACK.assets.worker);
    expect(localStorage.getItem(ROLE_ICON_OVERRIDES_KEY)).toBeNull();

    // Corrupted JSON falls back cleanly to empty overrides
    localStorage.setItem(ROLE_ICON_OVERRIDES_KEY, "{not-valid-json");
    expect(readRoleIconOverrides()).toEqual({});
  });

  it("supports single and full reset in the local editor", () => {
    const sampleWebp = "data:image/webp;base64,UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA=";
    setRoleIconOverride("skeleton", sampleWebp);
    expect(readRoleIconOverrides().subagent).toBe(sampleWebp);
    setRoleIconOverride("supervision", sampleWebp);

    act(() => root.render(<RoleIconOverridesPanel />));
    expect(host.querySelector("[data-role-icon-overrides]")).not.toBeNull();
    for (const slot of ROLE_ICON_SLOTS) {
      expect(host.querySelector(`[data-role-icon-slot-row="${slot}"]`)).not.toBeNull();
    }
    expect(host.querySelector('[data-role-icon-reset="subagent"]')).not.toBeNull();
    expect(host.querySelector("[data-role-icon-reset-all]")).not.toBeNull();

    act(() => {
      host.querySelector<HTMLButtonElement>('[data-role-icon-reset="subagent"]')?.click();
    });
    expect(readRoleIconOverrides().subagent).toBeUndefined();
    expect(readRoleIconOverrides().supervision).toBe(sampleWebp);

    act(() => {
      host.querySelector<HTMLButtonElement>("[data-role-icon-reset-all]")?.click();
    });
    expect(readRoleIconOverrides()).toEqual({});
    expect(host.querySelector("[data-role-icon-reset-all]")).toBeNull();

    resetAllRoleIconOverrides();
  });
});
