// Consumes all shared cross-platform contract fixtures in spec/fixtures/rewind-edit/ (#18238).
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { evaluateRewindEdit, type RewindEditEligibility, type RewindEditEligibilityInput } from "./rewind-edit";
import { projectBranchView, type BranchBannerState, type BranchSwitcherState, type BranchViewInput, type TailDisclosureState } from "./branch-view";
import { mergeItems } from "./turns";

interface EligibilityFixtureDoc {
  version: number;
  cases: {
    name: string;
    description: string;
    input: RewindEditEligibilityInput;
    expected: RewindEditEligibility;
  }[];
}

interface BranchViewFixtureDoc {
  version: number;
  cases: {
    name: string;
    description: string;
    input: BranchViewInput;
    expected: {
      viewing_history: boolean;
      composer_read_only: boolean;
      banner: BranchBannerState | null;
      visible_item_ids: string[];
      visible_feed_ids: string[];
      switchers: Record<string, BranchSwitcherState>;
      tail_disclosure: TailDisclosureState | null;
    };
  }[];
}

const FIXTURE_DIR = resolve(__dirname, "../../../spec/fixtures/rewind-edit");

/** Replays eligibility.json overlaid with assistant-offline/eligibility.json by case name (#22457). */
function loadEligibilityFixture(): EligibilityFixtureDoc {
  const base = JSON.parse(readFileSync(resolve(FIXTURE_DIR, "eligibility.json"), "utf8")) as EligibilityFixtureDoc;
  const over = JSON.parse(readFileSync(resolve(FIXTURE_DIR, "assistant-offline/eligibility.json"), "utf8")) as EligibilityFixtureDoc;
  const byName = new Map(over.cases.map((c) => [c.name, c]));
  const cases = base.cases.map((c) => byName.get(c.name) ?? c);
  for (const c of over.cases) {
    if (!base.cases.some((b) => b.name === c.name)) cases.push(c);
  }
  return { version: base.version, cases };
}

describe("spec/fixtures/rewind-edit/eligibility.json (with assistant-offline/eligibility.json)", () => {
  const doc = loadEligibilityFixture();

  it("loads version 1 with all contract cases", () => {
    expect(doc.version).toBe(1);
    expect(doc.cases.length).toBeGreaterThanOrEqual(20);
  });

  for (const tc of doc.cases) {
    it(tc.name, () => {
      expect(evaluateRewindEdit(tc.input)).toEqual(tc.expected);
    });
  }
});

describe("spec/fixtures/rewind-edit/branch_view.json", () => {
  const doc = JSON.parse(readFileSync(resolve(FIXTURE_DIR, "branch_view.json"), "utf8")) as BranchViewFixtureDoc;

  it("loads version 1 with all contract cases", () => {
    expect(doc.version).toBe(1);
    expect(doc.cases.length).toBeGreaterThanOrEqual(8);
  });

  for (const tc of doc.cases) {
    it(tc.name, () => {
      const got = projectBranchView(tc.input);
      expect({
        viewing_history: got.viewing_history,
        composer_read_only: got.composer_read_only,
        banner: got.banner,
        visible_item_ids: got.visible_item_ids,
        visible_feed_ids: got.visible_feed_ids,
        switchers: got.switchers,
        tail_disclosure: got.tail_disclosure,
      }).toEqual(tc.expected);
    });
  }

  it("handles node fallback branch payloads with empty anchor_item_id, group-relative version_index, and #0/#1 item suffix mismatch", () => {
    const got = projectBranchView({
      active_items: [
        { id: "u1#1", seq: 1, role: "user", kind: "text", text: "First turn" },
        { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "First answer" },
        {
          id: "u2_new#1",
          seq: 5,
          role: "user",
          kind: "text",
          text: "Edited turn",
          branch_group: {
            group_id: "bg_mix",
            anchor_item_id: "a1#0",
            current_index: 3,
            total: 3,
            versions: [
              { branch_id: "br_hub", version_index: 1, kind: "edit", preview: "Original", item_count: 2, source: "hub" },
              { branch_id: "node:u2_old", version_index: 2, kind: "rewind", preview: "Original", item_count: 2, source: "node" },
              { version_index: 3, current: true, item_id: "u2_new#1", preview: "Edited turn" },
            ],
          },
        },
      ],
      active_feed: [],
      tail_branches: [],
      branch_payloads: {
        "node:u2_old": {
          branch_id: "node:u2_old",
          group_id: "bg_node_u2_old",
          anchor_item_id: "",
          replaced_item_id: "u2_old#0",
          version_index: 1,
          kind: "rewind",
          source: "node",
          read_only: true,
          items: [
            { id: "u2_old#1", seq: 3, role: "user", kind: "text", text: "Original" },
            { id: "a2_old#0", seq: 4, role: "assistant", kind: "text", text: "Original answer" },
          ],
          feed: [],
        },
      },
      selected_branch: { group_id: "bg_mix", branch_id: "node:u2_old" },
    });

    expect(got.viewing_history).toBe(true);
    expect(got.visible_item_ids).toEqual(["u1#1", "a1#0", "u2_old#1", "a2_old#0"]);
    expect(got.banner).toEqual({ version_index: 2, total: 3, return_version_index: 3 });
    expect(got.switchers).toEqual({
      "u2_old#1": { group_id: "bg_mix", current_index: 2, total: 3, can_prev: true, can_next: true },
    });
  });

  it("preserves overlaid branch_group in mergeItems when a subsequent raw WebSocket push omits it", () => {
    const group = {
      group_id: "bg_1",
      anchor_item_id: "a1#0",
      current_index: 2,
      total: 2,
      versions: [
        { branch_id: "br_1", version_index: 1, kind: "edit" as const, preview: "Old", item_count: 2, source: "hub" as const },
        { version_index: 2, current: true, item_id: "u2#1", preview: "New" },
      ],
    };
    const have = [{ id: "u2#1", seq: 3, role: "user" as const, kind: "text" as const, text: "New", branch_group: group }];
    const wsReplay = [{ id: "u2#1", seq: 3, role: "user" as const, kind: "text" as const, text: "New" }];
    const merged = mergeItems(have, wsReplay);
    expect(merged[0]?.branch_group).toEqual(group);

    const updatedGroup = { ...group, current_index: 3, total: 3 };
    const serverPage = [{ id: "u2#1", seq: 3, role: "user" as const, kind: "text" as const, text: "New", branch_group: updatedGroup }];
    expect(mergeItems(merged, serverPage)[0]?.branch_group).toEqual(updatedGroup);
  });
});
