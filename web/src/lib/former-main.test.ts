// @vitest-environment jsdom
import { expect, it, vi } from "vitest";
import { formerMainMenuItems, resolveFormerMainSessions } from "./former-main";
import type { Session } from "./types";

it("lists only available former mains in server order and opens the exact computer and conversation", () => {
  const previous = (session_id: string, machine_id = "computer") => ({ machine_id, session_id, until: "2026-01-01T00:00:00Z" });
  const row = (id: string) => ({ ...previous(id), title: id, assistant: true }) as unknown as Session;
  const entries = resolveFormerMainSessions(
    [previous("current"), previous("newer"), previous("gone"), previous("older", "another"),
      previous("missing"), previous("older"), previous("newer")],
    [row("older"), row("current"), row("newer"), { ...row("gone"), deleted: true }],
    "current",
  );
  expect(entries.map((e) => e.session.session_id)).toEqual(["newer", "older"]);
  const go = vi.fn();
  const menu = formerMainMenuItems(entries, undefined, go);
  expect(go).not.toHaveBeenCalled();
  menu[0].onSelect?.();
  expect(go).toHaveBeenCalledWith(expect.objectContaining({ name: "persona", mid: "computer", sid: "newer" }));
});
