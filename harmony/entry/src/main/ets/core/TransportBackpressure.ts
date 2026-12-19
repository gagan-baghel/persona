/**
 * Pure TypeScript tiered outbound WebSocket queue admission & backpressure controller.
 *
 * - Soft watermark (`48` frames): coalesces/drops replaceable frames (redundant ping,
 *   cursor/scroll/RFB motion, video receiver reports) instead of triggering instant
 *   `send_queue_full` WebSocket teardowns.
 * - Bounded hard ceiling (`128` frames or `byteLimit`): strictly bounds memory usage
 *   for non-replaceable frames and drops replaceable frames gracefully under saturation.
 */

export const TRANSPORT_SOFT_WATERMARK_FRAMES = 48;
export const TRANSPORT_HARD_CEILING_FRAMES = 128;
export const TRANSPORT_DEFAULT_BYTE_LIMIT = 2 * 1024 * 1024;

export type OutboundFrameReplaceCategory =
  | 'motion'
  | 'ping'
  | 'cursor'
  | 'scroll'
  | 'video_report'
  | 'generic';

export interface OutboundFrameAdmissionInput {
  readonly opcode: number;
  readonly byteLength: number;
  readonly replaceable: boolean;
  readonly category?: OutboundFrameReplaceCategory;
}

export type OutboundAdmissionAction =
  | 'admit'
  | 'coalesce'
  | 'drop_incoming'
  | 'reject_full';

export interface OutboundAdmissionResult {
  readonly action: OutboundAdmissionAction;
  readonly frameId: number;
  readonly coalescedFrameId: number;
  readonly evictedFrameIds: number[];
  readonly queuedFrames: number;
  readonly queuedBytes: number;
}

export interface TransportBackpressureStats {
  readonly queuedFrames: number;
  readonly queuedBytes: number;
  readonly coalescedCount: number;
  readonly droppedCount: number;
  readonly evictedCount: number;
  readonly rejectedCount: number;
  readonly peakQueuedFrames: number;
}

interface QueuedFrameSlot {
  readonly id: number;
  readonly opcode: number;
  byteLength: number;
  replaceable: boolean;
  readonly category: OutboundFrameReplaceCategory;
  inFlight: boolean;
}

export class TransportBackpressureQueue {
  readonly softWatermark: number;
  readonly hardCeiling: number;
  readonly defaultByteLimit: number;

  private entries: QueuedFrameSlot[] = [];
  private totalBytes: number = 0;
  private nextId: number = 1;
  private coalescedCount: number = 0;
  private droppedCount: number = 0;
  private evictedCount: number = 0;
  private rejectedCount: number = 0;
  private peakQueuedFrames: number = 0;

  constructor(
    softWatermark: number = TRANSPORT_SOFT_WATERMARK_FRAMES,
    hardCeiling: number = TRANSPORT_HARD_CEILING_FRAMES,
    defaultByteLimit: number = TRANSPORT_DEFAULT_BYTE_LIMIT
  ) {
    this.softWatermark = Math.max(1, Math.floor(softWatermark));
    this.hardCeiling = Math.max(this.softWatermark, Math.floor(hardCeiling));
    this.defaultByteLimit = Math.max(1024, Math.floor(defaultByteLimit));
  }

  get queuedFrames(): number {
    return this.entries.length;
  }

  get queuedBytes(): number {
    return this.totalBytes;
  }

  admit(
    input: OutboundFrameAdmissionInput,
    byteLimitOverride?: number
  ): OutboundAdmissionResult {
    const byteLength = Math.max(0, Math.floor(input.byteLength));
    const byteLimit = byteLimitOverride !== undefined && Number.isFinite(byteLimitOverride) && byteLimitOverride > 0
      ? Math.floor(byteLimitOverride)
      : this.defaultByteLimit;
    const category: OutboundFrameReplaceCategory = input.category || (input.opcode === 9 ? 'ping' : 'generic');
    const evictedFrameIds: number[] = [];

    if (input.replaceable) {
      // Consecutive unsent replaceable frame of the same kind & opcode: coalesce at tail immediately.
      const tail = this.entries.length > 0 ? this.entries[this.entries.length - 1] : undefined;
      if (tail && !tail.inFlight && tail.replaceable && tail.category === category && tail.opcode === input.opcode) {
        const nextBytes = this.totalBytes - tail.byteLength + byteLength;
        if (nextBytes <= byteLimit) {
          this.totalBytes = nextBytes;
          tail.byteLength = byteLength;
          this.coalescedCount++;
          return {
            action: 'coalesce',
            frameId: tail.id,
            coalescedFrameId: tail.id,
            evictedFrameIds,
            queuedFrames: this.entries.length,
            queuedBytes: this.totalBytes
          };
        }
      }

      // Under soft watermark pressure or byte pressure, replace/evict an existing waiting
      // replaceable frame of the same category while preserving strict wire ordering:
      // only coalesce in place at the tail; otherwise evict the stale slot and admit at tail.
      if (this.entries.length >= this.softWatermark || this.totalBytes + byteLength > byteLimit) {
        const sameCatIdx = this.findWaitingReplaceableIndex(category);
        if (sameCatIdx >= 0) {
          const existing = this.entries[sameCatIdx];
          const nextBytes = this.totalBytes - existing.byteLength + byteLength;
          if (sameCatIdx === this.entries.length - 1 && existing.opcode === input.opcode && nextBytes <= byteLimit) {
            this.totalBytes = nextBytes;
            existing.byteLength = byteLength;
            this.coalescedCount++;
            return {
              action: 'coalesce',
              frameId: existing.id,
              coalescedFrameId: existing.id,
              evictedFrameIds,
              queuedFrames: this.entries.length,
              queuedBytes: this.totalBytes
            };
          }
          if (nextBytes <= byteLimit) {
            this.entries.splice(sameCatIdx, 1);
            this.totalBytes = Math.max(0, this.totalBytes - existing.byteLength);
            evictedFrameIds.push(existing.id);
            this.evictedCount++;
          } else {
            this.droppedCount++;
            return {
              action: 'drop_incoming',
              frameId: 0,
              coalescedFrameId: 0,
              evictedFrameIds,
              queuedFrames: this.entries.length,
              queuedBytes: this.totalBytes
            };
          }
        } else {
          // Drop incoming replaceable frame gracefully when at/above soft watermark without a replaceable match,
          // or when byte budget cannot accommodate it.
          this.droppedCount++;
          return {
            action: 'drop_incoming',
            frameId: 0,
            coalescedFrameId: 0,
            evictedFrameIds,
            queuedFrames: this.entries.length,
            queuedBytes: this.totalBytes
          };
        }
      }
    }

    // Non-replaceable frame (or replaceable below soft watermark): if at soft watermark or byte ceiling,
    // evict oldest waiting replaceable frames first to preserve connection stability for critical frames.
    if (this.entries.length >= this.softWatermark || this.totalBytes + byteLength > byteLimit) {
      while (
        (this.entries.length >= this.softWatermark || this.totalBytes + byteLength > byteLimit)
      ) {
        const victimIdx = this.findWaitingReplaceableIndex(undefined);
        if (victimIdx < 0) break;
        const victim = this.entries[victimIdx];
        this.entries.splice(victimIdx, 1);
        this.totalBytes = Math.max(0, this.totalBytes - victim.byteLength);
        evictedFrameIds.push(victim.id);
        this.evictedCount++;
      }
    }

    // Hard ceiling check after replaceable eviction.
    if (this.entries.length >= this.hardCeiling || this.totalBytes + byteLength > byteLimit) {
      if (input.replaceable) {
        this.droppedCount++;
        return {
          action: 'drop_incoming',
          frameId: 0,
          coalescedFrameId: 0,
          evictedFrameIds,
          queuedFrames: this.entries.length,
          queuedBytes: this.totalBytes
        };
      }
      this.rejectedCount++;
      return {
        action: 'reject_full',
        frameId: 0,
        coalescedFrameId: 0,
        evictedFrameIds,
        queuedFrames: this.entries.length,
        queuedBytes: this.totalBytes
      };
    }

    const id = this.nextId++;
    this.entries.push({
      id,
      opcode: input.opcode,
      byteLength,
      replaceable: input.replaceable,
      category,
      inFlight: false
    });
    this.totalBytes += byteLength;
    if (this.entries.length > this.peakQueuedFrames) {
      this.peakQueuedFrames = this.entries.length;
    }
    return {
      action: 'admit',
      frameId: id,
      coalescedFrameId: 0,
      evictedFrameIds,
      queuedFrames: this.entries.length,
      queuedBytes: this.totalBytes
    };
  }

  private findWaitingReplaceableIndex(preferredCategory: OutboundFrameReplaceCategory | undefined): number {
    for (let i = 0; i < this.entries.length; i++) {
      const slot = this.entries[i];
      if (!slot.inFlight && slot.replaceable && (!preferredCategory || slot.category === preferredCategory)) {
        return i;
      }
    }
    return -1;
  }

  beginDispatch(frameId: number): boolean {
    for (let i = 0; i < this.entries.length; i++) {
      if (this.entries[i].id === frameId) {
        this.entries[i].inFlight = true;
        this.entries[i].replaceable = false;
        return true;
      }
    }
    return false;
  }

  complete(frameId: number): void {
    for (let i = 0; i < this.entries.length; i++) {
      if (this.entries[i].id === frameId) {
        this.totalBytes = Math.max(0, this.totalBytes - this.entries[i].byteLength);
        this.entries.splice(i, 1);
        return;
      }
    }
  }

  reset(): void {
    this.entries = [];
    this.totalBytes = 0;
  }

  stats(): TransportBackpressureStats {
    return {
      queuedFrames: this.entries.length,
      queuedBytes: this.totalBytes,
      coalescedCount: this.coalescedCount,
      droppedCount: this.droppedCount,
      evictedCount: this.evictedCount,
      rejectedCount: this.rejectedCount,
      peakQueuedFrames: this.peakQueuedFrames
    };
  }
}
