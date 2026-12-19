import { parseSettingsV2CategoryPage, settingsV2CategoryMeta } from './SettingsV2Registry.ts';
import type { AssistantStripLayout } from './AssistantStripSwipe.ts';
import {
  computeStripBottomRoomVp,
  PHONE_TAB_BAR_HEIGHT_VP,
  shouldKeepStripBottomRoom,
  shouldShowStripBottomBar
} from './AssistantStripSwipe.ts';

/**
 * Pure navigation, sheet, title, pane, and overlay state math extracted from Index.ets (#23046).
 *
 * Zero ArkUI / @kit dependencies so every route and layout transition is directly unit-testable.
 */

export interface ShellOverlayFlags {
  readonly phoneSettingsShown: boolean;
  readonly activityVisible: boolean;
  readonly readerShown: boolean;
  readonly directionPermissionsVisible: boolean;
  readonly spacesShown: boolean;
  readonly showSheet: boolean;
  readonly chatSearchShown: boolean;
  readonly quickPaletteOpen: boolean;
  readonly shortcutHudOpen: boolean;
  readonly agentSearching: boolean;
  readonly projectSearching: boolean;
  readonly chatForwardChoosing: boolean;
  readonly starredSheetShown: boolean;
  readonly exportSheetShown: boolean;
  readonly archivedSheetShown: boolean;
  readonly standingAuthSheetShown: boolean;
  readonly fullSearchSheetShown: boolean;
  readonly autoChatsSheetShown: boolean;
  readonly spacesSheetShown: boolean;
  readonly directionsSheetShown: boolean;
  readonly notificationsSheetShown?: boolean;
  readonly weeklyReviewSheetShown: boolean;
  readonly urgentCallOverlayVisible: boolean;
  readonly pushInterceptsSheetShown: boolean;
  readonly ownerApprovalSheetShown: boolean;
  readonly storageUsageSheetShown: boolean;
  readonly topicsSheetShown: boolean;
  readonly closeSpaceSheetOpen: boolean;
  readonly tokenUsageOpen: boolean;
  readonly navigationOrderSheetShown: boolean;
  readonly phoneMoreShown?: boolean;
  readonly extensionConversationOpen?: boolean;
  readonly chatTitleMenuVisible: boolean;
  readonly chatBodyMenuVisible: boolean;
  readonly moduleMenuShown: boolean;
  readonly messageLiftActive: boolean;
}

export function hasAnyShellOverlayOpen(f: ShellOverlayFlags): boolean {
  return f.phoneSettingsShown ||
    f.activityVisible ||
    f.readerShown ||
    f.directionPermissionsVisible ||
    f.showSheet ||
    f.chatSearchShown ||
    f.quickPaletteOpen ||
    f.shortcutHudOpen ||
    f.agentSearching ||
    f.projectSearching ||
    f.chatForwardChoosing ||
    f.starredSheetShown ||
    f.exportSheetShown ||
    f.archivedSheetShown ||
    f.standingAuthSheetShown ||
    f.fullSearchSheetShown ||
    f.autoChatsSheetShown ||
    f.spacesSheetShown ||
    f.directionsSheetShown ||
    Boolean(f.notificationsSheetShown) ||
    f.weeklyReviewSheetShown ||
    f.urgentCallOverlayVisible ||
    f.pushInterceptsSheetShown ||
    f.ownerApprovalSheetShown ||
    f.storageUsageSheetShown ||
    f.topicsSheetShown ||
    f.closeSpaceSheetOpen ||
    f.tokenUsageOpen ||
    f.navigationOrderSheetShown ||
    Boolean(f.extensionConversationOpen) ||
    f.chatTitleMenuVisible ||
    f.chatBodyMenuVisible ||
    f.moduleMenuShown ||
    f.messageLiftActive;
}

export function hasCompetingShellModalOverlay(f: ShellOverlayFlags): boolean {
  return f.phoneSettingsShown ||
    f.activityVisible ||
    f.readerShown ||
    f.directionPermissionsVisible ||
    f.spacesShown ||
    f.showSheet ||
    f.shortcutHudOpen ||
    f.chatForwardChoosing ||
    f.starredSheetShown ||
    f.exportSheetShown ||
    f.archivedSheetShown ||
    f.standingAuthSheetShown ||
    f.fullSearchSheetShown ||
    f.autoChatsSheetShown ||
    f.spacesSheetShown ||
    f.directionsSheetShown ||
    Boolean(f.notificationsSheetShown) ||
    f.weeklyReviewSheetShown ||
    f.urgentCallOverlayVisible ||
    f.pushInterceptsSheetShown ||
    f.ownerApprovalSheetShown ||
    f.storageUsageSheetShown ||
    f.topicsSheetShown ||
    f.closeSpaceSheetOpen ||
    f.tokenUsageOpen ||
    f.navigationOrderSheetShown ||
    Boolean(f.extensionConversationOpen) ||
    Boolean(f.phoneMoreShown) ||
    f.messageLiftActive;
}

export function isCompactPairingSheet(sheetKind: string, isWide: boolean): boolean {
  return sheetKind === 'connect' && !isWide;
}

export function usesCustomSheetHeader(sheetKind: string, isWide: boolean): boolean {
  return sheetKind === 'newagent' || sheetKind === 'tour' || isCompactPairingSheet(sheetKind, isWide);
}

export function resolveSheetTitleKey(sheetKind: string): string {
  if (sheetKind === 'tour') return 'hub_tour_title';
  if (sheetKind === 'hub') return 'hub';
  if (sheetKind === 'newagent') return 'new_agent';
  return 'welcome';
}

export function isFullHeightPhoneViewport(
  isFullScreen: boolean,
  nativeHoverAvailable: boolean,
  widthVp: number,
  heightVp: number
): boolean {
  return isFullScreen && !nativeHoverAvailable && widthVp > 0 && widthVp < 600 && heightVp >= 600 && heightVp > widthVp;
}

export function computeCompactFormHeightVp(
  fullHeightPhone: boolean,
  windowHeightVp: number,
  safeTopVp: number,
  compactStatusInset: number
): number | undefined {
  if (!fullHeightPhone) return undefined;
  return windowHeightVp - Math.max(compactStatusInset, safeTopVp + 8);
}

export function computeCompactNavigationInsetVp(
  hasProfile: boolean,
  fullHeightPhone: boolean,
  safeTopPx: number,
  safeTopVp: number,
  compactStatusInset: number
): number {
  if (!hasProfile || !fullHeightPhone || safeTopPx <= 0) return 0;
  return Math.max(0, compactStatusInset - safeTopVp);
}

export function normalizePhoneNavigationLayout(phoneNavigation: string): AssistantStripLayout {
  if (phoneNavigation === 'merged' || phoneNavigation === 'tabs') return phoneNavigation;
  return 'separate';
}

export function shouldKeepPhoneBarRoom(
  phoneNavigation: string,
  keyboardHeightPx: number,
  bottomBarRendered: boolean = false
): boolean {
  return shouldKeepStripBottomRoom(
    normalizePhoneNavigationLayout(phoneNavigation),
    keyboardHeightPx > 0,
    bottomBarRendered
  );
}

export function computePhoneBottomBarRoomVp(
  phoneNavigation: string,
  keyboardHeightPx: number,
  bottomBarRendered: boolean = false,
  barHeightVp: number = PHONE_TAB_BAR_HEIGHT_VP
): number {
  return computeStripBottomRoomVp(
    normalizePhoneNavigationLayout(phoneNavigation),
    keyboardHeightPx > 0,
    bottomBarRendered,
    barHeightVp
  );
}

export function isPhoneBottomBarVisible(
  phoneNavigation: string,
  keyboardHeightPx: number,
  phoneAtRoot: boolean,
  moreShown: boolean,
  spacesShown: boolean,
  bottomBarRendered: boolean = false
): boolean {
  return shouldShowStripBottomBar(
    normalizePhoneNavigationLayout(phoneNavigation),
    keyboardHeightPx > 0,
    phoneAtRoot,
    moreShown,
    spacesShown,
    bottomBarRendered
  );
}

export function computeToastBottomOffsetVp(keyboardVp: number, safeBottomVp: number, bottomBarRoomVp: number = 0): number {
  if (keyboardVp > 0) return 16;
  return Math.max(16, safeBottomVp) + 74 + Math.max(0, bottomBarRoomVp);
}

export function resolvePeerIndex(section: number): number {
  return section === 1 ? 1 : 0;
}

export function resolveCompactPeerIndex(section: number): number {
  return section === 4 ? 1 : section;
}

export function isPhonePeerMode(mergedPhone: boolean, phoneAtRoot: boolean, section: number): boolean {
  return !mergedPhone && phoneAtRoot && (section === 0 || section === 1 || section === 4);
}

export function isWideShell(breakpointIsLgOrXl: boolean, navigationMode: string): boolean {
  return breakpointIsLgOrXl || navigationMode === 'split';
}

export function isRailMode(isWide: boolean, collapsed: boolean): boolean {
  return isWide && collapsed;
}

export function shouldShowFoldInspector(
  isWide: boolean,
  supportsInspector: boolean,
  hasProfile: boolean,
  userToggled: boolean,
  inspectorOpen: boolean,
  autoShowInspector: boolean
): boolean {
  if (!isWide || !supportsInspector || !hasProfile) return false;
  return userToggled ? inspectorOpen : autoShowInspector;
}

export function isTriFoldPostureKind(posture: string): boolean {
  return posture === 'trifold_unfolded' || posture === 'trifold_angled';
}

export function resolveFoldPostureLabelKey(posture: string, isFoldable: boolean): string {
  if (posture === 'trifold_unfolded') {
    return isFoldable ? 'fold_posture_trifold' : 'fold_posture_wide_workbench';
  }
  if (posture === 'trifold_angled') return 'fold_posture_trifold_angled';
  if (posture === 'book_half_open') return 'fold_posture_book';
  if (posture === 'dual_unfolded') {
    return isFoldable ? 'fold_posture_dual' : 'fold_posture_wide_workbench';
  }
  if (posture === 'hover_tabletop') return 'fold_posture_hover';
  return '';
}

export function computeEffectiveMasterWidthVp(isRail: boolean, collapsedWidth: number, masterWidth: number): number {
  return isRail ? collapsedWidth : masterWidth;
}

export function isPhoneLargeTitle(
  phoneTop: string,
  phoneParam: string,
  phonePathLength: number,
  mergedPhone: boolean,
  section: number,
  settingsKind: string
): boolean {
  if (!phoneTop) return mergedPhone && (section === 1 || section === 4);
  return phoneTop === 'project' ||
    phoneTop === 'applications' ||
    (phoneTop === 'resources' && phoneParam === 'health') ||
    (phoneTop === 'settings' && phonePathLength === 1 && (settingsKind === 'machines' || settingsKind === 'schedules'));
}

export function compactHeaderUsesCanvas(
  phonePeer: boolean,
  section: number,
  phoneTop: string,
  hasPhoneToolParent: boolean
): boolean {
  return (phonePeer && section === 0) || phoneTop === 'session' || hasPhoneToolParent;
}

export function isPhoneHeaderVisible(
  isWide: boolean,
  phoneTop: string,
  section: number,
  agentSearching: boolean,
  isProjectPlace: boolean,
  projectSearching: boolean
): boolean {
  return !isWide &&
    (!!phoneTop || section !== 1 || !agentSearching) &&
    phoneTop !== 'project_tree' &&
    (!!phoneTop || !isProjectPlace || !projectSearching);
}

export function topScrimUsesCanvas(surface: string, headerUsesCanvas: boolean): boolean {
  return surface === 'canvas' || (surface === 'auto' && headerUsesCanvas);
}

export function buildChildRouteKey(name: string, param: string): string {
  return name + ':' + param;
}

export function resolveSettingsFamily(page: string): string {
  if (page === 'extension_detail' || page === 'extension_catalog') return 'extensions';
  if (page === 'connector_detail') return 'connectors';
  if (page === 'channel_detail') return 'channels';
  return page;
}

export function isAdminSettingsPage(page: string): boolean {
  return [
    'assistant',
    'memory',
    'managers',
    'phone_new_assistant',
    'launchers',
    'engine',
    'hub_update',
    'node_update'
  ].includes(page);
}

export function resolveSettingsLabelKey(page: string): string {
  const v2Category = parseSettingsV2CategoryPage(page);
  if (v2Category) {
    return settingsV2CategoryMeta(v2Category)?.titleKey || page;
  }
  if (page === 'settings_v2') return 'settings';
  if (page === 'navigation_order') return 'navigation_order_title';
  if (page === 'appearance') return 'phone_settings_display';
  if (page === 'phone_meeting_options') return 'meetings';
  if (page === 'labs') return 'labs_title';
  if (page === 'assistant_watches') return 'assistant_watches_title';
  if (page === 'integrations') return 'integrations_v2_title';
  if (page === 'assistant_notifications') return 'notif_center_title';
  if (page === 'weekly_review') return 'weekly_review_title';
  if (page === 'urgent_calls') return 'urgent_calls_title';
  if (page === 'session_effort') return 'reasoning_effort';
  if (page === 'session_model') return 'model';
  if (page === 'session_permissions') return 'permission_mode';
  if (page === 'session_speed') return 'session_speed';
  if (page === 'phone_new_assistant') return 'phone_new_assistant';
  if (page === 'phone_agent_options') return 'agent';
  if (page === 'phone_language_options') return 'settings_language_options_title';
  if (page === 'ssh') return 'ssh_settings';
  if (page === 'assistant') return 'admin_identity';
  if (page === 'memory') return 'admin_memory';
  if (page === 'managers') return 'admin_managers';
  if (page === 'launchers') return 'admin_launchers';
  if (page === 'engine') return 'admin_machine_engine';
  if (page === 'hub_update') return 'admin_hub_update';
  if (page === 'node_update') return 'admin_node_update';
  return page;
}

export function resolveStaticDestinationTitleKey(
  name: string,
  param: string,
  isWide: boolean,
  settingsKind: string,
  assistantItemKind: string
): string | null {
  if (name === 'computer') return 'computer_screen_open';
  if (name === 'overview') return 'overview';
  if (name === 'resources_hub') return 'resources';
  if (name === 'resources' && param === 'health' && !isWide) return 'phone_drawer_health';
  if (name === 'machine_settings') return 'phone_machine_detail';
  if (name === 'settings' && settingsKind === 'machines') return 'phone_machines';
  if (name === 'recordings') return 'knowledge_kind_meetings';
  if (name === 'knowledge_meetings') return 'knowledge';
  if (name === 'knowledge_map') return 'ks_map_title';
  if (name === 'projects') return 'projects';
  if (name === 'settings_root') return 'settings';
  if (name === 'assistant') {
    return assistantItemKind === 'plan' ? 'assistant_feed_plan' : 'assistant_feed_receipt';
  }
  if (name === 'resources') {
    if (param === 'todo') return 'todos';
    if (param === 'inbox') return 'inbox';
    if (param === 'health') return 'health_home_title';
    return 'knowledge';
  }
  if (name === 'applications') return 'applications';
  if (name === 'tools') return 'workspace';
  if (name === 'history') return 'interaction_history';
  return null;
}

export function isListShortcutContextActiveForState(
  hasCompetingOverlay: boolean,
  chatSearchShown: boolean,
  startSearchInAgents: boolean,
  isWide: boolean,
  focusedPane: string,
  shownName: string,
  phoneTop: string,
  section: number
): boolean {
  if (hasCompetingOverlay) return false;
  if (chatSearchShown && !startSearchInAgents) return true;
  if (isWide) {
    return focusedPane === 'master' || shownName === 'resources';
  }
  if (shownName === 'resources') return true;
  return !phoneTop && (section === 1 || section === 2 || section === 5);
}

/** Whether narrow sidebar menu offers the local Full screen toggle (`#25741`), hidden when wide or computer fullscreen. */
export function shouldShowNarrowSidebarFullscreen(isWide: boolean, computerFullscreen: boolean): boolean {
  return !isWide && !computerFullscreen;
}
