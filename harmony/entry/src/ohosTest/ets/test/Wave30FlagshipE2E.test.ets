import { describe, expect, it } from '@ohos/hypium';
import { preferences, relationalStore } from '@kit.ArkData';
import { util } from '@kit.ArkTS';
import { nativeTestContext } from './NativeContext';
import {
  hasCoreProjection,
  unwrapCoreRecentsPayload
} from '../../../main/ets/core/CoreProjections';
import {
  clearNativeCoreCaches,
  nativeCoreAvailable,
  nativeCoreContinuityAvailable,
  nativeCoreExportNames,
  registerNativeCoreContinuity,
  registerNativeCoreProjections
} from '../../../main/ets/platform/NativeCore';
import { CoreContinuityDriver } from '../../../main/ets/core/CoreContinuityDriver';
import {
  plainOpenFenceMarkdown,
  repairStreamingMarkdown,
  splitStreamChunks
} from '../../../main/ets/core/StreamMarkdown';
import {
  hasMarkdownCoreHooks,
  markdownInlineText,
  parseInlines,
  parseMarkdown
} from '../../../main/ets/core/Markdown';
import type { MarkdownInline } from '../../../main/ets/core/Markdown';
import {
  displayAnswerOption,
  projectQuestionAnswer,
  recommendedOptionTitle
} from '../../../main/ets/models/InteractionDecision';
import type { QuestionAnswerInput } from '../../../main/ets/models/InteractionDecision';
import {
  recordRecentConversation,
  selectShownRecentConversations
} from '../../../main/ets/models/AssistantRecentChats';
import { projectViewedImagesLine } from '../../../main/ets/core/MessageImageGallery';
import { projectCoreTaskIndex, projectCoreTurns } from '../../../main/ets/core/Domain';
import type { TranscriptItem } from '../../../main/ets/core/Domain';
import { DemoRepository } from '../../../main/ets/models/DemoRepository';
import { Wire } from '../../../main/ets/models/Wire';
import { HttpFailure } from '../../../main/ets/platform/HubTransport';
import { widgetSharedStore } from '../../../main/ets/platform/WidgetSharedStore';
import type { WidgetStoreMutation } from '../../../main/ets/platform/WidgetSharedStore';
import {
  BarrelToolSwitchState,
  PalmRejectionFilter,
  PenStrokeSession,
  classifyInputSource,
  isValidNativePrediction,
  mapNativeShapeType,
  normalizeEventTimestampMs,
  normalizePenPressure,
  predictNextPoint,
  recognizeInstantShape,
  shouldTriggerShapeHold,
  smoothStrokePoints
} from '../../../main/ets/core/PenkitStroke';
import type { PenSample, ShapePoint2D } from '../../../main/ets/core/PenkitStroke';
import {
  INSPECTOR_DETENT_BALANCED,
  INSPECTOR_DETENT_CODE,
  INSPECTOR_DETENT_COMPACT,
  applyInspectorDragWidth,
  canDetachCodePane,
  clampInspectorWidth,
  classifyInspectorDetent,
  computeInspectorWidthBounds,
  createDefaultWorkstationLayout,
  deserializeWorkstationLayout,
  detectCrossedInspectorDetent,
  findNearestInspectorDetent,
  resolveInspectorWidth,
  serializeWorkstationLayout,
  snapInspectorWidthOnRelease,
  toggleInspectorMaximize
} from '../../../main/ets/core/WorkstationLayout';
import {
  computeBatchEligibility,
  computeTodoRescheduleDue,
  enterBatchSelection,
  exitBatchSelection,
  isBatchItemSelected,
  reconcileBatchSelection,
  selectAllBatchItems,
  toggleBatchItem
} from '../../../main/ets/core/BatchSelection';
import type { BatchDomainItemMeta } from '../../../main/ets/core/BatchSelection';
import {
  computeOnboardingReadiness,
  defaultOnboardingPersistence,
  parseOnboardingPersistence,
  resolveHubReadinessMachineName,
  selectShellNeedsYouItems,
  serializeOnboardingPersistence,
  shouldDockChecklistSideBySide
} from '../../../main/ets/core/OnboardingReadiness';
import type {
  OnboardingReadinessSnapshot,
  ShellNeedsYouInputItem
} from '../../../main/ets/core/OnboardingReadiness';
import {
  canSubmitAllApprovalSteps,
  computeHorizontalEdgeFade,
  computePixelGridOpacities,
  computeShimmerPhase,
  computeSurfaceCraft,
  formatLiveElapsedTenths,
  formatOdometerStep,
  isDeliberateTap,
  resolveCollectionVisualState,
  setApprovalCustomText,
  smoothstep,
  smoothstepScrimStops,
  toggleApprovalChoice
} from '../../../main/ets/core/VisualCraft';
import type {
  ApprovalStepperAnswers,
  ApprovalStepperQuestion
} from '../../../main/ets/core/VisualCraft';
import {
  NativeMemoryOptimizer,
  filterValidEvictableFiles,
  isValidEvictableFileName
} from '../../../main/ets/platform/NativeMemoryOptimizer';

function makePenSample(
  x: number,
  y: number,
  timestampMs: number,
  source: 'pen' | 'finger' = 'pen',
  pressure: number = 0.65,
  contactArea: number = 4,
  touchId: number = 1
): PenSample {
  return {
    x: x,
    y: y,
    timestampMs: timestampMs,
    pressure: pressure,
    tiltX: 12,
    tiltY: 8,
    source: source,
    contactArea: contactArea,
    touchId: touchId
  };
}

export default function wave30FlagshipE2ETests(): void {
  describe('Wave30FlagshipE2ETest', (): void => {
    it('verifies_native_core_projections_bridge_and_cache_lifecycle', 0, async (): Promise<void> => {
      const exportsFound = registerNativeCoreProjections();
      expect(nativeCoreAvailable()).assertTrue();
      expect(registerNativeCoreContinuity()).assertTrue();
      expect(nativeCoreContinuityAvailable()).assertTrue();
      expect(exportsFound.length >= 11).assertTrue();
      const names = nativeCoreExportNames();
      const expectedHooks: string[] = [
        'coreProjectSort',
        'coreProjectAgentViews',
        'coreProjectAnswer',
        'coreDisplayAnswer',
        'coreProjectStreamChunks',
        'coreProjectStreamRepair',
        'coreProjectPlainOpenFence',
        'coreProjectViewedImages',
        'coreProjectRecents',
        'coreProjectTaskIndex',
        'coreProjectTurns',
        'coreProjectMarkdown'
      ];
      for (let i = 0; i < expectedHooks.length; i++) {
        expect(names.includes(expectedHooks[i])).assertTrue();
      }
      expect(hasCoreProjection('coreProjectSort')).assertTrue();
      expect(hasCoreProjection('coreProjectStreamChunks')).assertTrue();
      expect(hasCoreProjection('coreProjectRecents')).assertTrue();
      expect(hasCoreProjection('coreProjectTurns')).assertTrue();
      expect(hasCoreProjection('coreProjectMarkdown')).assertTrue();
      expect(hasMarkdownCoreHooks()).assertTrue();

      const mdBlocks = parseMarkdown('14~16 ms 与 ~~旧实现~~ 对比\n\n| 列A | 列B |\n|---|---|\n| 1 | `code` |\n\n```mermaid\nflowchart TD\nA-->B\n```');
      expect(mdBlocks.length).assertEqual(3);
      expect(mdBlocks[0].kind).assertEqual('paragraph');
      expect(mdBlocks[0].inlines.some((node: MarkdownInline): boolean =>
        node.kind === 'strikethrough' && markdownInlineText(node.children) === '旧实现')).assertTrue();
      expect(markdownInlineText(mdBlocks[0].inlines).includes('14~16 ms')).assertTrue();
      expect(mdBlocks[1].kind).assertEqual('table');
      expect(mdBlocks[1].rows.length).assertEqual(2);
      expect(mdBlocks[1].rows[0].header).assertTrue();
      expect(mdBlocks[2].kind).assertEqual('code');
      expect(mdBlocks[2].language).assertEqual('mermaid');

      const mdInlines = parseInlines('~~del~~ and ~14-16');
      expect(mdInlines.some((node: MarkdownInline): boolean =>
        node.kind === 'strikethrough' && markdownInlineText(node.children) === 'del')).assertTrue();
      expect(markdownInlineText(mdInlines).includes('~14-16')).assertTrue();

      const okRecents = unwrapCoreRecentsPayload('{"Ok":{"after":["s:m1/a"]}}');
      expect(okRecents !== undefined).assertTrue();
      expect(unwrapCoreRecentsPayload('{"Err":"bad_payload"}') === undefined).assertTrue();
      const directRecents = unwrapCoreRecentsPayload('{"shown":["s:m1/a"]}');
      expect(directRecents !== undefined).assertTrue();

      const split = splitStreamChunks('## Wave 30\n\nParagraph ready.\n\n```ts\nconst ok = true;\n```\n\nActive tail');
      expect(split.done.length >= 2).assertTrue();
      expect(split.tail).assertEqual('Active tail');

      const repaired = repairStreamingMarkdown('```ts\nconst pending = 42');
      expect(repaired.repaired.length > 0).assertTrue();
      expect(repaired.repaired.endsWith('```')).assertTrue();

      const plainFence = plainOpenFenceMarkdown('Diagram:\n```mermaid\nflowchart TD\nA-->B', ['mermaid']);
      expect(plainFence.includes('```mermaid')).assertFalse();

      const disp = displayAnswerOption('Approve rollout (Recommended)');
      expect(disp.text).assertEqual('Approve rollout');
      expect(disp.recommended).assertTrue();
      expect(recommendedOptionTitle('Approve rollout (Recommended)')).assertEqual('Approve rollout');

      const answerInput: QuestionAnswerInput = {
        interaction: {
          kind: 'question',
          questions: [
            {
              question: 'Target release channel?',
              multi_select: false,
              options: [{ label: 'Stable (Recommended)' }, { label: 'Canary' }]
            }
          ]
        },
        operation: {
          action: 'pick_option',
          page: 0,
          picks: {},
          other: {},
          sending: false,
          option_index: 0
        }
      };
      const answerProj = projectQuestionAnswer(answerInput);
      expect(answerProj !== undefined && answerProj.allowed && answerProj.resolution !== null).assertTrue();

      const recents = recordRecentConversation(['s:m1/a'], 's:m2/b');
      expect(recents[0]).assertEqual('s:m2/b');
      const shown = selectShownRecentConversations(recents, 's:m2/b', recents, 4);
      expect(shown.length >= 1).assertTrue();

      const items: TranscriptItem[] = [
        { id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'Verify build artifacts', ts: '2026-12-04T00:00:00Z' },
        {
          id: '2#0',
          seq: 2,
          role: 'assistant',
          kind: 'tool_use',
          tool_use_id: 'tu-read-1',
          tool_name: 'Read',
          tool_input: { file_path: '/workspace/proof.png' },
          ts: '2026-12-04T00:00:01Z'
        },
        {
          id: '3#0',
          seq: 3,
          role: 'user',
          kind: 'tool_result',
          tool_use_id: 'tu-read-1',
          text: 'ok',
          ts: '2026-12-04T00:00:02Z'
        },
        { id: '4#0', seq: 4, role: 'assistant', kind: 'text', text: 'Artifacts verified.', ts: '2026-12-04T00:00:03Z' }
      ];
      const turns = projectCoreTurns(items);
      expect(turns.length >= 1).assertTrue();
      const viewed = projectViewedImagesLine(items);
      expect(viewed !== undefined).assertTrue();
      const taskIndex = projectCoreTaskIndex(items);
      expect(taskIndex !== undefined).assertTrue();

      clearNativeCoreCaches();
      expect(hasCoreProjection('coreProjectSort')).assertTrue();

      const continuityDriver = new CoreContinuityDriver('m-wave33a/s-wave33a');
      try {
        await continuityDriver.openChat(null);
        expect(continuityDriver.usesRustCore).assertTrue();
        await continuityDriver.latest({
          items: [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'wave33a' }],
          history: 'h-w33a',
          toSeq: 1,
          backlog: true,
          hasMore: false
        });
        expect(continuityDriver.covered).assertEqual(1);
        expect(continuityDriver.items.length).assertEqual(1);
        expect(continuityDriver.items[0].text).assertEqual('wave33a');
      } finally {
        continuityDriver.close();
        expect(continuityDriver.closed).assertTrue();
      }
    });

    it('verifies_demo_repository_wave26_to_30_api_routes_end_to_end', 0, async (): Promise<void> => {
      const repo = new DemoRepository();

      // 1. /assistant/notifications + ack
      const notifResp = await repo.call('/api/v1/assistant/notifications', 'GET');
      const notifications = Wire.rows(notifResp, 'notifications');
      expect(notifications.length > 0).assertTrue();
      const firstNotifId = Wire.text(notifications[0], 'id');
      expect(firstNotifId.length > 0).assertTrue();
      const ackBody: Record<string, Object> = { 'state': 'handled' };
      const ackResp = await repo.call('/api/v1/assistant/notifications/' + encodeURIComponent(firstNotifId) + '/ack', 'POST', ackBody);
      expect(Wire.text(Wire.object(Wire.object(ackResp, 'notification'), 'ack'), 'state')).assertEqual('handled');

      // 2. /todos/accept-verifications (main conversation succeeds; non-main rejects 403)
      const acceptItem1: Record<string, Object> = { 'todo_id': 'demo-todo-release', 'asked_at': '' };
      const acceptItem2: Record<string, Object> = { 'todo_id': 'demo-todo-docs', 'asked_at': '' };
      const acceptBody: Record<string, Object> = {
        'conversation': 'demo-main',
        'items': [acceptItem1, acceptItem2]
      };
      const acceptResp = await repo.call('/api/v1/tasks/accept-verifications', 'POST', acceptBody);
      expect(Wire.number(acceptResp, 'accepted')).assertEqual(1);
      expect(Wire.number(acceptResp, 'skipped')).assertEqual(1);
      expect(Wire.number(acceptResp, 'failed')).assertEqual(0);
      let nonMainRejected = false;
      try {
        const badBody: Record<string, Object> = { 'conversation': 'demo-recent-review', 'items': [acceptItem1] };
        await repo.call('/api/v1/tasks/accept-verifications', 'POST', badBody);
      } catch (err) {
        const failure = err as HttpFailure;
        nonMainRejected = failure.status === 403 && failure.code === 'not_main_conversation';
      }
      expect(nonMainRejected).assertTrue();

      // 3. /translate/message (sync + streaming)
      const trSyncBody: Record<string, Object> = {
        'text': 'Release verification checks are green.',
        'target': 'zh-Hans',
        'stream': false
      };
      const trSyncResp = await repo.call('/api/v1/translate/message', 'POST', trSyncBody);
      expect(Wire.text(trSyncResp, 'text').length > 0).assertTrue();

      const trStreamBody: Record<string, Object> = {
        'text': 'First paragraph.\n\nSecond paragraph.',
        'target': 'zh-Hans',
        'stream': true
      };
      const trStreamStart = await repo.call('/api/v1/translate/message', 'POST', trStreamBody);
      const trJobId = Wire.text(trStreamStart, 'id');
      expect(trJobId.length > 0).assertTrue();
      const trPollBody: Record<string, Object> = { 'id': trJobId, 'after': Wire.number(trStreamStart, 'next', 0) };
      const trPoll = await repo.call('/api/v1/translate/message', 'POST', trPollBody);
      expect(Wire.rows(trPoll, 'events').length > 0).assertTrue();

      // 4. /assistant/tasks/cron + scheduled task creation + forbidden field guard
      const cronResp = await repo.call('/api/v1/assistant/tasks/cron?cron=0%209%20*%20*%201-5', 'GET');
      expect(Wire.text(cronResp, 'cron')).assertEqual('0 9 * * 1-5');
      expect(Wire.text(cronResp, 'text').length > 0).assertTrue();
      expect(Wire.strings(cronResp, 'next_runs').length).assertEqual(5);
      const createTaskBody: Record<string, Object> = {
        'title': 'Weekday release digest',
        'prompt': 'Summarize pending checks',
        'repeat': 'cron',
        'cron': '0 9 * * 1-5',
        'enabled': true
      };
      const createdTask = await repo.call('/api/v1/assistant/tasks', 'POST', createTaskBody);
      expect(Wire.text(Wire.object(createdTask, 'task'), 'repeat')).assertEqual('cron');

      // 5. /modules/task-workspace/board + /reorganize
      const boardResp = await repo.call('/api/v1/modules/task-workspace/board', 'GET');
      expect(Wire.rows(boardResp, 'status_groups').length >= 6).assertTrue();
      expect(Wire.rows(boardResp, 'direction_groups').length >= 1).assertTrue();
      const reorgBody: Record<string, Object> = {
        'ids': ['demo-todo-docs'],
        'direction_id': 'demo-recent-review'
      };
      const reorgResp = await repo.call('/api/v1/modules/task-workspace/reorganize', 'POST', reorgBody);
      expect(Wire.number(reorgResp, 'updated')).assertEqual(1);
      expect(Wire.text(reorgResp, 'direction_id')).assertEqual('demo-recent-review');

      // 6. /assistant/integrations (catalog + detail)
      const integResp = await repo.call('/api/v1/assistant/integrations', 'GET');
      const integItems = Wire.rows(integResp, 'items');
      expect(integItems.length > 0).assertTrue();
      expect(Wire.number(Wire.object(integResp, 'counts'), 'all')).assertEqual(integItems.length);
      const firstRef = Wire.object(integItems[0], 'ref');
      const firstKind = Wire.text(firstRef, 'kind');
      const firstId = Wire.text(firstRef, 'id');
      expect(firstKind.length > 0 && firstId.length > 0).assertTrue();
      const integDetail = await repo.call('/api/v1/assistant/integrations/' + encodeURIComponent(firstKind) + '/' + encodeURIComponent(firstId), 'GET');
      expect(Wire.text(Wire.object(integDetail, 'item'), 'name').length > 0).assertTrue();
      expect(Wire.rows(integDetail, 'sections').length > 0).assertTrue();

      // 7. /inbox/folders (GET + PUT)
      const foldersBefore = await repo.call('/api/v1/inbox/folders', 'GET');
      expect(Array.isArray(foldersBefore['folders'])).assertTrue();
      const foldersUpdateBody: Record<string, Object> = {
        'enabled': true,
        'rules': 'release => Release/Ops'
      };
      const foldersAfter = await repo.call('/api/v1/inbox/folders', 'PUT', foldersUpdateBody);
      expect(Wire.bool(foldersAfter, 'enabled')).assertTrue();
      expect(Wire.text(foldersAfter, 'rules')).assertEqual('release => Release/Ops');

      // 8. /machines/.../claude/.../takeover (GET + 409 confirm_stop + POST commit + 409 replay) + /fork
      const takeoverPlan = await repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover', 'GET');
      const takeoverToken = Wire.text(takeoverPlan, 'token');
      expect(Wire.bool(takeoverPlan, 'can_resume')).assertTrue();
      expect(takeoverToken.length > 0).assertTrue();

      let confirmRequired = false;
      try {
        const unconfirmed: Record<string, Object> = { 'token': takeoverToken, 'confirm_stop': false };
        await repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover', 'POST', unconfirmed);
      } catch (err) {
        const failure = err as HttpFailure;
        confirmRequired = failure.status === 409 && failure.code === 'claude_takeover_confirmation_required';
      }
      expect(confirmRequired).assertTrue();

      const confirmBody: Record<string, Object> = { 'token': takeoverToken, 'confirm_stop': true };
      const committed = await repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover', 'POST', confirmBody);
      expect(Wire.bool(Wire.object(committed, 'session'), 'read_only')).assertFalse();

      let expiredReplay = false;
      try {
        await repo.call('/api/v1/machines/demo-mac/claude/demo-agent-review/takeover', 'POST', confirmBody);
      } catch (err) {
        const failure = err as HttpFailure;
        expiredReplay = failure.status === 409 && failure.code === 'claude_takeover_expired';
      }
      expect(expiredReplay).assertTrue();

      const forkResp = await repo.call('/api/v1/sessions/demo-mac/demo-agent-review/fork', 'POST', {});
      expect(Wire.text(forkResp, 'session_id').startsWith('demo-fork-')).assertTrue();

      // 9. /machines/.../code-intel/status + /symbols
      const ciStatus = await repo.call('/api/v1/machines/demo-mac/code-intel/status', 'GET');
      expect(Wire.bool(ciStatus, 'available')).assertTrue();
      expect(Wire.strings(ciStatus, 'capabilities').includes('definition')).assertTrue();
      expect(Wire.rows(ciStatus, 'languages').length >= 2).assertTrue();
      const ciSymbolsBody: Record<string, Object> = { 'path': '/demo/ReleaseDesk/README.md' };
      const ciSymbols = await repo.call('/api/v1/machines/demo-mac/code-intel/symbols', 'POST', ciSymbolsBody);
      expect(Wire.rows(ciSymbols, 'symbols').length >= 1).assertTrue();
    });

    it('verifies_widget_shared_store_sqlite_wal_roundtrip_and_cleanup', 0, async (): Promise<void> => {
      const context = nativeTestContext();
      const suffix = util.generateRandomUUID();
      const dbName = 'wave30_widget_e2e_' + suffix + '.db';
      const prefsName = 'wave30_widget_prefs_' + suffix;
      try {
        const initialEntries: Record<string, string> = {
          'snapshot.agents': '{"working":1,"needsYou":2}',
          'snapshot.todos': '{"open":3,"dueToday":1}'
        };
        await widgetSharedStore.putMany(context, initialEntries, prefsName, dbName);

        const gotAgents = await widgetSharedStore.get(context, 'snapshot.agents', prefsName, dbName);
        expect(gotAgents).assertEqual('{"working":1,"needsYou":2}');

        const batch = await widgetSharedStore.getMany(context, ['snapshot.agents', 'snapshot.todos', 'missing.key'], prefsName, dbName);
        expect(batch['snapshot.todos']).assertEqual('{"open":3,"dueToday":1}');
        expect(batch['missing.key']).assertEqual('');

        const updatedCount = await widgetSharedStore.update<number>(
          context,
          ['snapshot.todos'],
          (current: Record<string, string>): WidgetStoreMutation<number> => {
            expect(current['snapshot.todos']).assertEqual('{"open":3,"dueToday":1}');
            const writes: Record<string, string> = {
              'snapshot.todos': '{"open":2,"dueToday":0}',
              'queue.toggles': '["demo-todo-release"]'
            };
            return { writes: writes, result: 2 };
          },
          prefsName,
          dbName
        );
        expect(updatedCount).assertEqual(2);
        expect(await widgetSharedStore.get(context, 'snapshot.todos', prefsName, dbName)).assertEqual('{"open":2,"dueToday":0}');
        expect(await widgetSharedStore.get(context, 'queue.toggles', prefsName, dbName)).assertEqual('["demo-todo-release"]');

        const mirrorVal = widgetSharedStore.readSyncMirror(context, 'snapshot.todos', prefsName);
        expect(mirrorVal).assertEqual('{"open":2,"dueToday":0}');
      } finally {
        widgetSharedStore.resetForTests();
        try { await relationalStore.deleteRdbStore(context, dbName); } catch (_) {}
        try { await preferences.deletePreferences(context, prefsName); } catch (_) {}
      }
    });

    it('verifies_penkit_stroke_smoothing_palm_rejection_shapes_and_barrel_toggle', 0, (): void => {
      expect(classifyInputSource(2)).assertEqual('pen');
      expect(classifyInputSource(1)).assertEqual('finger');
      expect(classifyInputSource(3)).assertEqual('mouse');
      expect(normalizePenPressure(32768, 'pen') > 0.45).assertTrue();
      expect(normalizeEventTimestampMs(12_500_000_000, 999)).assertEqual(12500);
      expect(isValidNativePrediction({ x: 0, y: 0 }, { x: 100, y: 100 })).assertFalse();
      expect(isValidNativePrediction({ x: 112, y: 106 }, { x: 100, y: 100 })).assertTrue();

      // Palm rejection: stylus lock, large palm contact area, stylus-only mode
      const filter = new PalmRejectionFilter(false, 24, 900);
      const penDecision = filter.evaluate(makePenSample(10, 10, 1000, 'pen', 0.7, 3, 1));
      expect(penDecision.accept).assertTrue();
      expect(penDecision.reason).assertEqual('stylus');
      expect(filter.stylusDetected).assertTrue();

      const lockedFinger = filter.evaluate(makePenSample(40, 40, 1400, 'finger', 0.5, 8, 2));
      expect(lockedFinger.accept).assertFalse();
      expect(lockedFinger.reason).assertEqual('active_stylus_lock');

      const palmTouch = filter.evaluate(makePenSample(40, 40, 2500, 'finger', 0.5, 36, 3));
      expect(palmTouch.accept).assertFalse();
      expect(palmTouch.reason).assertEqual('palm_area');

      const cleanFinger = filter.evaluate(makePenSample(50, 50, 2600, 'finger', 0.5, 8, 4));
      expect(cleanFinger.accept).assertTrue();
      expect(cleanFinger.reason).assertEqual('finger_allowed');

      filter.stylusOnlyMode = true;
      const blockedFinger = filter.evaluate(makePenSample(60, 60, 4000, 'finger', 0.5, 8, 5));
      expect(blockedFinger.accept).assertFalse();
      expect(blockedFinger.reason).assertEqual('stylus_only_finger');

      // Stroke smoothing + incremental session + prediction
      const rawStroke: PenSample[] = [
        makePenSample(10, 20, 1000, 'pen', 0.4),
        makePenSample(30, 22, 1016, 'pen', 0.6),
        makePenSample(55, 21, 1032, 'pen', 0.8),
        makePenSample(80, 20, 1048, 'pen', 0.7),
        makePenSample(110, 20, 1064, 'pen', 0.6)
      ];
      const smoothed = smoothStrokePoints(rawStroke);
      expect(smoothed.length).assertEqual(rawStroke.length);
      expect(smoothed[0].x).assertEqual(10);
      expect(smoothed[smoothed.length - 1].x).assertEqual(110);

      const predicted = predictNextPoint(rawStroke, 12);
      expect(predicted !== undefined && predicted.x > 110).assertTrue();

      const session = new PenStrokeSession();
      session.begin(rawStroke[0]);
      for (let i = 1; i < rawStroke.length; i++) {
        session.push(rawStroke[i]);
      }
      expect(session.isActive).assertTrue();
      expect(session.smoothedPoints.length >= 4).assertTrue();
      expect(session.holdDurationMs(1550) >= 420).assertTrue();

      // Shape recognition: line, arrow, rectangle, circle/ellipse
      const linePts: ShapePoint2D[] = [
        { x: 0, y: 0 }, { x: 25, y: 1 }, { x: 50, y: 0 }, { x: 75, y: -1 }, { x: 100, y: 0 }, { x: 130, y: 0 }
      ];
      expect(shouldTriggerShapeHold(linePts, 500)).assertTrue();
      const lineShape = recognizeInstantShape(linePts);
      expect(lineShape !== undefined && lineShape.kind === 'line').assertTrue();

      const arrowPts: ShapePoint2D[] = [
        { x: 0, y: 50 }, { x: 40, y: 50 }, { x: 80, y: 50 }, { x: 120, y: 50 }, { x: 102, y: 36 }, { x: 96, y: 30 }
      ];
      const arrowShape = recognizeInstantShape(arrowPts);
      expect(arrowShape !== undefined && arrowShape.kind === 'arrow').assertTrue();

      const rectPts: ShapePoint2D[] = [
        { x: 0, y: 0 }, { x: 50, y: 0 }, { x: 100, y: 0 },
        { x: 100, y: 40 }, { x: 100, y: 80 },
        { x: 50, y: 80 }, { x: 0, y: 80 },
        { x: 0, y: 40 }, { x: 2, y: 2 }
      ];
      const rectShape = recognizeInstantShape(rectPts);
      expect(rectShape !== undefined && rectShape.kind === 'rectangle').assertTrue();

      const circlePts: ShapePoint2D[] = [];
      for (let i = 0; i <= 24; i++) {
        const theta = (Math.PI * 2 * i) / 24;
        circlePts.push({ x: 100 + 50 * Math.cos(theta), y: 100 + 50 * Math.sin(theta) });
      }
      const circleShape = recognizeInstantShape(circlePts);
      expect(circleShape !== undefined && circleShape.kind === 'ellipse').assertTrue();
      expect(mapNativeShapeType(1)).assertEqual('line');
      expect(mapNativeShapeType(2)).assertEqual('ellipse');
      expect(mapNativeShapeType(6)).assertEqual('rectangle');
      expect(mapNativeShapeType(15)).assertEqual('arrow');

      // Barrel double-tap toggle + debounce
      const barrel = new BarrelToolSwitchState('pen', 220);
      barrel.syncExternalTool('arrow');
      const firstTap = barrel.handleDoubleTap(1000);
      expect(firstTap.switched).assertTrue();
      expect(firstTap.nextMode).assertEqual('eraser');
      expect(firstTap.nextTool).assertEqual('eraser');

      const debounced = barrel.handleDoubleTap(1100);
      expect(debounced.switched).assertFalse();
      expect(debounced.nextMode).assertEqual('eraser');

      const secondTap = barrel.handleDoubleTap(1350);
      expect(secondTap.switched).assertTrue();
      expect(secondTap.nextMode).assertEqual('pen');
      expect(secondTap.nextTool).assertEqual('arrow');
    });

    it('verifies_workstation_layout_batch_selection_onboarding_visual_craft_and_memory_guards', 0, (): void => {
      // 1. WorkstationLayout (detents, clamping, maximize/restore, serialization)
      const bounds = computeInspectorWidthBounds(1280, 280, 320);
      expect(bounds.minWidth).assertEqual(240);
      expect(bounds.maxWidth).assertEqual(640);
      expect(clampInspectorWidth(120, 1280, 280)).assertEqual(240);
      expect(clampInspectorWidth(900, 1280, 280)).assertEqual(640);
      expect(findNearestInspectorDetent(312)).assertEqual(INSPECTOR_DETENT_BALANCED);
      expect(detectCrossedInspectorDetent(305, 330, bounds)).assertEqual(INSPECTOR_DETENT_BALANCED);
      expect(snapInspectorWidthOnRelease(430, 1280, 280)).assertEqual(INSPECTOR_DETENT_CODE);
      expect(classifyInspectorDetent(INSPECTOR_DETENT_COMPACT)).assertEqual('compact');
      expect(canDetachCodePane('trifold_unfolded', 'xl', 1060)).assertTrue();
      expect(canDetachCodePane('cover', 'sm', 360)).assertFalse();

      let layoutState = createDefaultWorkstationLayout();
      layoutState = applyInspectorDragWidth(layoutState, 'trifold_unfolded', 360, 1280, 280);
      const maxRes = toggleInspectorMaximize(layoutState, 'trifold_unfolded', 360, 1280, 280);
      expect(maxRes.maximized).assertTrue();
      expect(maxRes.width).assertEqual(640);
      const restoreRes = toggleInspectorMaximize(maxRes.state, 'trifold_unfolded', maxRes.width, 1280, 280);
      expect(restoreRes.maximized).assertFalse();
      expect(restoreRes.width).assertEqual(360);
      const roundTripped = deserializeWorkstationLayout(serializeWorkstationLayout(restoreRes.state));
      expect(resolveInspectorWidth(roundTripped, 'trifold_unfolded', 320, 1280, 280)).assertEqual(360);

      // 2. BatchSelection (range select, reconcile, eligibility)
      const orderedIds: string[] = ['row-1', 'row-2', 'row-3', 'row-4', 'row-5'];
      let sel = enterBatchSelection('row-2');
      sel = toggleBatchItem(sel, 'row-4', orderedIds, true);
      expect(sel.selectedIds.length).assertEqual(3);
      expect(isBatchItemSelected(sel, 'row-2')).assertTrue();
      expect(isBatchItemSelected(sel, 'row-3')).assertTrue();
      expect(isBatchItemSelected(sel, 'row-4')).assertTrue();
      const reconciled = reconcileBatchSelection(sel, ['row-1', 'row-3', 'row-4']);
      expect(reconciled.selectedIds.length).assertEqual(2);
      const allSel = selectAllBatchItems(orderedIds);
      expect(allSel.selectedIds.length).assertEqual(5);
      const meta: BatchDomainItemMeta[] = [
        { id: 'row-2', done: false, unread: true, canArchive: true, canReschedule: true },
        { id: 'row-3', done: true, unread: false, canArchive: true, canReschedule: true },
        { id: 'row-4', done: false, unread: false, canArchive: false, canReschedule: true }
      ];
      const inboxElig = computeBatchEligibility('inbox', sel.selectedIds, meta);
      expect(inboxElig.canMerge).assertTrue();
      expect(inboxElig.canMarkDone).assertTrue();
      expect(inboxElig.canReopen).assertTrue();
      const todoDue = computeTodoRescheduleDue('next_week', new Date(2026, 11, 4));
      expect(todoDue.day).assertEqual('2026-12-11');
      expect(exitBatchSelection().active).assertFalse();

      // 3. OnboardingReadiness + ShellNeedsYou
      const incompleteSnap: OnboardingReadinessSnapshot = {
        connected: true,
        demo: false,
        profileId: 'hub-1',
        onlineMachineCount: 0,
        totalMachineCount: 1,
        firstMachineName: 'Studio Mac',
        alertsEnabled: false,
        pushRegistered: false,
        conversationCount: 1,
        sessionCount: 0,
        hasSentMessage: false
      };
      const readiness = computeOnboardingReadiness(incompleteSnap, defaultOnboardingPersistence());
      expect(readiness.showHomeCard).assertTrue();
      expect(readiness.blockingRemainingCount).assertEqual(1);
      expect(readiness.primaryNextStep !== null && readiness.primaryNextStep.id === 'computer_online').assertTrue();
      expect(shouldDockChecklistSideBySide(720, 'dual_unfolded', readiness.showHomeCard)).assertTrue();
      expect(resolveHubReadinessMachineName('m1', 'm1', 'Studio Mac')).assertEqual('Studio Mac');
      const persRoundTrip = parseOnboardingPersistence(serializeOnboardingPersistence({
        dismissed: true,
        completedAt: 1700000000,
        acknowledgedNotificationStep: true
      }));
      expect(persRoundTrip.dismissed).assertTrue();
      expect(persRoundTrip.acknowledgedNotificationStep).assertTrue();

      const agentNeeds: ShellNeedsYouInputItem[] = [
        { id: 'a1', kind: 'agent', title: 'Review checks', summary: 'Plan waiting', updatedAtMs: 2000 },
        { id: 'a2', kind: 'agent', title: 'Muted agent', summary: 'Quiet', updatedAtMs: 3000, muted: true }
      ];
      const inboxNeeds: ShellNeedsYouInputItem[] = [
        { id: 'i1', kind: 'inbox', title: 'Release sign-off', summary: 'Action required', updatedAtMs: 1500, triage: 'action' }
      ];
      const needsYou = selectShellNeedsYouItems(agentNeeds, inboxNeeds, 3, false);
      expect(needsYou.totalCount).assertEqual(2);
      expect(needsYou.visible[0].id).assertEqual('a1');

      // 4. VisualCraft (smoothstep, EdgeFade, dual shadows, PixelLoader, ApprovalStepper)
      expect(smoothstep(0)).assertEqual(0);
      expect(smoothstep(0.5)).assertEqual(0.5);
      expect(smoothstep(1)).assertEqual(1);
      const stops = smoothstepScrimStops(0.2, 8, true);
      expect(stops.length).assertEqual(10);
      expect(stops[0].alpha).assertEqual(1);
      expect(stops[stops.length - 1].alpha).assertEqual(0);

      const fade = computeHorizontalEdgeFade(40, 800, 360, 24);
      expect(fade.showLeading).assertTrue();
      expect(fade.showTrailing).assertTrue();
      expect(fade.fadeFraction <= 0.25).assertTrue();

      const beautifulSpec = computeSurfaceCraft('beautiful', false, 'card');
      expect(beautifulSpec.hasDualShadow).assertTrue();
      expect(beautifulSpec.hasSpecularTopRim).assertTrue();
      const larkSpec = computeSurfaceCraft('lark', false, 'card');
      expect(larkSpec.hasDualShadow).assertFalse();

      expect(computeShimmerPhase(350, 1400, true).animated).assertFalse();
      expect(computePixelGridOpacities('orbit', 0.4, false).length).assertEqual(9);
      expect(formatLiveElapsedTenths(65400)).assertEqual('1m 5.4s');
      expect(formatOdometerStep(1, 3, 0).direction).assertEqual('up');
      expect(isDeliberateTap(4, false, 300)).assertTrue();
      expect(isDeliberateTap(14, false, 300)).assertFalse();

      const q1: ApprovalStepperQuestion = {
        key: 'q1',
        prompt: 'Choose deploy mode',
        multiSelect: false,
        choices: [{ key: 'c1', label: 'Canary' }, { key: 'c2', label: 'Full' }],
        allowsCustom: true
      };
      const q2: ApprovalStepperQuestion = {
        key: 'q2',
        prompt: 'Notes',
        multiSelect: false,
        choices: [{ key: 'n1', label: 'None' }],
        allowsCustom: true
      };
      let answers: ApprovalStepperAnswers = { picks: {}, custom: {} };
      answers = toggleApprovalChoice(answers, q1, 'Canary');
      expect(canSubmitAllApprovalSteps([q1, q2], answers)).assertFalse();
      answers = setApprovalCustomText(answers, q2, 'Ship after tri-device E2E');
      expect(canSubmitAllApprovalSteps([q1, q2], answers)).assertTrue();
      expect(resolveCollectionVisualState(true, 0, false, false)).assertEqual('skeleton');
      expect(resolveCollectionVisualState(false, 0, true, false)).assertEqual('empty_search');

      // 5. NativeMemoryOptimizer guards
      expect(isValidEvictableFileName('libpersona_core_ohos.so')).assertTrue();
      expect(isValidEvictableFileName('entry.hap')).assertTrue();
      expect(isValidEvictableFileName('../evil.so')).assertFalse();
      expect(isValidEvictableFileName('notes.txt')).assertFalse();
      const filteredFiles = filterValidEvictableFiles(['libpersona_core_ohos.so', 'bad.txt', 'libpersona_core_ohos.so', 'entry.hsp']);
      expect(filteredFiles.length).assertEqual(2);

      let evictedFileCalls = 0;
      let evictedModuleCalls = 0;
      const opt = new NativeMemoryOptimizer(
        {
          canUseCapability: (): boolean => true,
          evictFilePages: async (): Promise<void> => { evictedFileCalls++; },
          evictModuleFilePages: async (): Promise<void> => { evictedModuleCalls++; }
        },
        ['libpersona_core_ohos.so', 'invalid.json'],
        ['entry']
      );
      let listenerHits = 0;
      const unsub = opt.addTrimListener((_lvl: number): void => { listenerHits++; });
      const modReport = opt.handleMemoryLevel(0);
      expect(modReport.trimListenersInvoked).assertEqual(1);
      expect(modReport.evictedFiles.length).assertEqual(0);
      const lowReport = opt.handleMemoryLevel(1);
      expect(lowReport.evictedFiles.length).assertEqual(1);
      expect(lowReport.evictedModules.length).assertEqual(0);
      const critReport = opt.handleMemoryLevel(2);
      expect(critReport.evictedFiles.length).assertEqual(1);
      expect(critReport.evictedModules.length).assertEqual(1);
      expect(listenerHits).assertEqual(3);
      expect(evictedFileCalls).assertEqual(2);
      expect(evictedModuleCalls).assertEqual(1);
      unsub();
      opt.dispose();
      const afterDispose = opt.handleMemoryLevel(2);
      expect(afterDispose.trimListenersInvoked).assertEqual(0);

      const unsupportedOpt = new NativeMemoryOptimizer({
        canUseCapability: (): boolean => false,
        evictFilePages: async (): Promise<void> => { evictedFileCalls++; },
        evictModuleFilePages: async (): Promise<void> => { evictedModuleCalls++; }
      });
      const unsupReport = unsupportedOpt.handleMemoryLevel(2);
      expect(unsupReport.capabilitySupported).assertFalse();
      expect(unsupReport.evictedFiles.length).assertEqual(0);
      expect(unsupReport.evictedModules.length).assertEqual(0);
      unsupportedOpt.dispose();
    });
  });
}
