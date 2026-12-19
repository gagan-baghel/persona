import { taskpool } from '@kit.ArkTS';
import type { TranscriptSnapshot } from '../core/Domain';
import { boundedTranscriptCache } from '../core/TranscriptCache';

@Concurrent
function packTranscript(snapshot: TranscriptSnapshot): string {
  return boundedTranscriptCache(snapshot);
}

/**
 * Offloads bounded transcript cache pruning and JSON serialization onto ArkTS `taskpool`,
 * with a safe synchronous fallback when `taskpool` is unavailable (e.g. Node host tests).
 */
export async function packTranscriptSnapshot(snapshot: TranscriptSnapshot): Promise<string> {
  try {
    const task = new taskpool.Task(packTranscript, snapshot);
    return await taskpool.execute(task) as string;
  } catch (_) {
    return boundedTranscriptCache(snapshot);
  }
}
