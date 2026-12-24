// In the compact Separate layout each primary place owns a stack. A pushed destination has one
// Back button, including a session opened directly from a repository row.
const PLACE_ROOTS: string[] = ['', '', 'resources', 'settings_root', '', 'resources', 'resources', 'resources',
  'resources_hub', 'settings', 'recordings', 'applications', 'overview', 'resources_hub'];

export function phonePlaceAtRoot(section: number, routes: string[], assistantConversation: boolean): boolean {
  if (!routes.length) return true;
  if (routes.length !== 1) return false;
  if (section === 0) return assistantConversation && routes[0] === 'conversation';
  if (section === 8 && routes[0] === 'settings') return true;
  return !!PLACE_ROOTS[section] && routes[0] === PLACE_ROOTS[section];
}

export interface PhonePanIntentOptions {
  readonly navigationMode?: string;
  readonly moreShown?: boolean;
  readonly hasMoreSlot?: boolean;
  readonly isAssistantSlot?: boolean;
  readonly moreEnabled?: boolean;
}

// Keep drags starting in the composer, vertical lists and nested scrollers with their owners.
// The exposed side of a closed peer also works when the header's buttons are off screen.
export function phonePanIntent(section: number, atRoot: boolean, drawerOpen: boolean, x: number,
  y: number, width: number, height: number, dx: number, dy: number, options?: PhonePanIntentOptions): string {
  if (width <= 0 || height <= 0 || x < 0 || x > width || Math.abs(dx) < 12 || Math.abs(dx) <= Math.abs(dy)) return '';
  if (drawerOpen) return dx < 0 ? 'close' : '';
  const hasMoreSlot = Boolean(options?.hasMoreSlot || options?.navigationMode === 'tabs');
  if (options?.moreShown && (hasMoreSlot || options?.moreEnabled)) {
    if (!atRoot || y > height - 88) return '';
    return dx > 0 ? 'leave_more' : '';
  }
  if (!atRoot || y > height - 88) return '';
  if (hasMoreSlot) {
    // Strip order in tabs layout: Assistant <-> Agents <-> More (#26012).
    if (section === 0 && dx < 0) return 'agents';
    if (section === 0 && dx > 0) return '';
    if ((section === 1 || section === 4) && dx > 0) return 'persona';
    if ((section === 1 || section === 4) && dx < 0) return 'more';
    return '';
  }
  if (dx > 0 && x < 28) return 'open';
  if (options?.moreEnabled && options?.navigationMode === 'merged') {
    if ((section === 0 || section === -1) && dx < 0) return 'more';
    return dx > 0 ? 'open' : '';
  }
  if (section === 0 && dx < 0) return 'agents';
  if ((section === 1 || section === 4) && dx > 0) return 'persona';
  if (options?.moreEnabled && (section === 1 || section === 4) && dx < 0) return 'more';
  return dx > 0 ? 'open' : '';
}

export function finishesPhonePan(dx: number, vx: number, width: number): boolean {
  if (!dx || width <= 0) return false;
  const velocity = dx < 0 ? -vx : vx;
  if (Math.abs(velocity) > 300) return velocity > 0;
  return Math.abs(dx) + velocity * 0.2 > width / 2;
}

/**
 * Ensures a peer pan gesture only completes in the initiated peer direction (`'agents'` requires `dx < 0`,
 * `'persona'` requires `dx > 0`), preventing dragging back past `dx = 0` with opposite velocity from
 * falsely switching back to the starting tab (Wave 42C pan review note).
 */
export function completesPhonePeerPan(kind: string, dx: number, vx: number, width: number): boolean {
  if (kind === 'agents') return dx < 0 && finishesPhonePan(dx, vx, width);
  if (kind === 'persona') return dx > 0 && finishesPhonePan(dx, vx, width);
  return false;
}
