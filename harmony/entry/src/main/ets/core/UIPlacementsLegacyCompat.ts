import type { UIPlacementLayout, UIPlacementOwnerRef, UIPlacementRecommendation } from '../models/UIPlacementsWire';

export const UI_PLACEMENTS_FEATURE: string = 'ui_placements_v1';
const ENTRY_PRESENTATION_FEATURE: string = 'ui_placements_entry_presentation_v1';

export interface UIPlacementRead {
  layout: UIPlacementLayout;
  recommendation: UIPlacementRecommendation;
  entryPresentation?: boolean;
}

export interface UIPlacementAccess {
  owner: UIPlacementOwnerRef;
  available: boolean;
  view?: string;
}

export function placementOwner(raw: Object | undefined): UIPlacementOwnerRef | undefined {
  const owner = raw as UIPlacementOwnerRef | undefined;
  return (owner?.kind === 'hub_public' || owner?.kind === 'assistant_private') &&
    typeof owner.hub_scope === 'string' && !!owner.hub_scope &&
    typeof owner.manager_id === 'string' && !!owner.manager_id ? owner : undefined;
}

export function samePlacementOwner(left: UIPlacementOwnerRef, right: UIPlacementOwnerRef): boolean {
  return left.kind === right.kind && left.hub_scope === right.hub_scope && left.manager_id === right.manager_id;
}

// An older Hub has no owner identity. A current Hub names its owner even when reads are offline.
export function publicPlacementAccess(hello: Record<string, Object>, hubScope: string): UIPlacementAccess | undefined {
  const owner = placementOwner(hello['ui_placements_owner']);
  if (owner?.kind !== 'hub_public' || owner.hub_scope !== hubScope || hello['hub_id'] !== hubScope) return undefined;
  const features = hello['features'];
  if (!Array.isArray(features) || !features.includes(UI_PLACEMENTS_FEATURE)) return { owner, available: false };
  return { owner, available: true, view: features.includes(ENTRY_PRESENTATION_FEATURE) ? ENTRY_PRESENTATION_FEATURE : '' };
}

export function decodePlacementLayout(raw: Record<string, Object> | undefined, expected: UIPlacementOwnerRef): UIPlacementLayout | undefined {
  const layout = raw?.['layout'] as UIPlacementLayout | undefined;
  const owner = placementOwner(layout?.owner);
  if (!layout || !owner || !samePlacementOwner(owner, expected) ||
    typeof layout.revision !== 'string' || !layout.revision || !Array.isArray(layout.baseline) ||
    !Array.isArray(layout.overrides)) return undefined;
  return layout;
}

export function decodePlacementRead(raw: Record<string, Object> | undefined, expected: UIPlacementOwnerRef): UIPlacementRead | undefined {
  const layout = decodePlacementLayout(raw, expected);
  const recommendation = raw?.['recommendation'] as UIPlacementRecommendation | undefined;
  if (!layout || !recommendation || !Array.isArray(recommendation.baseline)) return undefined;
  return { layout, recommendation };
}
