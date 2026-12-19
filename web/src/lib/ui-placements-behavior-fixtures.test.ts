import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { resolveComposerLayout, type ComposerEntry } from "../views/chat/composer-layout/resolve";
import {
  CONVERSATION_HEADER_REGION, isHeaderPlacementID, projectConversationHeaderPlacements, resolveConversationHeaderPlacements,
} from "../views/chat/conversation-header-placements";
import { MESSAGE_FOOTER_REGION, resolveMessageFooterPlacements } from "../views/chat/message-footer-placements";
import {
  NAV_FULLSCREEN, NAV_SIDEBAR_SPACES, NAV_SIDEBAR_USAGE, NAV_THEME, projectSidebarFooter, projectSidebarHeader,
  SIDEBAR_FOOTER_REGION, SIDEBAR_HEADER_REGION,
} from "../views/sidebar-placements";
import { arrangeSections, readPrefs, readSidebarOmitted, type SidebarPrefs } from "./sidebar-pages";
import type { PublicPlacements } from "./ui-placements-client";
import { effectiveUIPlacements } from "./ui-placements-effective";
import { projectUIPlacements, type UIPlacementFormFactor } from "./ui-placements-projection";
import {
  uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision, uIPlacementScope,
  type UIPlacementBucket, type UIPlacementEntry, type UIPlacementEntryChoices, type UIPlacementEntryVariantID, type UIPlacementID,
  type UIPlacementScope, type UIPlacementSlotID, type UIPlacementVisibility,
} from "./ui-placements-wire";

const fixture: {
  web: {
    scopes: UIPlacementScope[];
    slots: UIPlacementSlotID[];
    choices: { id: UIPlacementID; variants: UIPlacementEntryVariantID[] }[];
    entry_choices: Required<Pick<UIPlacementEntryChoices, "region_id" | "id" | "variants" | "visibilities">>[];
    overflow: string[];
    hidden: string[];
  };
  model: UIPlacementEntry;
  mobile: { scopes: UIPlacementScope[]; variants: UIPlacementEntryVariantID[] };
  unsupported: UIPlacementScope[];
  edit: UIPlacementEntry;
  cases: {
    name: string; baseline: UIPlacementBucket[]; before: UIPlacementID[]; after: UIPlacementID[];
    inComposer: string[]; bottomBar: string[];
  }[];
  mixed: { entry: UIPlacementEntry; after: UIPlacementID[]; steps: { visibility: UIPlacementVisibility; legacy: UIPlacementVisibility }[] };
  header_upgrade: {
    previous: UIPlacementBucket; override: UIPlacementBucket; addition: UIPlacementBucket;
    expected: { pinned: string[]; old_hub_pinned: string[]; more: string[]; hidden: string[] };
  };
  sidebar: { expected: { pages: SidebarPrefs; sidebar_omitted: string[] }; protected: string; shown: string[]; more: string[] };
} = JSON.parse(readFileSync(new URL("../../../spec/fixtures/ui-placements/behavior.json", import.meta.url), "utf8"));

const globalScope = uIPlacementScope("global");
const actions = uIPlacementRegionID("core/composer.actions");
const status = uIPlacementRegionID("core/composer.status-bar");
const webEntry = (id: UIPlacementID): UIPlacementEntry => ({ id, binding: { hosts: ["web"] }, visibility: "pinned" });
const webCatalog = fixture.web.choices.map(({ id }) => webEntry(id));
const ids = (entries: readonly ComposerEntry[]) => entries.map(({ id }) => id);

function snapshot(baseline: UIPlacementBucket[], overrides: UIPlacementBucket[] = []): PublicPlacements {
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "example-hub", manager_id: uIPlacementManagerID("carrier") },
      revision: uIPlacementRevision("first"), baseline, overrides,
    },
    recommendation: { digest: "catalog", baseline: [{ scope: globalScope, region_id: actions, entries: webCatalog }] },
  };
}

function negotiated(source: PublicPlacements, scope: UIPlacementScope, expected: UIPlacementEntry[], region_id = actions) {
  const effective = expected.length ? [{ scope, region_id, entries: expected }] : [];
  expect(projectUIPlacements(source.layout, source.recommendation, scope)).toEqual(effective);
  const inherited = projectUIPlacements(source.layout, source.recommendation, globalScope);
  const saved = { ...source, effective: [...inherited, ...effective] };
  expect(effectiveUIPlacements(saved, scope)).toEqual(effective);
  return saved;
}

describe.each(fixture.web.scopes)("%s Web entry presentation", (scope) => {
  const factor = scope.split(":")[1] as UIPlacementFormFactor;

  it.each(fixture.web.entry_choices)("projects every advertised presentation and the cleared default for $id", (choice) => {
    const { id, region_id, variants, visibilities } = choice;
    const baseline = [{ scope: globalScope, region_id, entries: [webEntry(id)] }];
    for (const visibility of visibilities) {
      for (const variant of [...variants, undefined]) {
        const edit = variant === undefined ? { id, visibility } : { id, visibility, variant };
        const source = snapshot(baseline, [{ scope, region_id, entries: [edit] }]);
        source.recommendation.baseline = [...baseline, { scope, region_id, entries: [{ id, variant: variants[0] }] }];
        source.recommendation.entry_choices = [{ ...choice, scope }];
        const saved = negotiated(source, scope, [{ ...webEntry(id), ...edit }], region_id);
        const expected = variant ?? variants[0];
        if (region_id === MESSAGE_FOOTER_REGION) {
          const footer = resolveMessageFooterPlacements(saved, factor);
          expect(footer.turnUsageVariant).toBe(expected);
          expect(footer.pinned.some((key) => key === id)).toBe(visibility === "pinned");
          expect(footer.more.some((key) => key === id)).toBe(visibility === "more");
        } else if (region_id === CONVERSATION_HEADER_REGION && isHeaderPlacementID(id)) {
          const projected = projectConversationHeaderPlacements(saved.layout, saved.recommendation, saved.effective);
          const header = resolveConversationHeaderPlacements(factor === "compact" ? 480 : 960,
            [{ id, label: id, onSelect: () => {} }], projected);
          expect(header.toolbar.map((action) => action.variant ?? "icon")).toEqual(visibility === "pinned" ? [expected] : []);
          expect(header.overflowIds.has(id)).toBe(visibility === "more");
          expect(header.hiddenIds.has(id)).toBe(visibility === "hidden");
        } else if (region_id === SIDEBAR_HEADER_REGION) {
          const header = projectSidebarHeader(saved, factor);
          expect(header.variants).toMatchObject({ [id]: expected });
          const inBar = visibility === "pinned" && (id !== NAV_THEME || expected === "icon-label");
          expect(header.barOrder).toEqual(inBar ? [id] : []);
          expect(header.showThemeInMenu).toBe(id === NAV_THEME && visibility !== "hidden");
          expect(header.showFullscreenInMenu).toBe(id === NAV_FULLSCREEN && visibility !== "hidden");
        } else if (region_id === SIDEBAR_FOOTER_REGION && id === NAV_SIDEBAR_SPACES) {
          expect(projectSidebarFooter(saved, factor)).toMatchObject({ spacesVariant: expected, showSpaces: visibility === "pinned" });
        } else if (region_id === SIDEBAR_FOOTER_REGION && id === NAV_SIDEBAR_USAGE) {
          expect(projectSidebarFooter(saved, factor)).toMatchObject({ usageVariant: expected, showUsage: visibility === "pinned" });
        } else {
          throw new Error(`No Web projection for ${region_id}: ${id}`);
        }
      }
    }
  });
});

it.each(["accepted", "unadopted", "old Hub"])("keeps optional header additions hidden and preserves pin order: %s", (mode) => {
  const { previous, override, addition, expected } = fixture.header_upgrade;
  const catalog = [previous, addition];
  const { layout } = snapshot(mode === "accepted" ? catalog : [previous], [override]);
  const projected = mode === "old Hub" ? undefined : projectConversationHeaderPlacements(layout, { digest: "upgrade", baseline: catalog });
  if (projected) {
    const hidden = projected.regular.entries.filter((entry) => entry.visibility === "hidden");
    expect(hidden.map(({ id }) => id)).toEqual(mode === "accepted" ? expected.hidden : []);
    expect(projected.compact.entries.some(({ id }) => expected.hidden.includes(id))).toBe(false);
  }
  const offered = catalog.flatMap((bucket) => bucket.entries!).map(({ id }) => {
    if (!isHeaderPlacementID(id)) throw new Error(`Unregistered header entry: ${id}`);
    return { id, label: id, onSelect: () => {} };
  });
  const header = resolveConversationHeaderPlacements(960, offered, projected);
  expect(header.toolbar.map(({ key }) => key)).toEqual(mode === "old Hub" ? expected.old_hub_pinned : expected.pinned);
  expect(header.overflow.map(({ key }) => key)).toEqual(expected.more);
  expect([...header.hiddenIds]).toEqual(expected.hidden);
});

describe.each(fixture.web.scopes)("%s Composer behavior", (scope) => {
  const factor = scope.split(":")[1] as UIPlacementFormFactor;

  it.each(fixture.cases)("preserves $name history and only adopts the meter if missing", (sample) => {
    const legacy = snapshot(sample.baseline);
    legacy.recommendation.baseline = sample.baseline;
    expect(effectiveUIPlacements(legacy, scope).flatMap((bucket) => bucket.entries ?? [])).toEqual(sample.before.map(webEntry));
    const entries = sample.baseline.flatMap((bucket) => bucket.entries ?? []);
    const baseline = entries.length ? [{ scope: globalScope, region_id: actions, entries, order: sample.before }] : [];
    const before = negotiated(snapshot(baseline), scope, sample.before.map(webEntry));
    const accepted: UIPlacementBucket[] = [...baseline];
    if (!sample.before.includes(fixture.edit.id)) {
      accepted.push({ scope, region_id: actions, entries: [webEntry(fixture.edit.id)] });
    }
    const edited = snapshot(accepted, [{ scope, region_id: actions, entries: [fixture.edit] }]);
    const after = negotiated(edited, scope, sample.after.map((id) =>
      id === fixture.edit.id ? { ...webEntry(id), ...fixture.edit } : webEntry(id)));
    for (const scene of ["agent", "assistant"] as const) {
      const original = resolveComposerLayout(legacy, factor, scene);
      expect(resolveComposerLayout(before, factor, scene)).toEqual(original);
      const saved = resolveComposerLayout(after, factor, scene);
      // The dock inventory includes the hidden tail. It must not shift any visible controls.
      expect(ids(saved.inComposer)).toEqual(sample.inComposer.filter((id) => !fixture.web.hidden.includes(id)));
      expect(ids(saved.bottomBar)).toEqual(scene === "agent" ? sample.bottomBar : ["core/composer.status-source", fixture.edit.id]);
      expect(ids(saved.overflow)).toEqual(fixture.web.overflow);
      expect(ids(saved.hidden)).toEqual(fixture.web.hidden);
      expect(ids(original.hidden)).toEqual(fixture.web.hidden);
      expect(saved.variants).toEqual({ [fixture.edit.id]: fixture.edit.variant });
      expect(ids(saved.bottomBar)).toEqual(ids(original.bottomBar));
      expect(saved.inComposer).toEqual(original.inComposer);
    }
  });

  it.each(fixture.web.slots)("retains %s through overflow, hiding and restoration", (slot) => {
    const both = fixture.cases.find(({ name }) => name === "both")!;
    const baseline = [{ scope: globalScope, region_id: actions, entries: both.baseline.flatMap((bucket) => bucket.entries ?? []), order: both.before }];
    const statusOrder = fixture.mixed.after.filter((id) => id.startsWith("core/composer.status-"));
    for (const { visibility } of fixture.mixed.steps) {
      const entries = fixture.web.choices.map(({ id, variants }) => ({ id, slot, visibility, variant: variants.at(-1) }));
      const source = snapshot(baseline, [{ scope, region_id: actions, entries, order: statusOrder }]);
      const ordered = fixture.mixed.after.map((key) => entries.find(({ id }) => id === key)!);
      const saved = negotiated(source, scope, ordered.map((item) => ({ ...webEntry(item.id), ...item })));
      const plan = resolveComposerLayout(saved, factor);
      const groups = { "in-composer": plan.inComposer, "bottom-bar": plan.bottomBar, more: plan.overflow, hidden: plan.hidden };
      for (const [group, items] of Object.entries(groups)) {
        const managed = items.filter((item) => entries.some(({ id }) => id === item.id));
        expect(managed).toEqual(group === (visibility === "pinned" ? slot : visibility) ? ordered : []);
      }
    }
  });

  it("uses the V1 status fallback only without negotiation", () => {
    const { entry, steps } = fixture.mixed;
    for (const { visibility, legacy } of steps) {
      const old = snapshot([{ scope: globalScope, region_id: status, entries: [{ ...webEntry(entry.id), visibility }] }]);
      old.recommendation.baseline = old.layout.baseline;
      const original = resolveComposerLayout(old, factor);
      const current = { ...entry, visibility };
      const source = snapshot([{ scope: globalScope, region_id: actions, entries: [webEntry(entry.id)] }],
        [{ scope, region_id: actions, entries: [current] }]);
      const saved = negotiated(source, scope, [{ ...webEntry(entry.id), ...current }]);
      const plan = resolveComposerLayout(saved, factor);
      expect(original.visibility["core/composer.status-source"]).toBe(legacy);
      expect([...plan.inComposer, ...plan.overflow, ...plan.hidden]).toContainEqual(current);
    }
  });
});

it.each(fixture.mobile.scopes)("projects model variants only in the edited scope: %s", (scope) => {
  const { model } = fixture;
  const baseline = [{ scope: globalScope, region_id: actions, entries: [model] }];
  for (const variant of fixture.mobile.variants) {
    const source = snapshot(baseline, [{ scope, region_id: actions, entries: [{ id: model.id, variant, visibility: "more" }] }]);
    source.recommendation.baseline = baseline;
    for (const target of [...fixture.mobile.scopes, ...fixture.unsupported]) {
      const projected = projectUIPlacements(source.layout, source.recommendation, target);
      expect(effectiveUIPlacements({ ...source, effective: [] }, target)).toEqual(projected);
      const hosted = projected.flatMap((bucket) => bucket.entries ?? []).filter((entry) => entry.binding?.hosts.includes(target.split(":")[0]));
      const expected = target === scope ? { ...model, variant, visibility: "more" } : model;
      expect(hosted).toEqual(fixture.unsupported.includes(target) ? [] : [expected]);
    }
  }
});

it("keeps omitted pages out of both lists without losing More or Settings after a V1 reorder", () => {
  const { expected, protected: settings, shown, more } = fixture.sidebar;
  const prefs = readPrefs(expected.pages);
  const omitted = readSidebarOmitted([...expected.sidebar_omitted, settings]);
  expect([...omitted]).toEqual(expected.sidebar_omitted);
  const pages = prefs.order.map((k) => ({ k }));
  const plan = arrangeSections(pages, prefs, omitted);
  expect(plan.sections.flatMap((section) => section.pages.map((page) => page.k))).toEqual(shown);
  expect(plan.more.map((page) => page.k)).toEqual(more);
  expect(arrangeSections(pages, prefs).keys).toEqual(expected.pages.order);
});
