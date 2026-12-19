import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { projectBranchView, selectBranchVersion, slicePrefix, type BranchViewInput } from "../../lib/branch-view";
import { chatLines } from "../../lib/turns";
import type { BranchGroup, BranchPayload, Item } from "../../lib/types";
import { BranchSwitcherPill, HistoryBranchBanner } from "./BranchHistoryViewer";

const group: BranchGroup = {
  group_id: "edit",
  anchor_item_id: "anchor#0",
  current_index: 3,
  total: 3,
  versions: [
    { version_index: 1, branch_id: "first" },
    { version_index: 2, branch_id: "second" },
    { version_index: 3, current: true, item_id: "current#0" },
  ],
};
const prior: Item = { id: "prior#0", seq: 1, role: "user", kind: "text", text: "Earlier question" };
const anchor: Item = { id: "anchor#0", seq: 2, role: "assistant", kind: "text", text: "Earlier reply" };
const current: Item = { id: "current#0", seq: 7, role: "user", kind: "text", branch_group: group };
const oldReply: Item & { streaming: boolean } = {
  id: "reply#0", seq: 4, role: "assistant", kind: "text", text: "Recorded reply", streaming: true,
};
const payload: BranchPayload = {
  branch_id: "first",
  group_id: group.group_id,
  anchor_item_id: group.anchor_item_id,
  replaced_item_id: "first#0",
  superseded_by_item_id: current.id,
  version_index: 1,
  total: 3,
  return_version_index: 3,
  kind: "edit",
  read_only: true,
  items: [{ id: "first#0", seq: 3, role: "user", kind: "text", text: "Original question" }, oldReply],
};
const input: BranchViewInput = {
  active_items: [prior, anchor, current],
  active_feed: [],
  tail_branches: [],
  branch_payloads: { first: payload },
  selected_branch: null,
};

describe("history version switching", () => {
  it("keeps 1/3 and Return to current (3/3) after the active version group leaves the page", () => {
    expect(projectBranchView(input).switchers[current.id]).toMatchObject({ current_index: 3, total: 3 });
    const selected = selectBranchVersion(group, 1)!;
    const historical = projectBranchView({
      ...input,
      active_items: [prior, anchor],
      branch_payloads: { first: { ...payload, total: undefined, return_version_index: undefined } },
      selected_branch: { ...selected, group },
    });
    const switcher = historical.switchers["first#0"];
    expect(switcher).toMatchObject({ current_index: 1, total: 3, can_prev: false, can_next: true });
    expect(renderToStaticMarkup(<BranchSwitcherPill switcher={switcher} onSelect={() => {}} />)).toContain(">1/3<");
    expect(renderToStaticMarkup(<HistoryBranchBanner banner={historical.banner} onReturn={() => {}} />))
      .toContain("返回当前版本（3/3）");
    expect(selectBranchVersion(group, 2)).toEqual({ group_id: "edit", branch_id: "second" });
    expect(selectBranchVersion(group, 3)).toBeNull();
  });

  it("takes the total and return version from the payload when opened outside the active page", () => {
    const historical = projectBranchView({
      ...input,
      active_items: [prior, anchor],
      selected_branch: selectBranchVersion(group, 1),
    });
    expect(historical.banner).toEqual({ version_index: 1, total: 3, return_version_index: 3 });
  });

  it("still says an earlier, read-only version when an older hub sends no count (#24309)", () => {
    const tail: BranchPayload = {
      branch_id: "tail",
      group_id: "bg_tail",
      anchor_item_id: anchor.id,
      replaced_item_id: "rewound#0",
      version_index: 1,
      kind: "rewind",
      read_only: true,
      items: [{ id: "rewound#0", seq: 3, role: "user", kind: "text", text: "Rewound question" }],
    };
    const view = (branch: BranchPayload) => projectBranchView({
      ...input,
      active_items: [prior, anchor],
      branch_payloads: { tail: branch },
      selected_branch: { group_id: "bg_tail", branch_id: "tail" },
    });
    const older = view(tail);
    expect(older.viewing_history).toBe(true);
    expect(older.banner).toBeNull();
    const html = renderToStaticMarkup(<HistoryBranchBanner banner={older.banner} onReturn={() => {}} />);
    expect(html).toContain("正在查看历史版本 · 只读");
    expect(html).toContain("返回当前版本");
    expect(html).not.toMatch(/\d\/\d/);
    expect(renderToStaticMarkup(
      <HistoryBranchBanner banner={view({ ...tail, total: 2, return_version_index: 2 }).banner} onReturn={() => {}} />,
    )).toContain("正在查看历史版本（1/2）· 只读");
  });

  it("preserves the captured prefix when a newer page drops its anchor", () => {
    const prefix = slicePrefix(input.active_items, group.anchor_item_id);
    const historical = projectBranchView({
      ...input,
      active_items: [current],
      selected_branch: { ...selectBranchVersion(group, 1)!, group, prefix },
    });
    expect(historical.visible_item_ids).toEqual(["prior#0", "anchor#0", "first#0", "reply#0"]);
  });

  it("keeps loaded earlier messages and stops before the replacement if the anchor is absent", () => {
    const historical = projectBranchView({
      ...input,
      active_items: [prior, current],
      selected_branch: selectBranchVersion(group, 1),
    });
    expect(historical.visible_item_ids).toEqual(["prior#0", "first#0", "reply#0"]);
  });

  it("renders an interrupted historical reply as recorded text without live state", () => {
    const historical = projectBranchView({ ...input, selected_branch: selectBranchVersion(group, 1) });
    expect(historical.visible_items.at(-1)).toMatchObject({ text: "Recorded reply" });
    expect(historical.visible_items.at(-1)).not.toHaveProperty("streaming");
    expect(oldReply.streaming).toBe(true);
    const lines = chatLines(historical.visible_items, { live: !historical.viewing_history });
    expect(lines.at(-1)).toMatchObject({ kind: "segment", live: false, seg: { answer: { id: "reply#0" } } });
  });
});
