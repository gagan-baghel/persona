import { decodePlacementLayout, decodePlacementRead, placementOwner, publicPlacementAccess,
  samePlacementOwner } from './UIPlacementsLegacyCompat';
import type { UIPlacementAccess, UIPlacementRead } from './UIPlacementsLegacyCompat';
import type { UIPlacementConfirmation, UIPlacementOp, UIPlacementPatch } from '../models/UIPlacementsWire';

type FetchPlacement = (view: string) => Promise<Record<string, Object> | undefined>;
type PatchPlacement = (patch: UIPlacementPatch, view: string) => Promise<Record<string, Object> | undefined>;
type PlacementWriteOutcome = 'ready' | 'conflict' | 'failed';
export type UIPlacementEditorStatus = PlacementWriteOutcome | 'legacy' | 'offline' | 'loading' | 'unavailable' | 'saving';

interface PlacementFailure {
  status?: number;
  code?: string;
}

const conflictCodes: readonly string[] = ['revision_conflict', 'recommendation_conflict', 'anchor_unavailable', 'owner_mismatch'];

interface PlacementConnection extends UIPlacementAccess {
  read: FetchPlacement;
  write?: PatchPlacement;
  current?: UIPlacementRead;
  reading: boolean;
  writing: boolean;
  invalidated: boolean;
}

function cacheKey(access: UIPlacementAccess): string {
  return JSON.stringify([access.owner.hub_scope, access.owner.manager_id, access.view ?? '']);
}

function requiresPresentation(operation: UIPlacementOp): boolean {
  switch (operation.op) {
    case 'set_slot':
    case 'set_entry_variant': return true;
    case 'clear_override': return operation.leaf === 'slot' || operation.leaf === 'entry_variant';
    case 'adopt_recommendation': return operation.confirmed.some((item: UIPlacementConfirmation) =>
      item.leaf === 'slot' || item.leaf === 'entry_variant');
    default: return false;
  }
}

export class UIPlacementReads {
  private active?: PlacementConnection;
  private readonly publicCache = new Map<string, UIPlacementRead>();
  private readonly publish: (value: UIPlacementRead | undefined) => void;
  private readonly publishStatus: (value: UIPlacementEditorStatus) => void;

  constructor(publish: (value: UIPlacementRead | undefined) => void,
    publishStatus: (value: UIPlacementEditorStatus) => void = () => {}) {
    this.publish = publish;
    this.publishStatus = publishStatus;
  }

  async connect(hello: Record<string, Object>, hubScope: string, read: FetchPlacement, write?: PatchPlacement): Promise<void> {
    await this.connectOwner(publicPlacementAccess(hello, hubScope), read, write);
  }

  async connectOwner(access: UIPlacementAccess | undefined, read: FetchPlacement, write?: PatchPlacement): Promise<void> {
    this.active = undefined;
    this.publish(access?.owner.kind === 'hub_public' ? this.publicCache.get(cacheKey(access)) : undefined);
    if (!access) {
      this.publishStatus('legacy');
      return;
    }
    const connection: PlacementConnection = { owner: access.owner, available: access.available, read, write,
      view: access.owner.kind === 'hub_public' ? access.view : '',
      reading: false, writing: false, invalidated: false };
    this.active = connection;
    if (connection.available) await this.refresh(connection);
    else this.publishStatus('offline');
  }

  disconnect(): void {
    if (this.active?.owner.kind === 'assistant_private') this.publish(undefined);
    this.active = undefined;
    this.publishStatus('offline');
  }

  forgetHub(hubScope: string): void {
    if (this.active?.owner.hub_scope === hubScope) this.disconnect();
    for (const [key, read] of this.publicCache) {
      if (read.layout.owner.hub_scope === hubScope) this.publicCache.delete(key);
    }
  }

  get carrier(): string { return this.active?.owner.manager_id ?? ''; }

  // The live roster repeats the capability for this exact carrier as it disconnects or comes back.
  async setCarrierAvailable(manager: string, available: boolean): Promise<void> {
    const connection = this.active;
    if (!connection || connection.owner.manager_id !== manager || connection.available === available) return;
    const replacement: PlacementConnection = { owner: connection.owner, available, read: connection.read, write: connection.write,
      view: connection.view,
      reading: false, writing: false, invalidated: false };
    this.active = replacement;
    if (available) await this.refresh(replacement);
    else this.publishStatus('offline');
  }

  async invalidate(frame: Record<string, Object>): Promise<void> {
    const connection = this.active;
    const owner = placementOwner(frame['owner']);
    if (connection?.available && owner && samePlacementOwner(owner, connection.owner)) await this.refresh(connection);
  }

  async retry(): Promise<void> {
    const connection = this.active;
    if (connection?.available && !connection.writing && !connection.reading) await this.refresh(connection);
  }

  async patch(request: UIPlacementPatch): Promise<boolean> {
    const connection = this.active;
    const read = connection?.current;
    if (!connection?.available || !connection.write || !read || connection.reading || connection.writing ||
      !samePlacementOwner(read.layout.owner, request.owner) ||
      read.layout.revision !== request.revision || (!connection.view && request.operations.some(requiresPresentation))) return false;

    connection.writing = true;
    this.publishStatus('saving');
    let outcome: PlacementWriteOutcome = 'ready';
    try {
      const receipt = await connection.write(request, connection.view ?? '');
      if (this.active !== connection || !connection.available) return false;
      const layout = decodePlacementLayout(receipt, connection.owner);
      if (layout && layout.revision !== request.revision) {
        this.accept(connection, { layout, recommendation: read.recommendation });
      } else {
        outcome = 'failed';
      }
    } catch (error) {
      if (this.active !== connection || !connection.available) return false;
      const failure = error as PlacementFailure | undefined;
      if (failure?.status === 503 || failure?.status === 404 || failure?.status === 405 || failure?.status === 501) {
        connection.current = undefined;
        this.publishStatus(failure.status === 503 ? 'unavailable' : 'legacy');
        return false;
      }
      outcome = failure?.status === 409 || conflictCodes.includes(failure?.code ?? '') ? 'conflict' : 'failed';
    } finally {
      connection.writing = false;
    }
    // Keep reads and writes ordered. A failed or unconfirmed write is reconciled by GET without replaying it.
    if (outcome !== 'ready' || connection.invalidated) await this.refresh(connection, outcome);
    else this.publishStatus('ready');
    return outcome === 'ready' && this.active === connection && connection.current !== undefined;
  }

  private accept(connection: PlacementConnection, value: UIPlacementRead): void {
    if (connection.view) value.entryPresentation = true;
    connection.current = value;
    if (connection.owner.kind === 'hub_public') this.publicCache.set(cacheKey(connection), value);
    this.publish(value);
  }

  private async refresh(connection: PlacementConnection, outcome: PlacementWriteOutcome = 'ready'): Promise<void> {
    if (connection.reading || connection.writing) {
      connection.invalidated = true;
      return;
    }
    connection.reading = true;
    this.publishStatus('loading');
    try {
      do {
        connection.invalidated = false;
        let value: UIPlacementRead | undefined;
        let fallback: UIPlacementEditorStatus = 'unavailable';
        try {
          value = decodePlacementRead(await connection.read(connection.view ?? ''), connection.owner);
        } catch (error) {
          const status = (error as PlacementFailure | undefined)?.status;
          if (status === 404 || status === 405 || status === 501) fallback = 'legacy';
        }
        if (this.active !== connection || !connection.available) return;
        if (!connection.invalidated) {
          if (value) this.accept(connection, value);
          else connection.current = undefined;
          this.publishStatus(value ? outcome : fallback);
        }
      } while (connection.invalidated);
    } finally {
      connection.reading = false;
    }
  }
}
