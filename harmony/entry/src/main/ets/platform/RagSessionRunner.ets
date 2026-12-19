import { common } from '@kit.AbilityKit';
import { relationalStore } from '@kit.ArkData';
import type { BusinessError, Callback } from '@kit.BasicServicesKit';
import { rag, retrieval } from '@kit.DataAugmentationKit';
import { truncateToUtf8Bytes } from '../core/LocalRagEngine';
import { ARCHIVE_DB_NAME } from './IndexedArchiveStore';

export interface RagSessionAdapterLike {
  createRagSession(context: common.Context, config: rag.Config): Promise<rag.RagSession>;
}

export interface RunRagKitSessionOptions {
  readonly context: common.Context;
  readonly question: string;
  readonly scope: string;
  readonly timeoutMs: number;
  readonly chatRunner: (ragPrompt: string) => Promise<string>;
  readonly adapter?: RagSessionAdapterLike;
}

function formatRagError(error: Object | undefined | null): string {
  if (!error) return 'rag_error';
  const rec = error as Record<string, Object>;
  const code = rec['code'];
  const msg = rec['message'];
  if (typeof code === 'number' && typeof msg === 'string' && msg) return `${code}:${msg}`;
  if (typeof msg === 'string' && msg) return msg;
  if (typeof code === 'number') return String(code);
  return 'rag_error';
}

function withRagTimeout<T>(work: Promise<T>, timeoutMs: number, label: string): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      reject(new Error(label));
    }, timeoutMs) as Object as number;

    work.then(
      (value: T) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        resolve(value);
      },
      (err: Object) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        reject(err as Error);
      }
    );
  });
}

/**
 * Isolated 2in1-only RAG session bridge. Loaded lazily via dynamic import ONLY after
 * `canIUse('SystemCapability.DataAugmentation.RAG')` succeeds so devices where `rag` or
 * `rag.ChatLLM` is undefined never crash at module initialization time.
 */
class LocalModelRagBridge extends rag.ChatLLM {
  private readonly chatRunner: (ragPrompt: string) => Promise<string>;
  private readonly cancelledIds: Set<number> = new Set();
  private seqId: number = 1;

  constructor(chatRunner: (ragPrompt: string) => Promise<string>) {
    super();
    this.chatRunner = chatRunner;
  }

  async streamChat(query: string, callback: Callback<rag.LLMStreamAnswer>): Promise<rag.LLMRequestInfo> {
    const chatId = this.seqId++;
    if (this.seqId > 2147483640) this.seqId = 1;
    try {
      const text = await this.chatRunner(query);
      if (this.cancelledIds.has(chatId)) {
        this.cancelledIds.delete(chatId);
        return { chatId, status: rag.LLMRequestStatus.LLM_REQUEST_ERROR };
      }
      callback({ isFinished: true, chunk: text });
      return { chatId, status: rag.LLMRequestStatus.LLM_SUCCESS };
    } catch (_) {
      return { chatId, status: rag.LLMRequestStatus.LLM_REQUEST_ERROR };
    }
  }

  cancel(chatId: number): void {
    this.cancelledIds.add(chatId);
  }
}

export async function runRagKitSession(options: RunRagKitSessionOptions): Promise<string> {
  const llm = new LocalModelRagBridge(options.chatRunner);
  const dbConfig: retrieval.DbConfig = {
    name: ARCHIVE_DB_NAME,
    securityLevel: relationalStore.SecurityLevel.S3
  };
  const config: rag.Config = {
    llm,
    retrievalConfig: {
      channelConfigs: [{
        channelType: retrieval.ChannelType.INVERTED_INDEX_DATABASE,
        context: options.context,
        dbConfig
      }]
    },
    retrievalCondition: {
      recallConditions: [{
        ftsTableName: 'archive_fts',
        fromClause: 'archive_fts',
        primaryKey: ['ref_id'],
        responseColumns: ['scope', 'kind', 'ref_id', 'chat_key', 'title', 'body'],
        filters: [{
          columns: ['scope'],
          operator: retrieval.Operator.OP_EQ,
          filterValue: options.scope
        }],
        deepSize: 8
      }],
      resultCount: 5
    }
  };

  const session = await withRagTimeout(
    options.adapter
      ? options.adapter.createRagSession(options.context, config)
      : rag.createRagSession(options.context, config),
    options.timeoutMs,
    'rag_create_timeout'
  );
  try {
    const cleanQuestion = truncateToUtf8Bytes(options.question, 1000);
    return await withRagTimeout(
      new Promise<string>((resolve, reject) => {
        let settled = false;
        let answerBuf = '';
        session.streamRun(
          cleanQuestion,
          { answerTypes: [rag.StreamType.ANSWER] },
          (err: BusinessError, stream: rag.Stream) => {
            if (err) {
              if (!settled) {
                settled = true;
                reject(new Error(formatRagError(err as Object)));
              }
              return;
            }
            if (stream && stream.type === rag.StreamType.ANSWER && stream.answer && typeof stream.answer.chunk === 'string') {
              answerBuf += stream.answer.chunk;
            }
            if (stream && stream.isFinished && !settled) {
              settled = true;
              resolve(answerBuf.trim());
            }
          }
        ).catch((err: Object) => {
          if (!settled) {
            settled = true;
            reject(new Error(formatRagError(err)));
          }
        });
      }),
      options.timeoutMs,
      'rag_stream_timeout'
    );
  } finally {
    try {
      await session.close();
    } catch (_) {}
  }
}
