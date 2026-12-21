// A menu, editor or drag belongs to the manager, login, profile and list that opened it.
import { credentialOwner, getToken, onCredentialChange } from "./api";
import { clearGroupPreview, conversationGroups, groupPreview, groupsSupported, sameGroupProfile, sameGroups } from "./conversation-groups";
import { uuid } from "./format";
import { onDefaultManager, onManagerChoice, shownManager } from "./manager-choice";
import { liveAssistantProfile } from "./store";
import type { AssistantInfo, ConversationGroup } from "./types";

interface GroupWriteScope {
  readonly manager: string;
  readonly owner: string;
  readonly token: string;
  readonly generation: number;
}
export interface GroupWriteContext {
  readonly scope: GroupWriteScope;
  readonly profile: AssistantInfo;
  readonly settingsRevision?: string;
  readonly expected: readonly ConversationGroup[];
  readonly opId: string;
}
let generation = 0;
function retire() {
  generation++;
  clearGroupPreview();
}
onCredentialChange(retire);
onManagerChoice(retire);
onDefaultManager(retire);

export function scopeCurrent(scope: GroupWriteScope): boolean {
  return scope.owner === credentialOwner() && scope.generation === generation
    && scope.token === getToken() && scope.manager === shownManager();
}

/** The displayed profile has to belong to this login and manager, not an offline copy or an unresolved default. */
export function groupProfileCurrent(profile: AssistantInfo | null | undefined): profile is AssistantInfo {
  return !!profile && groupsSupported(profile) && profile.manager === shownManager() && liveAssistantProfile(credentialOwner()) === profile;
}

/** Check again immediately before dispatch (including a lazy import or a retry). Previews never enter this comparison. */
export function groupWriteCurrent({ scope, profile, settingsRevision, expected }: GroupWriteContext): boolean {
  const current = liveAssistantProfile(scope.owner);
  return scopeCurrent(scope) && groupProfileCurrent(current) && sameGroupProfile(profile, current)
    && settingsRevision === current.settings_revision && sameGroups(conversationGroups(current), expected);
}

/** Only a confirmed post-write read may bind a successor (another editor change or Undo) to the original scope. */
export function captureGroupWrite(
  profile: AssistantInfo | null | undefined,
  expected: readonly ConversationGroup[],
  scope: GroupWriteScope = { manager: shownManager(), owner: credentialOwner(), token: getToken(), generation },
): GroupWriteContext | undefined {
  if (!profile || groupPreview(profile).profile) return;
  const action = { scope, profile, expected: expected.map(({ tag, color }) => ({ tag, color })), settingsRevision: profile.settings_revision, opId: uuid() };
  if (groupWriteCurrent(action)) return action;
}
