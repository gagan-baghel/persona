import { InsightIntentEntry, InsightIntentEntryExecutor, insightIntent } from '@kit.AbilityKit';
import { XiaoYiRuntimeContext } from '../XiaoYiRuntimeContext';
import { PersonaActionResultEntity, errorIntentResult, okIntentResult } from './PersonaIntentEntities';

@InsightIntentEntry({
  intentName: 'QueryPersonaWatches',
  domain: 'ProductivityDomain',
  intentVersion: '1.0.0',
  displayName: 'Query Persona Watches',
  displayDescription: 'Check autonomous Watching for You rules and recent match counts',
  llmDescription: 'Query active and paused Watching for You rules in Persona and summarize unread matches.',
  keywords: ['Persona watches', 'Watching for you', '查看监控', '我的监控', 'ウォッチ一覧'],
  abilityName: 'EntryAbility',
  executeMode: [insightIntent.ExecuteMode.UI_ABILITY_BACKGROUND],
  parameters: {
    type: 'object',
    properties: {
      status: { type: 'string', description: 'Optional watch status filter: active or paused' }
    }
  },
  result: {
    type: 'object',
    properties: {
      entityId: { type: 'string' },
      summary: { type: 'string' },
      status: { type: 'string' },
      deepLinkUri: { type: 'string' }
    }
  }
})
export default class QueryPersonaWatchesIntent extends InsightIntentEntryExecutor<PersonaActionResultEntity> {
  status: string = '';

  async onExecute(): Promise<insightIntent.IntentResult<PersonaActionResultEntity>> {
    const hub = XiaoYiRuntimeContext.openHub();
    try {
      const result = await hub.queryWatches(this.status);
      return okIntentResult(
        'watches:' + String(result.summary.activeCount) + ':' + String(result.summary.pausedCount),
        result.summary.spokenText,
        'ok',
        result.deepLinkUri
      );
    } catch (error) {
      return errorIntentResult('watches:error', error as Error, 'persona://open?dest=watches');
    } finally {
      await hub.close();
    }
  }
}
