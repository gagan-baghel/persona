import type { ClientModel } from './ClientModel';
import type { HubRepository } from './HubRepository';
import { ResourceRow, Wire } from './Wire';

function roleOf(data: Record<string, Object>): string {
  const value = Wire.text(data, 'attendance').trim().toLowerCase();
  return value === 'listener' || value === 'participant' ? value : '';
}

function roomRevision(data: Record<string, Object>): number {
  const n = Wire.number(Wire.object(data, 'revs'), 'room', -1);
  return Number.isSafeInteger(n) && n >= 0 ? n : -1;
}

function finished(meta: Record<string, Object>): boolean {
  return Wire.bool(meta, 'complete') || !!Wire.text(meta, 'ended_at').trim() || !!Wire.text(meta, 'trimmed_at').trim() ||
    !!Wire.text(meta, 'stopped_at').trim() || ['ended', 'deleted', 'transcribing'].includes(Wire.text(meta, 'state'));
}

// A detail page follows one Hub-hosted meeting. Phone microphone roles and the invitation default live elsewhere.
@ObservedV2
export class MeetingAttendance {
  @Trace role: string = '';
  @Trace switchable: boolean = false;
  @Trace busy: boolean = false;
  @Trace problem: string = '';
  @Trace errorCode: string = '';

  private client?: ClientModel;
  private repository?: HubRepository;
  private stop?: () => void;
  private recording?: ResourceRow;
  private id: string = '';
  private manager: string = '';
  private scope: string = '';
  private generation: number = 0;
  private epoch: number = 0;
  private writes: number = 0;
  private revision: number = -1;
  private switchedAt: number = -1;
  private reading: boolean = false;
  private queued: boolean = false;
  private recorded: string = '';
  private confirmed: string = '';
  private roomEnded: boolean = false;

  close(): void {
    this.epoch++;
    this.stop?.();
    this.stop = undefined;
    this.client = undefined;
    this.repository = undefined;
    this.recording = undefined;
    this.id = ''; this.recorded = ''; this.confirmed = ''; this.role = '';
    this.problem = ''; this.errorCode = '';
    this.busy = false; this.switchable = false; this.roomEnded = false;
    this.reading = false; this.queued = false; this.revision = -1; this.switchedAt = -1; this.writes = 0;
  }

  private permitted(client: ClientModel, row: ResourceRow): boolean {
    return client.connected && !client.demo && client.isAppInForeground() && client.viewerRole === 'full' &&
      client.isRecordingModuleAllowed() && client.features.includes('meeting_conversation') && !!client.profile.id &&
      (!row.group || row.group === client.profile.id) &&
      (!row.manager || row.manager === (client.profile.manager || client.rosterDefaultId));
  }

  private current(epoch: number): boolean {
    const client = this.client, row = this.recording;
    if (!client || !row || epoch !== this.epoch || row.path !== 'recordings' || row.id !== this.id ||
      !this.permitted(client, row) || !client.owns(this.generation, this.scope) ||
      (client.profile.manager || client.rosterDefaultId) !== this.manager) return false;
    try { return client.repo() === this.repository; } catch (_) { return false; }
  }

  sync(client: ClientModel, row: ResourceRow, detail: Record<string, Object>, visible: boolean): void {
    const meta = Wire.object(detail, 'meta');
    if ((row.group && row.group !== client.profile.id) ||
      (row.manager && row.manager !== (client.profile.manager || client.rosterDefaultId)) ||
      row.path !== 'recordings' || !row.id || row.id === '.' || row.id === '..' || Wire.text(detail, 'id') !== row.id ||
      Wire.text(detail, 'kind') !== 'recordings' || Wire.text(meta, 'device').trim().toLowerCase() !== 'lark' ||
      (Wire.text(meta, 'kind') && Wire.text(meta, 'kind') !== 'meeting')) {
      this.close();
      return;
    }
    const fallback = roleOf(meta);
    if (!visible || finished(meta) || !this.permitted(client, row)) {
      this.close();
      this.role = fallback;
      return;
    }
    if (client === this.client && this.id === row.id && this.current(this.epoch)) {
      this.recording = row;
      this.recorded = fallback;
      if (!this.busy && !this.confirmed) this.role = fallback;
      return;
    }
    this.close();
    this.recorded = fallback;
    this.role = fallback;
    try { this.repository = client.repo(); } catch (_) { return; }
    this.client = client;
    this.recording = row;
    this.id = row.id;
    this.generation = client.connectionGeneration();
    this.scope = client.scope();
    this.manager = client.profile.manager || client.rosterDefaultId;
    const epoch = this.epoch;
    this.stop = client.observeEvents((raw: string, type: string): void => {
      if ((type !== 'meeting_live' && type !== 'hello') || !this.current(epoch)) return;
      if (type === 'hello') {
        this.switchable = false;
        void this.refresh();
        return;
      }
      const event = Wire.parse(raw);
      const manager = Wire.text(event, 'manager');
      if ((manager && manager !== this.manager) || Wire.text(event, 'recording_id').toLowerCase() !== this.id.toLowerCase() ||
        !Wire.strings(event, 'changed').includes('room')) return;
      const rev = roomRevision(event);
      if (rev < 0 || rev > this.revision) void this.refresh();
    });
    void this.refresh();
  }

  private path(): string { return '/api/v1/recordings/' + encodeURIComponent(this.id); }

  private async refresh(): Promise<void> {
    const repo = this.repository, epoch = this.epoch, writes = this.writes;
    if (!repo || !this.current(epoch) || this.roomEnded) return;
    if (this.reading || this.busy) { this.queued = true; return; }
    this.reading = true;
    try {
      const data = await repo.call(this.path() + '/live?parts=room');
      if (!this.current(epoch)) return;
      if (writes !== this.writes || this.busy) { this.queued = true; return; }
      const rev = roomRevision(data);
      if (rev >= 0 && rev < this.revision) return;
      const state = Wire.text(Wire.object(data, 'room'), 'state');
      this.roomEnded = ['ended', 'deleted'].includes(state);
      // The PUT has no revision. A queued read can still see the snapshot from before the write.
      if (rev < 0 || rev > this.switchedAt) this.confirmed = roleOf(data);
      this.role = this.confirmed || this.recorded;
      this.switchable = !this.roomEnded && !!this.confirmed && Wire.bool(data, 'can_speak');
      this.revision = Math.max(this.revision, rev);
    } catch (_) {
      if (this.current(epoch) && writes === this.writes) this.switchable = false;
    } finally {
      if (epoch === this.epoch) {
        this.reading = false;
        this.drain();
      }
    }
  }

  private drain(): void {
    if (!this.queued || this.busy || this.reading) return;
    this.queued = false;
    void this.refresh();
  }

  async choose(role: string): Promise<void> {
    const client = this.client, repo = this.repository, epoch = this.epoch;
    if (!client || !repo || !this.current(epoch) || this.busy || !this.switchable || role === this.role ||
      (role !== 'participant' && role !== 'listener')) return;
    const path = this.path() + '/attendance';
    if (client.operationBlocked(path)) {
      this.problem = ''; this.errorCode = 'pending_action'; this.switchable = false;
      return;
    }
    const previous = this.role;
    this.writes++;
    this.busy = true; this.problem = ''; this.errorCode = ''; this.role = role;
    try {
      const answer = await repo.call(path, 'PUT', Wire.payload(['attendance'], [role]), '',
        (): boolean => this.current(epoch) && this.switchable);
      if (!this.current(epoch)) return;
      const actual = roleOf(answer);
      if (!actual) {
        this.role = previous; this.errorCode = 'result_unknown'; this.switchable = false; this.queued = true;
        return;
      }
      this.switchedAt = this.revision;
      this.confirmed = actual;
      this.role = actual;
      this.switchable = Wire.bool(answer, 'can_speak');
      if (actual !== role) this.errorCode = 'request_updated';
    } catch (error) {
      if (!this.current(epoch)) return;
      const failure = error as Object as Record<string, Object>;
      this.role = previous;
      this.problem = Wire.text(failure, 'userMessage').trim();
      this.errorCode = Wire.bool(failure, 'resultUnknown') ? 'result_unknown' : 'failed';
      const status = Wire.number(failure, 'status');
      if ([403, 404, 409, 410].includes(status) || Wire.bool(failure, 'resultUnknown')) this.switchable = false;
      if (Wire.bool(failure, 'resultUnknown')) this.queued = true;
    } finally {
      if (epoch === this.epoch) { this.busy = false; this.drain(); }
    }
  }
}
