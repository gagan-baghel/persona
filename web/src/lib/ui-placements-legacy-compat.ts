import { UI_PLACEMENTS_FEATURE } from "./early-contract";
import type { UIPlacementFormFactor } from "./ui-placements-projection";
import type { UIPlacementOwnerRef, UIPlacementVisibility } from "./ui-placements-wire";

export function publicPlacementOwner(value: unknown): UIPlacementOwnerRef | undefined {
  const owner = value as UIPlacementOwnerRef | undefined;
  if (owner?.kind === "hub_public" &&
    typeof owner.hub_scope === "string" && owner.hub_scope &&
    typeof owner.manager_id === "string" && owner.manager_id) return owner;
}

export function privatePlacementOwner(value: unknown): UIPlacementOwnerRef | undefined {
  const owner = value as UIPlacementOwnerRef | undefined;
  if (owner?.kind === "assistant_private" &&
    typeof owner.hub_scope === "string" && owner.hub_scope &&
    typeof owner.manager_id === "string" && owner.manager_id) return owner;
}

const ENTRY_PRESENTATION = "ui_placements_entry_presentation_v1";

export function publicPlacementSource(hello: Record<string, unknown>) {
  const features = Array.isArray(hello.features) ? hello.features : [];
  const readable = features.includes(UI_PLACEMENTS_FEATURE);
  return {
    owner: publicPlacementOwner(hello.ui_placements_owner),
    // A current Hub still names the owner while its Manager is disconnected or rolled back.
    readable,
    view: readable && features.includes(ENTRY_PRESENTATION) ? `?view=${ENTRY_PRESENTATION}` : "",
  };
}

/** The conversation header's shipped Web layout is available before any Hub data. */
export function bundledConversationTasks(formFactor: UIPlacementFormFactor): UIPlacementVisibility {
  return formFactor === "compact" ? "more" : "pinned";
}
