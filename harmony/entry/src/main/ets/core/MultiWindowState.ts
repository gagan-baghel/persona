/**
 * Pure-TS multi-window, API 26 floatView, and HarmonyOS 2in1 PC status bar state engine.
 *
 * Zero ArkUI/Kit dependencies and ArkTS-strict compliant so both `hvigorw` and host
 * `node --test` suites can verify state projections, scope isolation, disconnect cleanup,
 * geometry clamping, and lock-screen redaction deterministically.
 */

export type DetachedWindowKind = 'code' | 'terminal' | 'screen';

export type FloatViewRunState = 'idle' | 'running' | 'hidden' | 'unsupported';

export type DesktopQuickMenuActionId =
  | 'open_main_chat'
  | 'jump_needs_you'
  | 'toggle_quick_command'
  | 'detach_code_window';

export interface DetachedWindowDescriptor {
  readonly kind: DetachedWindowKind;
  readonly windowName: string;
  readonly hubId: string;
  readonly manager: string;
  readonly scope: string;
  readonly primaryScope?: string;
  readonly machineId: string;
  readonly sessionId: string;
  readonly title: string;
  readonly tab: number;
  readonly openedAtMs: number;
}

export interface DesktopStatusBarInput {
  readonly hubId: string;
  readonly scope: string;
  readonly connected: boolean;
  readonly demo: boolean;
  readonly screenLocked: boolean;
  readonly lockDetails?: boolean;
  readonly needsYou: number;
  readonly working: number;
  readonly unread: number;
  readonly topPendingTitle?: string;
  readonly topPendingMachine?: string;
  readonly topPendingSession?: string;
}

export interface StatusBarStrings {
  readonly appTitle: string;
  readonly disconnectedLabel: string;
  readonly lockedSummary: string;
  readonly needsYouBadge: string;
  readonly workingBadge: string;
  readonly unreadBadge: string;
  readonly allCaughtUp: string;
  readonly menuOpenMainChat: string;
  readonly menuJumpNeedsYou: string;
  readonly menuToggleQuickCommand: string;
  readonly menuDetachCode: string;
  readonly menuDockCode: string;
}

export interface StatusBarPayloadProjection {
  readonly hubId: string;
  readonly scope: string;
  readonly connected: boolean;
  readonly needsYou: number;
  readonly working: number;
  readonly unread: number;
  readonly topPendingTitle: string;
  readonly topPendingMachine: string;
  readonly topPendingSession: string;
  readonly redacted: boolean;
  readonly hoverTips: string;
  readonly statusSummary: string;
}

export interface DesktopStatusBarMenuSpec {
  readonly menuCode: DesktopQuickMenuActionId;
  readonly title: string;
}

export interface MultiWindowSnapshot {
  readonly activeSubwindows: Record<string, DetachedWindowDescriptor>;
  readonly floatViewState: FloatViewRunState;
  readonly floatViewScope: string;
  readonly floatViewHubId: string;
  readonly statusBar: StatusBarPayloadProjection;
}

export interface DetachedSubwindowOpenInput {
  readonly hubId: string;
  readonly scope: string;
  readonly connected: boolean;
  readonly demo: boolean;
  readonly machineId: string;
  readonly sessionId: string;
  readonly windowWidthVp: number;
  readonly isPCOrTablet: boolean;
}

export interface SubwindowGeometryPx {
  readonly widthPx: number;
  readonly heightPx: number;
  readonly xPx: number;
  readonly yPx: number;
}

export interface FloatViewRatioLimit {
  readonly minRatio: number;
  readonly maxRatio: number;
}

export interface FloatViewSizeLimits {
  readonly minWidth: number;
  readonly minHeight: number;
  readonly maxWidth: number;
  readonly maxHeight: number;
  readonly ratioLimits?: readonly FloatViewRatioLimit[];
}

export const SUBWINDOW_KINDS: readonly DetachedWindowKind[] = ['code', 'terminal', 'screen'];

export const DESKTOP_STATUS_BAR_HOVER_MAX_CHARS: number = 128;

export const DESKTOP_QUICK_MENU_CODES: readonly DesktopQuickMenuActionId[] = [
  'open_main_chat',
  'jump_needs_you',
  'toggle_quick_command',
  'detach_code_window'
];

export function isDesktop2in1Device(deviceType: string | undefined | null): boolean {
  return (deviceType || '').trim().toLowerCase() === '2in1';
}

export function isTabletOr2in1Device(deviceType: string | undefined | null): boolean {
  const normalized = (deviceType || '').trim().toLowerCase();
  return normalized === '2in1' || normalized === 'tablet';
}

export function canShowPopOutControls(
  isWide: boolean,
  isPCOrTablet: boolean,
  windowWidthVp: number
): boolean {
  if (Number.isFinite(windowWidthVp) && windowWidthVp > 0 && windowWidthVp < 560) {
    return false;
  }
  return isWide || isPCOrTablet || (Number.isFinite(windowWidthVp) && windowWidthVp >= 600);
}

export function subwindowNameForKind(kind: DetachedWindowKind): string {
  if (kind === 'terminal') return 'persona_sub_terminal';
  if (kind === 'screen') return 'persona_sub_screen';
  return 'persona_sub_code';
}

export function isDetachedWindowKind(raw: string | undefined | null): raw is DetachedWindowKind {
  return raw === 'code' || raw === 'terminal' || raw === 'screen';
}

export function sanitizeHoverTips(text: string, fallback: string = 'Persona'): string {
  const cleanFallback = (fallback || 'Persona').trim().slice(0, DESKTOP_STATUS_BAR_HOVER_MAX_CHARS) || 'Persona';
  const collapsed = (text || '').replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ').trim();
  if (!collapsed) return cleanFallback;
  if (collapsed.length <= DESKTOP_STATUS_BAR_HOVER_MAX_CHARS) return collapsed;
  return collapsed.slice(0, DESKTOP_STATUS_BAR_HOVER_MAX_CHARS - 1).trimEnd() + '…';
}

export function defaultStatusBarProjection(): StatusBarPayloadProjection {
  return {
    hubId: '',
    scope: '',
    connected: false,
    needsYou: 0,
    working: 0,
    unread: 0,
    topPendingTitle: '',
    topPendingMachine: '',
    topPendingSession: '',
    redacted: false,
    hoverTips: 'Persona',
    statusSummary: ''
  };
}

export function createInitialMultiWindowSnapshot(): MultiWindowSnapshot {
  return {
    activeSubwindows: {},
    floatViewState: 'idle',
    floatViewScope: '',
    floatViewHubId: '',
    statusBar: defaultStatusBarProjection()
  };
}

function clampCount(value: number): number {
  if (!Number.isFinite(value) || value <= 0) return 0;
  return Math.floor(value);
}

function formatBadgeCount(template: string, count: number): string {
  return (template || '{count}').replace('{count}', String(count));
}

export function projectDesktopStatusBarPayload(
  input: DesktopStatusBarInput,
  strings: StatusBarStrings
): StatusBarPayloadProjection {
  const appTitle = (strings.appTitle || 'Persona').trim() || 'Persona';
  const hubId = (input.hubId || '').trim();
  const scope = (input.scope || '').trim();
  const hasOwner = !!hubId || input.demo;

  if (!hasOwner) {
    const hover = sanitizeHoverTips(appTitle + ' · ' + (strings.disconnectedLabel || 'Disconnected'), appTitle);
    return {
      hubId: '',
      scope: '',
      connected: false,
      needsYou: 0,
      working: 0,
      unread: 0,
      topPendingTitle: '',
      topPendingMachine: '',
      topPendingSession: '',
      redacted: false,
      hoverTips: hover,
      statusSummary: strings.disconnectedLabel || 'Disconnected'
    };
  }

  const connected = input.connected || input.demo;
  const needsYou = connected ? clampCount(input.needsYou) : 0;
  const working = connected ? clampCount(input.working) : 0;
  const unread = connected ? clampCount(input.unread) : 0;
  const redacted = input.screenLocked === true;

  if (redacted) {
    const lockedLabel = (strings.lockedSummary || 'Locked').trim();
    const hover = sanitizeHoverTips(appTitle + ' · ' + lockedLabel, appTitle);
    return {
      hubId: hubId,
      scope: scope,
      connected: connected,
      needsYou: needsYou,
      working: working,
      unread: unread,
      topPendingTitle: '',
      topPendingMachine: '',
      topPendingSession: '',
      redacted: true,
      hoverTips: hover,
      statusSummary: lockedLabel
    };
  }

  if (!connected) {
    const disc = (strings.disconnectedLabel || 'Disconnected').trim();
    const hover = sanitizeHoverTips(appTitle + ' · ' + disc, appTitle);
    return {
      hubId: hubId,
      scope: scope,
      connected: false,
      needsYou: 0,
      working: 0,
      unread: 0,
      topPendingTitle: '',
      topPendingMachine: '',
      topPendingSession: '',
      redacted: false,
      hoverTips: hover,
      statusSummary: disc
    };
  }

  const parts: string[] = [];
  if (needsYou > 0) parts.push(formatBadgeCount(strings.needsYouBadge, needsYou));
  if (working > 0) parts.push(formatBadgeCount(strings.workingBadge, working));
  if (unread > 0) parts.push(formatBadgeCount(strings.unreadBadge, unread));
  if (parts.length === 0) parts.push((strings.allCaughtUp || 'All caught up').trim());

  const showPendingDetails = input.lockDetails !== false;
  const rawPendingTitle = showPendingDetails ? (input.topPendingTitle || '').replace(/[\r\n\t]+/g, ' ').trim() : '';
  const pendingTitle = rawPendingTitle.slice(0, 64);
  const pendingMachine = showPendingDetails ? (input.topPendingMachine || '').trim() : '';
  const pendingSession = showPendingDetails ? (input.topPendingSession || '').trim() : '';

  const summary = parts.join(' · ');
  const fullHover = pendingTitle && needsYou > 0
    ? appTitle + ' · ' + summary + ' — ' + pendingTitle
    : appTitle + ' · ' + summary;

  return {
    hubId: hubId,
    scope: scope,
    connected: true,
    needsYou: needsYou,
    working: working,
    unread: unread,
    topPendingTitle: pendingTitle,
    topPendingMachine: pendingMachine,
    topPendingSession: pendingSession,
    redacted: false,
    hoverTips: sanitizeHoverTips(fullHover, appTitle),
    statusSummary: summary
  };
}

export function buildDesktopStatusBarMenuSpecs(
  projection: StatusBarPayloadProjection,
  codeDetached: boolean,
  strings: StatusBarStrings
): DesktopStatusBarMenuSpec[] {
  let jumpTitle = strings.menuJumpNeedsYou || 'Jump to Needs You';
  if (!projection.redacted && projection.connected && projection.needsYou > 0) {
    jumpTitle = jumpTitle + ' (' + String(projection.needsYou) + ')';
  }
  return [
    {
      menuCode: 'open_main_chat',
      title: strings.menuOpenMainChat || 'Open Main Chat'
    },
    {
      menuCode: 'jump_needs_you',
      title: jumpTitle
    },
    {
      menuCode: 'toggle_quick_command',
      title: strings.menuToggleQuickCommand || 'Toggle Quick Command'
    },
    {
      menuCode: 'detach_code_window',
      title: codeDetached
        ? (strings.menuDockCode || 'Dock Code Window')
        : (strings.menuDetachCode || 'Detach Code Window')
    }
  ];
}

export function canOpenDetachedSubwindow(
  kind: DetachedWindowKind,
  input: DetachedSubwindowOpenInput
): boolean {
  const hasOwner = !!(input.hubId || '').trim() || input.demo;
  if (!hasOwner) return false;
  if (!input.connected && !input.demo) return false;
  if (!(input.scope || '').trim()) return false;
  if (!(input.machineId || '').trim()) return false;
  if ((kind === 'code' || kind === 'terminal') && !(input.sessionId || '').trim()) {
    return false;
  }
  if (!input.isPCOrTablet && (!Number.isFinite(input.windowWidthVp) || input.windowWidthVp < 600)) {
    return false;
  }
  return true;
}

function cloneSubwindows(
  source: Record<string, DetachedWindowDescriptor>
): Record<string, DetachedWindowDescriptor> {
  const out: Record<string, DetachedWindowDescriptor> = {};
  for (const key of Object.keys(source)) {
    out[key] = source[key];
  }
  return out;
}

export function registerDetachedSubwindow(
  snapshot: MultiWindowSnapshot,
  descriptor: DetachedWindowDescriptor
): MultiWindowSnapshot {
  const nextMap = cloneSubwindows(snapshot.activeSubwindows);
  nextMap[descriptor.kind] = descriptor;
  return {
    activeSubwindows: nextMap,
    floatViewState: snapshot.floatViewState,
    floatViewScope: snapshot.floatViewScope,
    floatViewHubId: snapshot.floatViewHubId,
    statusBar: snapshot.statusBar
  };
}

export function unregisterDetachedSubwindow(
  snapshot: MultiWindowSnapshot,
  kind: DetachedWindowKind
): MultiWindowSnapshot {
  const nextMap = cloneSubwindows(snapshot.activeSubwindows);
  delete nextMap[kind];
  return {
    activeSubwindows: nextMap,
    floatViewState: snapshot.floatViewState,
    floatViewScope: snapshot.floatViewScope,
    floatViewHubId: snapshot.floatViewHubId,
    statusBar: snapshot.statusBar
  };
}

export function listActiveSubwindows(snapshot: MultiWindowSnapshot): DetachedWindowDescriptor[] {
  const out: DetachedWindowDescriptor[] = [];
  for (const kind of SUBWINDOW_KINDS) {
    const desc = snapshot.activeSubwindows[kind];
    if (desc) out.push(desc);
  }
  return out;
}

export function subwindowsToCloseOnScopeChange(
  snapshot: MultiWindowSnapshot,
  nextPrimaryScope: string,
  nextHubId: string
): DetachedWindowDescriptor[] {
  const cleanScope = (nextPrimaryScope || '').trim();
  const cleanHub = (nextHubId || '').trim();
  const toClose: DetachedWindowDescriptor[] = [];
  for (const desc of listActiveSubwindows(snapshot)) {
    const ownerPrimaryScope = (desc.primaryScope || desc.scope || '').trim();
    if (!cleanScope || !cleanHub || ownerPrimaryScope !== cleanScope) {
      toClose.push(desc);
    }
  }
  return toClose;
}

export function subwindowsToCloseOnForgetHub(
  snapshot: MultiWindowSnapshot,
  forgottenHubId: string
): DetachedWindowDescriptor[] {
  const cleanHub = (forgottenHubId || '').trim();
  if (!cleanHub) return [];
  const toClose: DetachedWindowDescriptor[] = [];
  for (const desc of listActiveSubwindows(snapshot)) {
    if (desc.hubId === cleanHub) {
      toClose.push(desc);
    }
  }
  return toClose;
}

export function subwindowsToCloseOnDisconnect(
  snapshot: MultiWindowSnapshot,
  hubId: string,
  scope: string,
  stillConnected: boolean
): DetachedWindowDescriptor[] {
  if (stillConnected) return [];
  const cleanHub = (hubId || '').trim();
  const cleanScope = (scope || '').trim();
  const toClose: DetachedWindowDescriptor[] = [];
  for (const desc of listActiveSubwindows(snapshot)) {
    if (cleanScope) {
      if (desc.scope === cleanScope) {
        toClose.push(desc);
      }
    } else if (cleanHub && desc.hubId === cleanHub) {
      toClose.push(desc);
    }
  }
  return toClose;
}

export function shouldStopFloatViewOnForget(
  snapshot: MultiWindowSnapshot,
  forgottenHubId: string
): boolean {
  const cleanHub = (forgottenHubId || '').trim();
  if (!cleanHub) return false;
  if (snapshot.floatViewState !== 'running' && snapshot.floatViewState !== 'hidden') {
    return false;
  }
  return !snapshot.floatViewHubId || snapshot.floatViewHubId === cleanHub;
}

export function resolveSubwindowGeometry(
  kind: DetachedWindowKind,
  displayWidthPx: number,
  displayHeightPx: number,
  density: number
): SubwindowGeometryPx {
  const safeDensity = Number.isFinite(density) && density > 0 ? density : 2.0;
  // HarmonyOS Window resize defaults: width [320..1920] vp, height [240..1920] vp.
  const targetWidthVp = kind === 'screen' ? 760 : kind === 'terminal' ? 680 : 640;
  const targetHeightVp = kind === 'screen' ? 540 : kind === 'terminal' ? 500 : 560;
  const minW = Math.round(320 * safeDensity);
  const minH = Math.round(240 * safeDensity);
  const maxW = Number.isFinite(displayWidthPx) && displayWidthPx > minW ? Math.floor(displayWidthPx * 0.85) : Math.round(1200 * safeDensity);
  const maxH = Number.isFinite(displayHeightPx) && displayHeightPx > minH ? Math.floor(displayHeightPx * 0.85) : Math.round(900 * safeDensity);

  const widthPx = Math.max(minW, Math.min(maxW, Math.round(targetWidthVp * safeDensity)));
  const heightPx = Math.max(minH, Math.min(maxH, Math.round(targetHeightVp * safeDensity)));

  const cascadeIndex = kind === 'code' ? 0 : kind === 'terminal' ? 1 : 2;
  const offsetStep = Math.round(36 * safeDensity);
  const rawX = Math.round(72 * safeDensity) + cascadeIndex * offsetStep;
  const rawY = Math.round(64 * safeDensity) + cascadeIndex * offsetStep;
  const maxX = Number.isFinite(displayWidthPx) && displayWidthPx > widthPx ? displayWidthPx - widthPx : rawX;
  const maxY = Number.isFinite(displayHeightPx) && displayHeightPx > heightPx ? displayHeightPx - heightPx : rawY;

  return {
    widthPx: widthPx,
    heightPx: heightPx,
    xPx: Math.max(0, Math.min(maxX, rawX)),
    yPx: Math.max(0, Math.min(maxY, rawY))
  };
}

export function resolveFloatViewSizePx(
  limits?: FloatViewSizeLimits,
  density: number = 3.0
): { widthPx: number; heightPx: number } {
  const safeDensity = Number.isFinite(density) && density > 0 ? density : 3.0;
  const desiredW = Math.round(300 * safeDensity);
  const desiredH = Math.round(156 * safeDensity);
  if (!limits) {
    return { widthPx: desiredW, heightPx: desiredH };
  }
  const minW = Number.isFinite(limits.minWidth) && limits.minWidth > 0 ? Math.ceil(limits.minWidth) : 120;
  const minH = Number.isFinite(limits.minHeight) && limits.minHeight > 0 ? Math.ceil(limits.minHeight) : 80;
  const maxW = Number.isFinite(limits.maxWidth) && limits.maxWidth >= minW ? Math.floor(limits.maxWidth) : Math.max(minW, desiredW);
  const maxH = Number.isFinite(limits.maxHeight) && limits.maxHeight >= minH ? Math.floor(limits.maxHeight) : Math.max(minH, desiredH);
  let widthPx = Math.max(minW, Math.min(maxW, desiredW));
  let heightPx = Math.max(minH, Math.min(maxH, desiredH));

  if (Array.isArray(limits.ratioLimits) && limits.ratioLimits.length > 0 && heightPx > 0) {
    const validRanges: FloatViewRatioLimit[] = [];
    for (const r of limits.ratioLimits) {
      if (Number.isFinite(r.minRatio) && Number.isFinite(r.maxRatio) && r.minRatio > 0 && r.maxRatio >= r.minRatio) {
        validRanges.push(r);
      }
    }
    if (validRanges.length > 0) {
      const currentRatio = widthPx / heightPx;
      const inRange = validRanges.some((r: FloatViewRatioLimit) => currentRatio >= r.minRatio && currentRatio <= r.maxRatio);
      if (!inRange) {
        let bestTarget = currentRatio;
        let bestDist = Number.POSITIVE_INFINITY;
        for (const r of validRanges) {
          const clampedRatio = Math.max(r.minRatio, Math.min(r.maxRatio, currentRatio));
          const dist = Math.abs(currentRatio - clampedRatio);
          if (dist < bestDist) {
            bestDist = dist;
            bestTarget = clampedRatio;
          }
        }
        if (bestTarget > 0) {
          const candidateH = Math.round(widthPx / bestTarget);
          if (candidateH >= minH && candidateH <= maxH) {
            heightPx = candidateH;
          } else {
            heightPx = Math.max(minH, Math.min(maxH, candidateH));
            const candidateW = Math.round(heightPx * bestTarget);
            widthPx = Math.max(minW, Math.min(maxW, candidateW));
          }
        }
      }
    }
  }

  return {
    widthPx: widthPx,
    heightPx: heightPx
  };
}

export function isDetachedOwnerStillValid(
  expectedHubId: string,
  expectedScope: string,
  liveHubId: string,
  liveScope: string,
  liveConnected: boolean,
  liveDemo: boolean
): boolean {
  const cleanExpectedHub = (expectedHubId || '').trim();
  const cleanExpectedScope = (expectedScope || '').trim();
  if (!cleanExpectedScope) return false;
  if (!liveConnected && !liveDemo) return false;
  if (cleanExpectedScope !== (liveScope || '').trim()) return false;
  if (cleanExpectedHub && cleanExpectedHub !== (liveHubId || '').trim()) return false;
  return true;
}
