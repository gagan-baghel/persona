import type { JsonObject, TranscriptDisplayRow, TranscriptItem } from './Domain';
import { parseEngineSwitchText } from './EngineSwitch.ts';
import { cleanModelRef, modelDisplayName, sameModelId } from './ModelDisplay.ts';

export function isModelSwitch(item: TranscriptItem): boolean {
  return item.role === 'system' && item.kind === 'notice' && typeof item.model_switch === 'string';
}

function orchestrated(agent: string, id: string): boolean {
  return agent === 'agy' && /^gemini-(?:pro-)?orchestrator(?:-[a-z0-9-]+)?$/i.test(cleanModelRef(id));
}

export interface ReplySource {
  answered: string;
  agent: string;
  picked: string;
  switched: boolean;
  fallback: boolean;
  currentRun: boolean;
  last: boolean;
}

export function sameReplySource(a: ReplySource | undefined, b: ReplySource | undefined): boolean {
  return a === b || (!!a && !!b && a.answered === b.answered && a.agent === b.agent && a.picked === b.picked &&
    a.switched === b.switched && a.fallback === b.fallback && a.currentRun === b.currentRun && a.last === b.last);
}

// Collect only what the transcript proves. A later page load can change the first known switch,
// so derive this alongside (and never inside) the cached rows of an exchange.
export class ReplyModelHistory {
  readonly sources: Map<string, ReplySource> = new Map();
  private run: ReplySource[] = [];
  private pending: string | undefined;
  private marked: boolean = false;
  private pick: string = '';
  private fallback: string = '';
  private answered: boolean = false;

  switchTo(id: string): void {
    this.pending = id;
    this.fallback = '';
    this.answered = false;
  }

  capture(items: readonly TranscriptItem[], rows: readonly TranscriptDisplayRow[], start: number, running: boolean, agent: string): void {
    let anchor = '', work = '', answer = '', seq = -1, hasInput = false, hidden = false;
    for (let i = start; i < rows.length; i++) {
      const row = rows[i];
      if (row.kind === 'input' || row.kind === 'image') {
        if (row.supervisionActivity) hidden = true;
        if (row.item.role === 'user') hasInput = true;
      }
      if (row.kind === 'reply') anchor = row.id;
      if (row.kind === 'work') work = row.id;
    }
    for (const item of items) {
      if (item.supervision_user || item.fold?.supervision_user || item.wake) hidden = true;
      if (item.role === 'user' && item.text?.includes('engine-switch') && parseEngineSwitchText(item.text, true).engineSwitch) {
        this.run = [];
        this.pending = undefined;
        this.marked = false;
        this.pick = '';
        this.fallback = '';
      }
      if (item.role === 'assistant' && typeof item.model === 'string' && item.model.trim() &&
        (!answer || item.seq >= seq) && modelDisplayName(item.model)) {
        answer = item.model;
        seq = item.seq;
      }
    }
    if (hidden) { this.answered = false; return; }
    if (hasInput || anchor || work || running) this.answered = false;
    const last = this.run[this.run.length - 1];
    if (!running && (anchor || work) && answer) {
      const switched = this.pending !== undefined;
      if (switched) {
        this.pick = this.pending || '';
        this.marked = true;
        this.pending = undefined;
        this.run = [];
      } else if (last && !sameModelId(last.answered, answer) && !orchestrated(agent, this.pick)) {
        this.pick = '';
        this.marked = false;
        this.run = [];
      }
      if (this.fallback && !sameModelId(this.fallback, answer)) this.fallback = '';
      const source: ReplySource = { answered: answer, agent, picked: this.pick, switched, fallback: !!this.fallback,
        currentRun: false, last: false };
      this.sources.set(anchor || work, source);
      this.run.push(source);
      this.answered = true;
    }
    for (const item of items) {
      const refusal = item.model_refusal as JsonObject | undefined;
      if (item.kind !== 'notice' || refusal?.subtype !== 'model_refusal_fallback' || typeof refusal.fallback_model !== 'string') continue;
      const reply = this.run[this.run.length - 1];
      if (this.answered && reply && sameModelId(reply.answered, refusal.fallback_model)) reply.fallback = true;
      if (refusal.scope === 'session') this.fallback = refusal.fallback_model;
    }
  }

  finish(): void {
    if (!this.answered || !this.run.length || this.pending !== undefined) return;
    this.run[this.run.length - 1].last = true;
    if (!this.marked) this.run.forEach((reply: ReplySource) => { reply.currentRun = true; });
  }
}

export interface ReplyLabel {
  answered: string;
  picked: string;
  switched: boolean;
  mismatch: boolean;
}

// requested_model describes the latest run. model_pick is for the next send, not history.
export function replyLabel(source: ReplySource, session?: JsonObject): ReplyLabel {
  const refusal = session?.model_fallback as JsonObject | undefined;
  const fallback = source.last && refusal?.subtype === 'model_refusal_fallback' &&
    typeof refusal.fallback_model === 'string' && sameModelId(refusal.fallback_model, source.answered);
  let picked = source.picked;
  if (source.currentRun && typeof session?.requested_model === 'string') {
    const requested = session.requested_model;
    if (!orchestrated(source.agent, requested) || source.last) picked = requested;
  }
  if (source.currentRun && fallback && typeof refusal?.original_model === 'string' &&
    orchestrated(source.agent, refusal.original_model)) picked = refusal.original_model;
  if (!modelDisplayName(picked)) picked = '';
  const automatic = orchestrated(source.agent, picked);
  return { answered: source.answered, picked, switched: source.switched && !!picked && !automatic,
    mismatch: !!picked && !sameModelId(picked, source.answered) && (!automatic || source.fallback || fallback) };
}
