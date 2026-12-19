import type { SavedPrompt } from './SavedPrompts';
import { harmonyPlacementRows, placementResetPatch, placementVisibilityPatch, projectUIPlacements } from './UIPlacementProjection';
import type { UIPlacementChoice, UIPlacementFormFactor, UIPlacementOption, UIPlacementRegion, UIPlacementRow } from './UIPlacementProjection';
import type { UIPlacementEditorStatus } from './UIPlacementReads';
import type { UIPlacementRead } from './UIPlacementsLegacyCompat';
import type { UIPlacementBucket, UIPlacementEntry, UIPlacementPatch } from '../models/UIPlacementsWire';

const SAVED_PROMPT_REGION = 'core/composer.saved-prompts';
const FILL_DRAFT_PREFIX = 'saved-prompt/fill_draft/';

function promptPlacementRegion(ids: readonly string[]): UIPlacementRegion {
  return { id: SAVED_PROMPT_REGION, entries: ids, variants: [] };
}

export function savedPromptPlacementID(promptId: string): string {
  return FILL_DRAFT_PREFIX + promptId;
}

function promptID(entry: UIPlacementEntry): string {
  return entry.id.startsWith(FILL_DRAFT_PREFIX) ? entry.id.slice(FILL_DRAFT_PREFIX.length) : '';
}

export function savedPromptPlacementProjection(read: UIPlacementRead | undefined, formFactor: UIPlacementFormFactor): UIPlacementBucket | undefined {
  if (read?.layout.owner.kind !== 'assistant_private') return undefined;
  const ids = new Set<string>();
  for (const bucket of read.recommendation.baseline) {
    if (bucket?.region_id !== SAVED_PROMPT_REGION) continue;
    for (const entry of Array.isArray(bucket.entries) ? bucket.entries : []) {
      if (typeof entry?.id === 'string' && promptID(entry)) ids.add(entry.id);
    }
  }
  return projectUIPlacements(read.layout, read.recommendation, promptPlacementRegion(Array.from(ids)), formFactor);
}

export function pinnedSavedPrompts(projection: UIPlacementBucket | undefined, prompts: readonly SavedPrompt[]): SavedPrompt[] {
  const byID = new Map<string, SavedPrompt>();
  for (const prompt of prompts) byID.set(prompt.id, prompt);
  const pinned: SavedPrompt[] = [];
  for (const entry of projection?.entries ?? []) {
    if (entry.visibility !== 'pinned') continue;
    const prompt = byID.get(promptID(entry));
    if (prompt) pinned.push(prompt);
  }
  return pinned.slice(0, projection?.limit ?? pinned.length);
}

export function quickCommandSavedPrompts(projection: UIPlacementBucket | undefined, prompts: readonly SavedPrompt[]): SavedPrompt[] {
  const hidden = new Set((projection?.entries ?? [])
    .filter((entry: UIPlacementEntry) => entry.visibility === 'hidden').map(promptID));
  return prompts.filter((prompt: SavedPrompt) => !hidden.has(prompt.id));
}

export function savedPromptPlacementRows(read: UIPlacementRead | undefined, formFactor: UIPlacementFormFactor,
  status: UIPlacementEditorStatus, prompts: readonly SavedPrompt[]): UIPlacementRow[] {
  const options = prompts.map((prompt: SavedPrompt): UIPlacementOption =>
    ({ id: savedPromptPlacementID(prompt.id), label: prompt.name, defaultVisibility: 'more' }));
  return harmonyPlacementRows(read, promptPlacementRegion(options.map((option: UIPlacementOption) => option.id)),
    formFactor, status, options);
}

export function savedPromptPlacementPatch(read: UIPlacementRead, formFactor: UIPlacementFormFactor,
  placementId: string, choice: UIPlacementChoice): UIPlacementPatch | undefined {
  if (read.layout.owner.kind !== 'assistant_private' ||
    !placementId.startsWith(FILL_DRAFT_PREFIX)) return undefined;
  return placementVisibilityPatch(read, promptPlacementRegion([placementId]), formFactor, placementId, choice);
}

export function savedPromptPlacementReset(read: UIPlacementRead, formFactor: UIPlacementFormFactor,
  ids: readonly string[]): UIPlacementPatch | undefined {
  return read.layout.owner.kind === 'assistant_private' ?
    placementResetPatch(read, promptPlacementRegion(ids), formFactor) : undefined;
}
