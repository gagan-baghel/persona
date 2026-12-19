import { InsightIntentEntry, InsightIntentEntryExecutor, insightIntent } from '@kit.AbilityKit';
import { tr } from '../../design/Strings';
import { XiaoYiRuntimeContext } from '../XiaoYiRuntimeContext';
import { PersonaActionResultEntity, errorIntentResult, okIntentResult } from './PersonaIntentEntities';

@InsightIntentEntry({
  intentName: 'TogglePersonaWatch',
  domain: 'ProductivityDomain',
  intentVersion: '1.0.0',
  displayName: 'Toggle Persona Watch',
  displayDescription: 'Pause or resume a Watching for You monitor when the device is unlocked',
  llmDescription: 'Pause or resume a specific non-destructive Watching for You rule by ID or title. Requires the device to be unlocked.',
  keywords: ['Pause watch', 'Resume watch', '暂停监控', '恢复监控', 'ウォッチ切替'],
  abilityName: 'EntryAbility',
  executeMode: [insightIntent.ExecuteMode.UI_ABILITY_BACKGROUND],
  parameters: {
    type: 'object',
    properties: {
      watchId: { type: 'string', description: 'Watch rule identifier or title' },
      watchName: { type: 'string', description: 'Optional watch rule title when watchId is omitted' },
      action: { type: 'string', description: 'Action to perform: pause, resume, or toggle' }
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
export default class TogglePersonaWatchIntent extends InsightIntentEntryExecutor<PersonaActionResultEntity> {
  watchId: string = '';
  watchName: string = '';
  action: string = 'toggle';

  async onExecute(): Promise<insightIntent.IntentResult<PersonaActionResultEntity>> {
    const hub = XiaoYiRuntimeContext.openHub();
    try {
      const target = (this.watchId || this.watchName || '').trim();
      const result = await hub.toggleWatch(target, this.action || 'toggle');
      const key = result.status === 'paused' ? 'xy2_watch_paused_receipt' : 'xy2_watch_resumed_receipt';
      const localized = tr(key).replace('{name}', result.title);
      const summary = localized === key
        ? (result.status === 'paused' ? 'Paused watch: ' + result.title : 'Resumed watch: ' + result.title)
        : localized;
      return okIntentResult(
        'watch:' + result.watchId,
        summary,
        'ok',
        result.deepLinkUri
      );
    } catch (error) {
      return errorIntentResult('watch:error', error as Error, 'persona://open?dest=watches');
    } finally {
      await hub.close();
    }
  }
}
