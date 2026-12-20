import { describe, expect, it } from "vitest";
import {
  buildGroupedAdoptEdit,
  buildUndoGroupedAdoptionEdit,
  canReplayPlacementEdits,
  copyUIPlacementRegion,
  planRegionGroupedAdopt,
  scopePlacementEdit,
} from "./ui-placements-edits";
import { projectUIPlacements } from "./ui-placements-projection";
import {
  uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision, uIPlacementScope, uIPlacementVariantID,
  type UIPlacementBucket, type UIPlacementEntry, type UIPlacementLayout,
} from "./ui-placements-wire";

const region_id = uIPlacementRegionID("core/composer.actions");
const meter = uIPlacementID("core/composer.context-meter");
const model = uIPlacementID("core/composer.model");
const attach = uIPlacementID("core/composer.open-attachments");
const from = uIPlacementScope("web:regular");
const ios = uIPlacementScope("ios:compact");
const entryIDs = [meter, model, attach];

function state() {
  const entries: UIPlacementEntry[] = entryIDs.map((id) => ({
    id, visibility: "pinned", binding: { hosts: id === meter ? ["web"] : ["web", "ios"] },
  }));
  const bucket: UIPlacementBucket = { region_id, scope: uIPlacementScope("global"), entries };
  const layout: UIPlacementLayout = {
    owner: { kind: "hub_public", hub_scope: "example-hub", manager_id: uIPlacementManagerID("shared-owner") },
    revision: uIPlacementRevision("first"), baseline: [bucket],
    overrides: [{ region_id, scope: from, order: [attach, meter, model],
      entries: [{ id: meter, visibility: "hidden" }, { id: model, visibility: "more" }] }],
  };
  return { layout, recommendation: { digest: "current", baseline: [bucket] } };
}

describe("region indentation", () => {
  it("overlays each field independently and keeps explicit zeroes", () => {
    const { layout, recommendation } = state();
    layout.baseline[0].indent = { heading_units: 3, row_units: 6, anchor: "disclosure" };
    layout.overrides[0].indent = { row_units: 0 };
    layout.overrides.push({ scope: uIPlacementScope("regular"), region_id, indent: { anchor: "dot" } });
    expect(projectUIPlacements(layout, recommendation, from)[0].indent)
      .toEqual({ heading_units: 3, row_units: 0, anchor: "dot" });
    expect(projectUIPlacements(layout, recommendation, ios)[0].indent).toEqual(layout.baseline[0].indent);
  });

  it("scopes both edits and stops a replay when an inherited field changed", () => {
    const edits = [
      scopePlacementEdit({ op: "set_indent", target: { region_id }, indent: { heading_units: 0 } }, from),
      scopePlacementEdit({ op: "clear_override", target: { region_id }, leaf: "indent" }, from),
    ];
    const snapshot = state();
    const recommendation = { ...snapshot.recommendation, indent_choices: [{
      scope: from, region_id, min_heading_units: 0, max_heading_units: 4, default_heading_units: 3,
      min_row_units: 0, max_row_units: 8, default_row_units: 6, anchors: ["dot" as const], default_anchor: "dot" as const,
    }] };
    const original = { ...snapshot, recommendation };
    const changed = { ...state(), recommendation };
    changed.layout.baseline[0].indent = { anchor: "dot" };
    for (const edit of edits) {
      expect(edit).toMatchObject({ target: { region_id, scope: from } });
      expect(canReplayPlacementEdits(original, original, [edit])).toBe(true);
      expect(canReplayPlacementEdits(original, changed, [edit])).toBe(false);
      expect(canReplayPlacementEdits(original, state(), [edit])).toBe(false);
    }
  });
});

describe("copying effective host bindings", () => {
  it("uses negotiated order for copy and refuses to replay across a changed interleaving", () => {
    const source = state();
    const to = uIPlacementScope("web:compact");
    const baseline = source.layout.baseline[0];
    const entries = baseline.entries!.toReversed();
    const original = { ...source, effective: [{ ...baseline, scope: from }, { ...baseline, scope: to }] };
    const reordered = { ...source, effective: [{ ...baseline, scope: from, entries }, { ...baseline, scope: to }] };
    expect(copyUIPlacementRegion(original, { region_id, from, to, entryIDs }).operations).toEqual([]);
    expect(copyUIPlacementRegion(reordered, { region_id, from, to, entryIDs }).operations).toContainEqual(
      expect.objectContaining({ op: "move_before" }),
    );
    expect(canReplayPlacementEdits(original, reordered, [
      { op: "move_before", target: { region_id, scope: from, id: model }, before_id: meter },
    ])).toBe(false);
  });

  it("excludes Web-only entries from visibility, moves and anchors on iOS", () => {
    expect(copyUIPlacementRegion(state(), { region_id, from, to: ios, entryIDs }).operations).toEqual([
      { op: "set_visibility", target: { region_id, id: model }, visibility: "more" },
      { op: "move_before", target: { region_id, id: attach }, before_id: model },
    ]);
  });

  it.each(["layout", "recommendation"] as const)("honors the exact %s binding for each size", (side) => {
    const snapshot = state();
    snapshot[side].baseline.push({ region_id, scope: ios, entries: [{ id: model, binding: { hosts: ["web"] } }] });
    expect(copyUIPlacementRegion(snapshot, { region_id, from, to: ios, entryIDs }).operations).toEqual([]);
    expect(copyUIPlacementRegion(snapshot, { region_id, from, to: uIPlacementScope("ios:regular"), entryIDs })
      .operations).toHaveLength(2);
  });

  it.each(["global", "regular", "compact"])("copies applicable entries into the shared %s layer", (scope) => {
    const snapshot = state();
    const to = uIPlacementScope(scope);
    const copy = () => copyUIPlacementRegion(snapshot, { region_id, from, to, entryIDs: [meter] }).operations;
    expect(copy()).toEqual([{ op: "set_visibility", target: { region_id, id: meter }, visibility: "hidden" }]);
    snapshot.recommendation.baseline = [{ ...snapshot.recommendation.baseline[0], entries: [
      { id: meter, binding: { hosts: ["ios"] } },
    ] }];
    expect(copy()).toEqual([]);
  });

  it("does not replay a move whose anchor exists but cannot run on the target host", () => {
    const snapshot = state();
    expect(canReplayPlacementEdits(snapshot, snapshot, [
      { op: "move_before", target: { region_id, scope: ios, id: model }, before_id: meter },
    ])).toBe(false);
  });

  it("never replays the protected undo of a grouped adoption, which is bound to the adoption's revision", () => {
    const snapshot = state();
    expect(canReplayPlacementEdits(snapshot, snapshot, [
      { op: "undo_grouped_adoption", revision: snapshot.layout.revision },
    ])).toBe(false);
    expect(scopePlacementEdit({ op: "undo_grouped_adoption", revision: snapshot.layout.revision }, from)).toEqual({
      op: "undo_grouped_adoption",
      revision: snapshot.layout.revision,
    });
  });
});

describe("single-region grouped recommendation adoption planner (#35732)", () => {
  const headerRegion = uIPlacementRegionID("core/conversation.header");
  const tasks = uIPlacementID("core/conversation.tasks");
  const share = uIPlacementID("core/conversation.share");
  const find = uIPlacementID("core/conversation.find");
  const androidCompact = uIPlacementScope("android:compact");

  function headerSnapshot() {
    const owner = { kind: "hub_public" as const, hub_scope: "example-hub", manager_id: uIPlacementManagerID("shared-owner") };
    const layout: UIPlacementLayout = {
      owner,
      revision: uIPlacementRevision("rev-10"),
      baseline: [{
        region_id: headerRegion,
        scope: uIPlacementScope("global"),
        limit: 3,
        variant: uIPlacementVariantID("default"),
        entries: [
          { id: tasks, visibility: "more", binding: { hosts: ["web", "android"] } },
        ],
      }],
      overrides: [{
        region_id: headerRegion,
        scope: from,
        limit: 6,
        entries: [{ id: tasks, visibility: "hidden" }],
      }],
    };
    const recommendation = {
      digest: "digest-2026",
      baseline: [{
        region_id: headerRegion,
        scope: uIPlacementScope("global"),
        limit: 4,
        variant: uIPlacementVariantID("compact"),
        entries: [
          { id: tasks, visibility: "pinned" as const, binding: { hosts: ["web", "android"] } },
          { id: share, visibility: "more" as const, binding: { hosts: ["web", "android"] } },
          { id: find, visibility: "more" as const, binding: { hosts: ["android"] } },
        ],
      }],
    };
    return { layout, recommendation };
  }

  it("default-selects non-overriding changes and leaves explicit user overrides unchecked", () => {
    const snap = headerSnapshot();
    const plan = planRegionGroupedAdopt(snap, headerRegion, from);

    expect(plan.revision).toBe("rev-10");
    expect(plan.recommendationDigest).toBe("digest-2026");

    // On web:regular:
    // - share is unadopted (safe, defaultSelected=true)
    // - find is android-only so excluded on web:regular
    // - tasks visibility is overridden to hidden at web:regular (overwritesUserOverride=true, defaultSelected=false)
    // - limit is overridden to 6 at web:regular (overwritesUserOverride=true, defaultSelected=false)
    // - variant changed in baseline from default -> compact without override (safe, defaultSelected=true)
    expect(plan.changes.map((c) => ({
      key: c.key,
      current: c.currentValue,
      recommended: c.recommendedValue,
      override: c.overwritesUserOverride,
      checked: c.defaultSelected,
    }))).toEqual([
      { key: `${headerRegion}:${tasks}:visibility`, current: "hidden", recommended: "pinned", override: true, checked: false },
      { key: `${headerRegion}:${share}:binding`, current: undefined, recommended: "more", override: false, checked: true },
      { key: `${headerRegion}::limit`, current: "6", recommended: "4", override: true, checked: false },
      { key: `${headerRegion}::variant`, current: "default", recommended: "compact", override: false, checked: true },
    ]);
    expect(plan.safeCount).toBe(2);
    expect(plan.overrideCount).toBe(2);

    // Confirming only default-selected changes omits both user-overridden leaves
    const defaultSelected = new Set(plan.changes.filter((c) => c.defaultSelected).map((c) => c.key));
    expect(buildGroupedAdoptEdit(plan, defaultSelected)).toEqual({
      op: "adopt_recommendation",
      revision: "rev-10",
      recommendation_digest: "digest-2026",
      confirmed: [
        { target: { region_id: headerRegion, id: share }, leaf: "binding" },
        { target: { region_id: headerRegion }, leaf: "variant" },
      ],
    });
    expect(buildGroupedAdoptEdit(plan, new Set())).toBeUndefined();
  });

  it("includes Android-hosted entries when planning for android:compact and skips ancestor-masked overrides", () => {
    const snap = headerSnapshot();
    const androidPlan = planRegionGroupedAdopt(snap, headerRegion, androidCompact);
    expect(androidPlan.changes.map((c) => c.key)).toEqual([
      `${headerRegion}:${tasks}:visibility`,
      `${headerRegion}:${share}:binding`,
      `${headerRegion}:${find}:binding`,
      `${headerRegion}::limit`,
      `${headerRegion}::variant`,
    ]);
    expect(androidPlan.safeCount).toBe(5);
    expect(androidPlan.overrideCount).toBe(0);

    // An override at global masks adopting visibility at web:regular, so it is omitted from web:regular's plan
    snap.layout.overrides = [{
      region_id: headerRegion,
      scope: uIPlacementScope("global"),
      entries: [{ id: tasks, visibility: "hidden" }],
    }];
    const webPlan = planRegionGroupedAdopt(snap, headerRegion, from);
    expect(webPlan.changes.some((c) => c.entryId === tasks && c.leaf === "visibility")).toBe(false);
  });

  it("returns an empty plan when effective layout already matches recommendation", () => {
    const snap = state();
    snap.layout.overrides = [];
    const plan = planRegionGroupedAdopt(snap, region_id, from);
    expect(plan.changes).toEqual([]);
    expect(plan.safeCount).toBe(0);
    expect(plan.overrideCount).toBe(0);
  });

  it("emits buildUndoGroupedAdoptionEdit only when protected_undo matches the current revision", () => {
    const base = state();
    expect(buildUndoGroupedAdoptionEdit(base)).toBeUndefined();
    expect(buildUndoGroupedAdoptionEdit({
      ...base,
      protected_undo: { revision: uIPlacementRevision("stale"), scopes: [from] },
    })).toBeUndefined();
    expect(buildUndoGroupedAdoptionEdit({
      ...base,
      protected_undo: { revision: base.layout.revision, scopes: [from] },
    })).toEqual({
      op: "undo_grouped_adoption",
      revision: base.layout.revision,
    });
  });
});
