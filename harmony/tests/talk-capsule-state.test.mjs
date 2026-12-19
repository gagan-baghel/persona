import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  MAX_TALK_DRAFT_LENGTH,
  TALK_EDIT_OFFSET,
  TALK_LIFT_DISTANCE,
  TALK_TAP_SLOP,
  TalkCapsuleStateMachine,
  classifyTalkDragZone,
  joinDictatedDraft,
  withinTalkTapSlop
} from '../entry/src/main/ets/core/TalkCapsuleState.ts';

test('classifyTalkDragZone maps release-send, slide-up-cancel, and slide-up-right-edit cleanly', () => {
  assert.equal(classifyTalkDragZone(0, 0), 'release-send');
  assert.equal(classifyTalkDragZone(100, -(TALK_LIFT_DISTANCE - 1)), 'release-send');
  assert.equal(classifyTalkDragZone(0, -TALK_LIFT_DISTANCE), 'slide-up-cancel');
  assert.equal(classifyTalkDragZone(-60, -80), 'slide-up-cancel');
  assert.equal(classifyTalkDragZone(TALK_EDIT_OFFSET - 1, -80), 'slide-up-cancel');
  assert.equal(classifyTalkDragZone(TALK_EDIT_OFFSET, -TALK_LIFT_DISTANCE), 'slide-up-right-edit');
  assert.equal(classifyTalkDragZone(120, -100), 'slide-up-right-edit');
  assert.equal(classifyTalkDragZone(Number.NaN, Number.POSITIVE_INFINITY), 'release-send');
});

test('withinTalkTapSlop and joinDictatedDraft handle edge cases accurately', () => {
  assert.equal(withinTalkTapSlop(0, 0), true);
  assert.equal(withinTalkTapSlop(TALK_TAP_SLOP, 0), true);
  assert.equal(withinTalkTapSlop(9, 10), true);
  assert.equal(withinTalkTapSlop(12, 12), false);

  assert.equal(joinDictatedDraft('', 'hello'), 'hello');
  assert.equal(joinDictatedDraft('Hi', 'there'), 'Hi there');
  assert.equal(joinDictatedDraft('Hi ', 'there'), 'Hi there');
  assert.equal(joinDictatedDraft('Hi', '   '), 'Hi');
  assert.equal(MAX_TALK_DRAFT_LENGTH, 100000);
  assert.equal(joinDictatedDraft('Hello', 'world!', 8), 'Hello wo');
  assert.equal(joinDictatedDraft('Hello', 'world!', 8).length, 8);
});

test('TalkCapsuleStateMachine drives idle -> holding -> canceling / edit_on_release / send / unavailable', () => {
  const sm = new TalkCapsuleStateMachine();
  assert.equal(sm.phase, 'idle');
  assert.equal(sm.toggleMode(), true);
  assert.equal(sm.modeOn, true);

  // Unavailable engine sets unavailable cleanly and blocks start
  assert.equal(sm.beginHold('existing', false, 'mic_denied'), false);
  assert.equal(sm.phase, 'unavailable');
  assert.equal(sm.unavailableReason, 'mic_denied');
  sm.clearUnavailable();
  assert.equal(sm.phase, 'idle');

  // Successful hold + streaming preview + release in place -> send
  assert.equal(sm.beginHold('Draft', true), true);
  const run1 = sm.runId;
  assert.equal(sm.phase, 'holding');
  assert.equal(sm.updatePreview('hello', run1), true);
  assert.equal(sm.updatePreview('stale', run1 - 1), false);
  assert.equal(sm.heard, 'hello');
  const sendOutcome = sm.releaseHold();
  assert.deepEqual(sendOutcome, { action: 'send', text: 'Draft hello', empty: false });
  assert.equal(sm.phase, 'idle');

  // Slide up -> canceling preserves prior draft untouched
  assert.equal(sm.beginHold('Keep me', true), true);
  sm.updatePreview('discard this');
  assert.equal(sm.moveHold(0, -80), 'slide-up-cancel');
  assert.equal(sm.phase, 'canceling');
  const cancelOutcome = sm.releaseHold();
  assert.deepEqual(cancelOutcome, { action: 'cancel', text: 'Keep me', empty: false });
  assert.equal(sm.phase, 'idle');

  // Slide up-right -> edit_on_release exits capsule mode and inserts into editor
  assert.equal(sm.beginHold('Check', true), true);
  sm.updatePreview('the logs');
  assert.equal(sm.moveHold(60, -80), 'slide-up-right-edit');
  assert.equal(sm.phase, 'edit_on_release');
  const editOutcome = sm.releaseHold();
  assert.deepEqual(editOutcome, { action: 'edit', text: 'Check the logs', empty: false });
  assert.equal(sm.modeOn, false);
  assert.equal(sm.phase, 'idle');

  // Abandoning mid-hold preserves recognized words
  sm.toggleMode();
  assert.equal(sm.beginHold('Start', true), true);
  sm.updatePreview('partial');
  assert.equal(sm.abandonHold(), 'Start partial');
  assert.equal(sm.phase, 'idle');
  assert.equal(sm.modeOn, false);

  // Abandoning while in slide-up-cancel never leaks heard speech into draft
  sm.toggleMode();
  assert.equal(sm.beginHold('Original', true), true);
  sm.updatePreview('should discard');
  assert.equal(sm.moveHold(0, -80), 'slide-up-cancel');
  assert.equal(sm.phase, 'canceling');
  assert.equal(sm.abandonHold('even latest'), 'Original');
  assert.equal(sm.phase, 'idle');
  assert.equal(sm.modeOn, true);
});

test('ComposerTalkCapsule.ets and Conversation.ets wire Talk Capsule selectors and NativeDictation', () => {
  const capsuleSrc = readFileSync(new URL('../entry/src/main/ets/components/ComposerTalkCapsule.ets', import.meta.url), 'utf8');
  const convSrc = readFileSync(new URL('../entry/src/main/ets/components/Conversation.ets', import.meta.url), 'utf8');
  const voiceHostSrc = readFileSync(new URL('../entry/src/main/ets/components/ConversationVoiceHost.ets', import.meta.url), 'utf8');
  assert.match(capsuleSrc, /id\('composer\.talk\.toggle'\)/);
  assert.match(capsuleSrc, /id\('composer\.talk\.capsule'\)/);
  assert.match(capsuleSrc, /id\('composer\.talk\.preview'\)/);
  assert.match(capsuleSrc, /heldOwner/);
  assert.match(capsuleSrc, /this\.dictation\.finish\(\)/);
  assert.match(capsuleSrc, /NativeDictation/);
  assert.match(capsuleSrc, /preview:\s*\(text:\s*string\)/);
  assert.match(convSrc, /ConversationTalkModeControl\(/);
  assert.match(convSrc, /ConversationTalkCapsuleStrip\(/);
  assert.match(convSrc, /canAdmission:\s*\(\):\s*boolean\s*=>\s*this\.admission\(\)/);
  assert.match(voiceHostSrc, /ComposerTalkModeButton\(/);
  assert.match(voiceHostSrc, /ComposerTalkCapsuleButton\(/);
  assert.match(voiceHostSrc, /ComposerTalkFloatingBubble\(/);
  assert.match(voiceHostSrc, /onSendText:[\s\S]{0,200}this\.coordinator\.talkMode = false/);
  assert.match(voiceHostSrc, /onAbandonText:[\s\S]{0,200}this\.canAdmission\(\)/);
});
