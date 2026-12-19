/**
 * Pure TypeScript post-pairing onboarding readiness & ShellNeedsYou triage engine.
 * Computes every step strictly from real ClientModel & Hub readiness state (zero fake progress)
 * and persists dismissal/completion per scoped Hub in LocalStore.
 */

export type OnboardingStepId = 'hub_connected' | 'computer_online' | 'notifications' | 'first_chat';

export type OnboardingStepStatus = 'done' | 'todo' | 'problem' | 'checking';

export type OnboardingStepAction = 'hub' | 'devices' | 'notifications' | 'first_chat' | 'models';

export interface HubReadinessStepInput {
  readonly id: string;
  readonly state: string;
  readonly code?: string;
  readonly title?: string;
  readonly detail?: string;
  readonly machine?: string;
  readonly machineName?: string;
}

/**
 * Resolves a human-friendly machine display name for a Hub readiness step,
 * never falling back to a raw machine ID (e.g. "node_...") or numeric count.
 */
export function resolveHubReadinessMachineName(
  stepMachineId: string,
  topMachineId: string,
  topMachineName: string,
  lookupMachineName?: (id: string) => string,
  fallbackName: string = ''
): string {
  const cleanStepId = (stepMachineId || '').trim();
  const cleanTopId = (topMachineId || '').trim();
  const cleanTopName = (topMachineName || '').trim();
  if (cleanStepId && cleanTopId && cleanStepId === cleanTopId && cleanTopName) {
    return cleanTopName;
  }
  if (cleanStepId && typeof lookupMachineName === 'function') {
    const resolved = (lookupMachineName(cleanStepId) || '').trim();
    if (resolved && resolved !== cleanStepId) return resolved;
  }
  if (cleanTopName) return cleanTopName;
  return (fallbackName || '').trim();
}

export type OnboardingChecklistPhase = 'waiting' | 'engaged' | 'closed';

export interface OnboardingReadinessSnapshot {
  readonly connected: boolean;
  readonly demo: boolean;
  readonly profileId: string;
  readonly onlineMachineCount: number;
  readonly totalMachineCount: number;
  readonly firstMachineName: string;
  readonly alertsEnabled: boolean;
  readonly pushRegistered: boolean;
  readonly conversationCount: number;
  readonly sessionCount: number;
  readonly hasSentMessage: boolean;
  readonly hubSteps?: readonly HubReadinessStepInput[];
  readonly hubDismissed?: boolean;
  readonly hubReady?: boolean;
}

export interface OnboardingPersistenceState {
  readonly dismissed: boolean;
  readonly completedAt: number;
  readonly acknowledgedNotificationStep: boolean;
  readonly phase?: OnboardingChecklistPhase;
}

export interface OnboardingChecklistStep {
  readonly id: OnboardingStepId;
  readonly titleKey: string;
  readonly detailKey: string;
  readonly customDetail: string;
  readonly detailArg: string;
  readonly status: OnboardingStepStatus;
  readonly blocking: boolean;
  readonly action: OnboardingStepAction | null;
  readonly actionLabelKey: string;
}

export interface OnboardingReadinessState {
  readonly steps: readonly OnboardingChecklistStep[];
  readonly completedCount: number;
  readonly totalCount: number;
  readonly remainingCount: number;
  readonly blockingRemainingCount: number;
  readonly allDone: boolean;
  readonly dismissed: boolean;
  readonly settledClosed: boolean;
  readonly phase: OnboardingChecklistPhase;
  readonly showHomeCard: boolean;
  readonly showSettingsRow: boolean;
  readonly primaryNextStep: OnboardingChecklistStep | null;
}

export type ShellNeedsYouKind = 'assistant' | 'agent' | 'inbox';

export interface ShellNeedsYouInputItem {
  readonly id: string;
  readonly kind: ShellNeedsYouKind;
  readonly title: string;
  readonly summary: string;
  readonly updatedAtMs: number;
  readonly muted?: boolean;
  readonly done?: boolean;
  readonly triage?: string;
  readonly source?: string;
  readonly requestKind?: string;
}

export interface ShellNeedsYouSummary {
  readonly visible: readonly ShellNeedsYouInputItem[];
  readonly totalCount: number;
  readonly hiddenCount: number;
  readonly overflowTarget: 'chats' | 'agents' | 'inbox';
  readonly overflowUsesNeedsYouCopy: boolean;
}

export const ONBOARDING_VIEW_STORAGE_KEY: string = 'onboarding.readiness';

export function defaultOnboardingPersistence(): OnboardingPersistenceState {
  return {
    dismissed: false,
    completedAt: 0,
    acknowledgedNotificationStep: false,
    phase: 'waiting'
  };
}

function normalizeChecklistPhase(
  rawPhase: Object | undefined,
  dismissed: boolean,
  completedAt: number
): OnboardingChecklistPhase {
  if (rawPhase === 'waiting') return 'waiting';
  if (rawPhase === 'engaged') return 'engaged';
  if (rawPhase === 'closed') return 'closed';
  if (completedAt > 0) return 'closed';
  if (dismissed) return 'engaged';
  return 'waiting';
}

export function parseOnboardingPersistence(raw: string): OnboardingPersistenceState {
  if (!raw || !raw.trim()) return defaultOnboardingPersistence();
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return defaultOnboardingPersistence();
    }
    const dismissed = parsed['dismissed'] === true;
    const rawCompleted = parsed['completedAt'];
    const completedAt = typeof rawCompleted === 'number' && Number.isFinite(rawCompleted) && rawCompleted > 0
      ? Math.floor(rawCompleted)
      : 0;
    const acknowledgedNotificationStep = parsed['acknowledgedNotificationStep'] === true;
    const phase = normalizeChecklistPhase(parsed['phase'] as Object | undefined, dismissed, completedAt);
    return { dismissed, completedAt, acknowledgedNotificationStep, phase };
  } catch (_) {
    return defaultOnboardingPersistence();
  }
}

export function serializeOnboardingPersistence(state: OnboardingPersistenceState): string {
  const phase = state.phase || (state.completedAt > 0 ? 'closed' : state.dismissed ? 'engaged' : 'waiting');
  return JSON.stringify({
    dismissed: state.dismissed === true,
    completedAt: Number.isFinite(state.completedAt) && state.completedAt > 0 ? Math.floor(state.completedAt) : 0,
    acknowledgedNotificationStep: state.acknowledgedNotificationStep === true,
    phase
  });
}

/** Clears checklist phase and persistence back to initial waiting state on Hub unpair. */
export function resetOnboardingChecklistForUnpair(): OnboardingPersistenceState {
  return defaultOnboardingPersistence();
}

function hasCompletedHubReadiness(snapshot: OnboardingReadinessSnapshot): boolean {
  if (snapshot.hubDismissed === true || snapshot.hubReady === true) return true;
  const steps = snapshot.hubSteps;
  if (!steps || steps.length === 0) return false;
  for (let i = 0; i < steps.length; i++) {
    if (normalizeHubStepStatus(steps[i].state) !== 'done') return false;
  }
  return true;
}

function findHubStep(
  steps: readonly HubReadinessStepInput[] | undefined,
  id: string
): HubReadinessStepInput | undefined {
  if (!steps || !steps.length) return undefined;
  return steps.find((item: HubReadinessStepInput) => item.id === id);
}

function normalizeHubStepStatus(state: string): OnboardingStepStatus {
  if (state === 'ok' || state === 'skipped') return 'done';
  if (state === 'checking') return 'checking';
  if (state === 'problem') return 'problem';
  return 'todo';
}

/**
 * Computes the 4-step post-pairing readiness model strictly from live ClientModel + Hub state.
 */
export function computeOnboardingReadiness(
  snapshot: OnboardingReadinessSnapshot,
  persistence: OnboardingPersistenceState = defaultOnboardingPersistence()
): OnboardingReadinessState {
  const hubComputer = findHubStep(snapshot.hubSteps, 'computer');
  const hubNotifications = findHubStep(snapshot.hubSteps, 'notifications');
  const hubFirstMsg = findHubStep(snapshot.hubSteps, 'first_message');
  const hubCompleted = hasCompletedHubReadiness(snapshot);
  const currentPhase = persistence.phase || (persistence.completedAt > 0 ? 'closed' : persistence.dismissed ? 'engaged' : 'waiting');
  const settledClosed = currentPhase === 'closed' || persistence.completedAt > 0 || snapshot.hubDismissed === true;

  // 1. Hub connected
  const hubStatus: OnboardingStepStatus = snapshot.connected
    ? 'done'
    : snapshot.profileId
      ? 'problem'
      : 'todo';
  const hubStep: OnboardingChecklistStep = {
    id: 'hub_connected',
    titleKey: 'craft_onboarding_step_hub_title',
    detailKey: hubStatus === 'done'
      ? 'craft_onboarding_step_hub_done'
      : hubStatus === 'problem'
        ? 'craft_onboarding_step_hub_offline'
        : 'craft_onboarding_step_hub_todo',
    customDetail: '',
    detailArg: '',
    status: hubStatus,
    blocking: true,
    action: hubStatus === 'done' ? null : 'hub',
    actionLabelKey: hubStatus === 'problem' ? 'craft_onboarding_action_reconnect' : 'craft_onboarding_action_pair_hub'
  };

  // 2. Computer online (enriched by Hub readiness step when present)
  let computerStatus: OnboardingStepStatus;
  if (hubComputer) {
    computerStatus = normalizeHubStepStatus(hubComputer.state);
  } else if (snapshot.onlineMachineCount > 0) {
    computerStatus = 'done';
  } else if (snapshot.totalMachineCount > 0) {
    computerStatus = 'problem';
  } else {
    computerStatus = 'todo';
  }
  const machineLabel = (hubComputer?.machineName || snapshot.firstMachineName || '').trim();
  const computerDetailKey = computerStatus === 'done'
    ? (machineLabel ? 'craft_onboarding_step_computer_done' : 'craft_onboarding_step_computer_done_generic')
    : computerStatus === 'problem'
      ? (machineLabel ? 'craft_onboarding_step_computer_offline_named' : 'craft_onboarding_step_computer_offline')
      : 'craft_onboarding_step_computer_todo';
  const computerStep: OnboardingChecklistStep = {
    id: 'computer_online',
    titleKey: 'craft_onboarding_step_computer_title',
    detailKey: computerDetailKey,
    customDetail: computerStatus === 'done' ? '' : (hubComputer?.detail || hubComputer?.title || '').trim(),
    detailArg: machineLabel,
    status: computerStatus,
    blocking: true,
    action: computerStatus === 'done' ? null : 'devices',
    actionLabelKey: computerStatus === 'problem' ? 'craft_onboarding_action_check_computers' : 'craft_onboarding_action_add_computer'
  };

  // 3. Notifications / permissions
  const hubNotificationsDone = hubNotifications !== undefined && normalizeHubStepStatus(hubNotifications.state) === 'done';
  const notifDone = snapshot.alertsEnabled ||
    snapshot.pushRegistered ||
    persistence.acknowledgedNotificationStep ||
    hubNotificationsDone ||
    snapshot.hubDismissed === true ||
    hubCompleted;
  const notificationsStep: OnboardingChecklistStep = {
    id: 'notifications',
    titleKey: 'craft_onboarding_step_notifications_title',
    detailKey: notifDone ? 'craft_onboarding_step_notifications_done' : 'craft_onboarding_step_notifications_todo',
    customDetail: '',
    detailArg: '',
    status: notifDone ? 'done' : 'todo',
    blocking: false,
    action: notifDone ? null : 'notifications',
    actionLabelKey: 'craft_onboarding_action_enable_notifications'
  };

  // 4. First chat / agent
  const firstChatDone = snapshot.hasSentMessage ||
    snapshot.sessionCount > 0 ||
    snapshot.conversationCount > 1 ||
    (hubFirstMsg !== undefined && normalizeHubStepStatus(hubFirstMsg.state) === 'done');
  const firstChatStep: OnboardingChecklistStep = {
    id: 'first_chat',
    titleKey: 'craft_onboarding_step_first_chat_title',
    detailKey: firstChatDone ? 'craft_onboarding_step_first_chat_done' : 'craft_onboarding_step_first_chat_todo',
    customDetail: '',
    detailArg: '',
    status: firstChatDone ? 'done' : 'todo',
    blocking: false,
    action: firstChatDone ? null : 'first_chat',
    actionLabelKey: 'craft_onboarding_action_try_chat'
  };

  const steps: OnboardingChecklistStep[] = [hubStep, computerStep, notificationsStep, firstChatStep];
  const completedCount = steps.filter((step: OnboardingChecklistStep) => step.status === 'done').length;
  const remainingSteps = steps.filter((step: OnboardingChecklistStep) => step.status !== 'done');
  const blockingRemainingCount = remainingSteps.filter((step: OnboardingChecklistStep) => step.blocking).length;
  const allDone = remainingSteps.length === 0;
  const showHomeCard = !snapshot.demo && !settledClosed && !allDone && !persistence.dismissed;
  const showSettingsRow = !snapshot.demo && !settledClosed && !allDone;
  const primaryNextStep = remainingSteps.length > 0 ? remainingSteps[0] : null;

  return {
    steps,
    completedCount,
    totalCount: steps.length,
    remainingCount: remainingSteps.length,
    blockingRemainingCount,
    allDone,
    dismissed: persistence.dismissed || settledClosed,
    settledClosed,
    phase: settledClosed ? 'closed' : currentPhase,
    showHomeCard,
    showSettingsRow,
    primaryNextStep
  };
}

/**
 * Settles post-pairing onboarding checklist presentation (`waiting` -> `engaged` | `closed`):
 * - Already-configured or dismissed Hubs settle immediately to `'closed'` so transient
 *   computer-sleep dips never re-open the checklist.
 * - Incomplete Hubs transition to `'engaged'` and remain visible until dismissed or completed.
 */
export function reconcileOnboardingChecklist(
  snapshot: OnboardingReadinessSnapshot,
  persistence: OnboardingPersistenceState,
  readinessSettled: boolean = true,
  nowMs: number = Date.now()
): OnboardingPersistenceState {
  if (snapshot.demo || !snapshot.profileId) return persistence;
  const currentPhase = normalizeChecklistPhase(persistence.phase, persistence.dismissed, persistence.completedAt);
  if (currentPhase === 'closed' || persistence.completedAt > 0) {
    return persistence.phase === 'closed' ? persistence : {
      dismissed: true,
      completedAt: persistence.completedAt || nowMs,
      acknowledgedNotificationStep: persistence.acknowledgedNotificationStep,
      phase: 'closed'
    };
  }
  if (snapshot.hubDismissed === true) {
    return {
      dismissed: true,
      completedAt: persistence.completedAt || nowMs,
      acknowledgedNotificationStep: true,
      phase: 'closed'
    };
  }
  if (!snapshot.connected || !readinessSettled) return persistence;
  const live = computeOnboardingReadiness(snapshot, persistence);
  if (currentPhase === 'waiting') {
    if (live.allDone) {
      return {
        dismissed: true,
        completedAt: persistence.completedAt || nowMs,
        acknowledgedNotificationStep: true,
        phase: 'closed'
      };
    }
    return {
      dismissed: persistence.dismissed,
      completedAt: 0,
      acknowledgedNotificationStep: persistence.acknowledgedNotificationStep,
      phase: 'engaged'
    };
  }
  return persistence;
}

/**
 * Determines whether the welcome canvas has enough horizontal room (wide foldable/tablet posture)
 * to dock the OnboardingChecklist side-by-side alongside the welcome column until setup is green.
 */
export function shouldDockChecklistSideBySide(
  contentWidthVp: number,
  foldPosture: string,
  showHomeCard: boolean
): boolean {
  if (!showHomeCard) return false;
  if (Number.isFinite(contentWidthVp) && contentWidthVp >= 600) return true;
  return foldPosture === 'dual_unfolded' || foldPosture === 'trifold_unfolded' || foldPosture === 'book_half_open';
}

/**
 * The numbers the dock's header and overflow line draw for its Assistant questions and waiting agents. They are the
 * shared counts the Persona dot and the Agents badge draw (`counts_view`'s `persona_cards` and `agents_needs_you`,
 * or the same local fallback those badges use), so the dock never says a number of its own
 * (docs/design/DESIGN_SYSTEM.md, "One number").
 */
export interface ShellNeedsYouCounts {
  readonly questions: number;
  readonly agents: number;
}

function sharedCount(value: number | undefined, local: number): number {
  return value !== undefined && Number.isFinite(value) && value >= 0 ? Math.floor(value) : local;
}

/**
 * Selects up to `maxVisible` (1..3) urgent items for the ShellNeedsYou dock:
 * questions with evidence first, then waiting unmuted agents and active Inbox action-tier items.
 * With `counts`, the questions and agents it counts are the shared numbers; it shows no more rows of a kind than
 * that number, and the rest of the number is what the overflow line says.
 */
export function selectShellNeedsYouItems(
  agentItems: readonly ShellNeedsYouInputItem[],
  inboxItems: readonly ShellNeedsYouInputItem[],
  maxVisible: number = 3,
  hideInbox: boolean = false,
  assistantItems: readonly ShellNeedsYouInputItem[] = [],
  counts?: ShellNeedsYouCounts
): ShellNeedsYouSummary {
  const cap = Math.max(1, Math.min(3, Math.floor(Number.isFinite(maxVisible) ? maxVisible : 3)));
  const localAgents = agentItems
    .filter((item: ShellNeedsYouInputItem) => !item.muted && !item.done)
    .slice()
    .sort((a: ShellNeedsYouInputItem, b: ShellNeedsYouInputItem) => b.updatedAtMs - a.updatedAtMs);
  const inbox = hideInbox
    ? []
    : inboxItems
      .filter((item: ShellNeedsYouInputItem) => !item.done && (item.triage === undefined || item.triage === 'action'))
      .slice()
      .sort((a: ShellNeedsYouInputItem, b: ShellNeedsYouInputItem) => b.updatedAtMs - a.updatedAtMs);

  const localQuestions = assistantItems.slice().sort((a: ShellNeedsYouInputItem, b: ShellNeedsYouInputItem) =>
    b.updatedAtMs - a.updatedAtMs);
  const questionCount = sharedCount(counts?.questions, localQuestions.length);
  const agentCount = sharedCount(counts?.agents, localAgents.length);
  const questions = localQuestions.slice(0, questionCount);
  const agents = localAgents.slice(0, agentCount);
  const combined = questions.concat(agents, inbox);
  const visible = combined.slice(0, cap);
  const totalCount = questionCount + agentCount + inbox.length;
  const hiddenCount = Math.max(0, totalCount - visible.length);
  const hiddenAgents = Math.max(0, agentCount -
    visible.filter((item: ShellNeedsYouInputItem) => item.kind === 'agent').length);
  const hiddenQuestions = questionCount >
    visible.filter((item: ShellNeedsYouInputItem) => item.kind === 'assistant').length;
  const overflowTarget: 'chats' | 'agents' | 'inbox' = hiddenQuestions ? 'chats' :
    hiddenCount > 0 && hiddenAgents === hiddenCount ? 'agents' : 'inbox';

  return {
    visible,
    totalCount,
    hiddenCount,
    overflowTarget,
    overflowUsesNeedsYouCopy: hiddenAgents > 0 || hiddenQuestions
  };
}
