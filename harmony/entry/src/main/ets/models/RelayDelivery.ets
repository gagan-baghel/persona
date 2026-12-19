import { extractComposerQueue } from '../core/ComposerQueue';
import type { ClientModel } from './ClientModel';
import { ResourceRow, Wire } from './Wire';

export type RelayNotice = 'queued' | 'empty' | 'denied' | 'failed' | 'unknown';

function matchesOwner(model: ClientModel, row: ResourceRow): boolean {
  return (!row.group || row.group === model.profile.id) &&
    (!row.manager || row.manager === (model.profile.manager || model.rosterDefaultId));
}

function currentRow(model: ClientModel, rows: ResourceRow[]): ResourceRow | undefined {
  const selected = model.selected;
  return rows.find((row: ResourceRow) => row.machine === selected.machine &&
    (row.session || row.id) === (selected.session || selected.id) && matchesOwner(model, row));
}

// The sessions projection appends the relay tail. A conversation summary can lag behind
// both a new arrival and its removal, including a newer session with an empty queue.
export function composerQueueRow(model: ClientModel): ResourceRow {
  const selected = model.selected;
  if (!selected.id || !matchesOwner(model, selected)) return selected;
  const session = currentRow(model, model.sessions);
  if (selected.kind !== 'conversation') return session || selected;
  if (session && Wire.bool(session.readData(), 'assistant')) return session;
  return currentRow(model, model.conversations) || selected;
}

function restricted(row: ResourceRow): boolean {
  const data = row.readData();
  return data['assistant'] === false || Wire.bool(data, 'archived') || Wire.bool(data, 'deleted') || Wire.bool(data, 'guest') ||
    !!Wire.text(data, 'guest_kind') || !!Wire.text(data, 'pane_id') || Wire.bool(data, 'is_subagent') ||
    Wire.bool(data, 'read_only') || Wire.bool(data, 'readonly') || Wire.text(data, 'origin') === 'aside' ||
    Wire.object(data, 'capabilities')['send'] === false ||
    Wire.text(Wire.object(data, 'compaction'), 'state') === 'running';
}

function relayOwner(model: ClientModel): string {
  const row = model.selected;
  return JSON.stringify([model.scope(), model.connectionGeneration(), model.target(), row.session || row.id,
    row.machine, model.profile.manager || model.rosterDefaultId]);
}

export function relayDeliveryKey(model: ClientModel): string {
  const selected = model.selected;
  if (!model.connected || model.demo || model.viewerRole !== 'full' || !selected.id || !selected.machine ||
    !['conversation', 'session'].includes(selected.kind) || !matchesOwner(model, selected) ||
    !model.canCompose() || model.hasCompactionInFlight()) return '';
  const session = currentRow(model, model.sessions);
  const conversation = currentRow(model, model.conversations);
  if (session && (!Wire.bool(session.readData(), 'assistant') || restricted(session))) return '';
  if (conversation && restricted(conversation)) return '';
  if (!session && (!conversation || selected.kind !== 'conversation')) return '';
  const row = session || conversation;
  if (!row || !extractComposerQueue(row.readData()).items.some(item => item.relayed && item.noWake)) return '';
  return relayOwner(model);
}

@ObservedV2
export class RelayDelivery {
  @Trace private pending: string[] = [];
  private epoch: number = 0;
  private destination: string = '';

  // Roster updates replace row objects even when the visible chat has not changed.
  rebind(model: ClientModel, active: boolean): void {
    if (!active || !model.connected || model.viewerRole !== 'full' || this.destination !== relayOwner(model)) {
      this.invalidate();
    }
  }

  invalidate(): void { this.epoch++; }
  busy(key: string): boolean { return this.pending.includes(key); }

  async deliver(model: ClientModel, key: string, visible: () => boolean,
    notify: (notice: RelayNotice, count: number) => void): Promise<void> {
    if (!key || this.busy(key) || !visible() || key !== relayDeliveryKey(model)) return;
    const epoch = this.epoch;
    this.destination = key;
    const session = model.selected.session || model.selected.id;
    const current = (): boolean => epoch === this.epoch && visible() && model.connected && !model.demo &&
      model.viewerRole === 'full' && matchesOwner(model, model.selected) && key === relayOwner(model);
    this.pending = this.pending.concat([key]);
    try {
      const count = await model.repo().deliverKeptRelays(session);
      if (!current()) return;
      notify(count ? 'queued' : 'empty', count);
      // Preserve the projected queue until the Hub reports the actual transition.
      try { await model.refresh(true); } catch (_) {}
    } catch (error) {
      if (!current()) return;
      const status = (error as Object as Record<string, Object>)['status'];
      notify(status === 403 ? 'denied' : status === 404 || status === 409 ? 'failed' : 'unknown', 0);
    } finally {
      this.pending = this.pending.filter((value: string) => value !== key);
    }
  }
}
