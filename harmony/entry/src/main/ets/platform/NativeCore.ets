import native from 'libpersona_core_ohos.so';
import {
  hasContinuityCoreFactory,
  registerContinuityCoreFactory
} from '../core/CoreContinuityDriver';
import type { ContinuityCoreClient } from '../core/CoreContinuityDriver';
import { PersonaCore } from '../core/PersonaCore';
import {
  attachCoreProjectionTarget,
  clearCoreProjectionCaches,
  registerCoreProjectionCacheClearer,
  registerCoreProjections,
  resetCoreProjections
} from '../core/CoreProjections';
import type { CoreProjectionHooks } from '../core/CoreProjections';
import { bindMarkdownCoreHooks } from '../core/Markdown';
import { bindStreamMarkdownCoreHooks } from '../core/StreamMarkdown';
import { bindViewedImagesCoreHooks } from '../core/MessageImageGallery';
import { bindDomainCoreHooks } from '../core/Domain';
import {
  bindInteractionAnswerCoreHooks,
  clearInteractionDecisionCaches
} from '../models/InteractionDecision';
import { bindRecentsCoreHooks } from '../models/AssistantRecentChats';
import { bindAgentSetupCoreHooks } from '../models/AgentLaunchChoices';
import { AgentViewCore } from '../models/AgentViews';

let targetsAttached: boolean = false;

function ensureProjectionTargetsAttached(): void {
  if (targetsAttached) return;
  targetsAttached = true;
  attachCoreProjectionTarget((hooks: Readonly<CoreProjectionHooks>): void => {
    bindStreamMarkdownCoreHooks({
      projectStreamChunks: hooks.coreProjectStreamChunks,
      projectStreamRepair: hooks.coreProjectStreamRepair,
      projectPlainOpenFence: hooks.coreProjectPlainOpenFence
    });
    bindMarkdownCoreHooks({
      projectMarkdown: hooks.coreProjectMarkdown
    });
    bindInteractionAnswerCoreHooks({
      projectAnswer: hooks.coreProjectAnswer,
      displayAnswer: hooks.coreDisplayAnswer
    });
    bindRecentsCoreHooks({
      projectRecents: hooks.coreProjectRecents
    });
    bindAgentSetupCoreHooks({
      projectRecents: hooks.coreProjectRecents
    });
    bindViewedImagesCoreHooks({
      projectViewedImages: hooks.coreProjectViewedImages
    });
    bindDomainCoreHooks({
      projectTurns: hooks.coreProjectTurns,
      projectTaskIndex: hooks.coreProjectTaskIndex
    });
    if (hooks.coreProjectAgentViews) {
      AgentViewCore.fallback = hooks.coreProjectAgentViews;
    }
  });
  registerCoreProjectionCacheClearer((): void => {
    clearInteractionDecisionCaches();
  });
}

function buildNativeCoreHooks(): CoreProjectionHooks {
  const hooks: CoreProjectionHooks = {};
  try {
    if (typeof native.coreProjectSort === 'function') {
      hooks.coreProjectSort = (input: string): string => native.coreProjectSort(input);
    }
    if (typeof native.coreProjectAgentViews === 'function') {
      hooks.coreProjectAgentViews = (input: string): string => native.coreProjectAgentViews(input);
    }
    if (typeof native.coreProjectAnswer === 'function') {
      hooks.coreProjectAnswer = (input: string): string => native.coreProjectAnswer(input);
    }
    if (typeof native.coreDisplayAnswer === 'function') {
      hooks.coreDisplayAnswer = (label: string): string => native.coreDisplayAnswer(label);
    }
    if (typeof native.coreProjectStreamChunks === 'function') {
      hooks.coreProjectStreamChunks = (input: string): string => native.coreProjectStreamChunks(input);
    }
    if (typeof native.coreProjectStreamRepair === 'function') {
      hooks.coreProjectStreamRepair = (input: string): string => native.coreProjectStreamRepair(input);
    }
    if (typeof native.coreProjectPlainOpenFence === 'function') {
      hooks.coreProjectPlainOpenFence = (input: string): string => native.coreProjectPlainOpenFence(input);
    }
    if (typeof native.coreProjectViewedImages === 'function') {
      hooks.coreProjectViewedImages = (input: string): string => native.coreProjectViewedImages(input);
    }
    if (typeof native.coreProjectRecents === 'function') {
      hooks.coreProjectRecents = (input: string): string => native.coreProjectRecents(input);
    }
    if (typeof native.coreProjectTaskIndex === 'function') {
      hooks.coreProjectTaskIndex = (input: string): string => native.coreProjectTaskIndex(input);
    }
    if (typeof native.coreProjectTurns === 'function') {
      hooks.coreProjectTurns = (input: string): string => native.coreProjectTurns(input);
    }
    if (typeof native.coreProjectMarkdown === 'function') {
      hooks.coreProjectMarkdown = (input: string): string => native.coreProjectMarkdown(input);
    }
  } catch (_) {}
  return hooks;
}

/**
 * Registers all already-exported `libpersona_core_ohos.so` projection symbols once into `CoreProjections`
 * and propagates them to `StreamMarkdown`, `InteractionDecision`, `AssistantRecentChats`,
 * `AgentLaunchChoices`, `MessageImageGallery`, `Domain`, and `AgentViewCore`.
 */
export function registerNativeCoreProjections(): string[] {
  ensureProjectionTargetsAttached();
  const hooks = buildNativeCoreHooks();
  registerCoreProjections(hooks);
  return nativeCoreExportNames(hooks);
}

/** Unbinds native projection hooks and restores pure-TS fallbacks (used by parity tests). */
export function resetNativeCoreProjections(): void {
  ensureProjectionTargetsAttached();
  resetCoreProjections();
}

export function clearNativeCoreCaches(): void {
  clearCoreProjectionCaches();
}

export function nativeCoreAvailable(): boolean {
  return nativeCoreExportNames(buildNativeCoreHooks()).length > 0;
}

export function nativeCoreExportNames(hooks: CoreProjectionHooks = buildNativeCoreHooks()): string[] {
  const names: string[] = [];
  if (hooks.coreProjectSort) names.push('coreProjectSort');
  if (hooks.coreProjectAgentViews) names.push('coreProjectAgentViews');
  if (hooks.coreProjectAnswer) names.push('coreProjectAnswer');
  if (hooks.coreDisplayAnswer) names.push('coreDisplayAnswer');
  if (hooks.coreProjectStreamChunks) names.push('coreProjectStreamChunks');
  if (hooks.coreProjectStreamRepair) names.push('coreProjectStreamRepair');
  if (hooks.coreProjectPlainOpenFence) names.push('coreProjectPlainOpenFence');
  if (hooks.coreProjectViewedImages) names.push('coreProjectViewedImages');
  if (hooks.coreProjectRecents) names.push('coreProjectRecents');
  if (hooks.coreProjectTaskIndex) names.push('coreProjectTaskIndex');
  if (hooks.coreProjectTurns) names.push('coreProjectTurns');
  if (hooks.coreProjectMarkdown) names.push('coreProjectMarkdown');
  return names;
}

/**
 * Registers the production `PersonaCore` (`libpersona_core_ohos.so`) factory once
 * so `CoreContinuityDriver` / `TranscriptModel` runs chat continuity in the shared Rust core.
 */
export function registerNativeCoreContinuity(): boolean {
  try {
    if (
      typeof native.coreCreateWithChat === 'function' ||
      typeof native.coreCreate === 'function'
    ) {
      registerContinuityCoreFactory((): ContinuityCoreClient => new PersonaCore());
      return true;
    }
  } catch (_) {}
  return false;
}

/** Unbinds the native continuity factory (tests / fallback parity). */
export function resetNativeCoreContinuity(): void {
  registerContinuityCoreFactory(null);
}

export function nativeCoreContinuityAvailable(): boolean {
  return hasContinuityCoreFactory();
}
