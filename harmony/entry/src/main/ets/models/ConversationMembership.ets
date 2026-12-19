import { ResourceRow, Wire } from './Wire';

export function memberKey(hub: string, manager: string, machine: string, session: string): string {
  return JSON.stringify([hub, manager, machine, session]);
}

export function memberRowKey(hub: string, manager: string, row: ResourceRow): string {
  const session = row.session || row.id;
  if (!manager || !row.machine || !session || row.kind !== 'conversation' ||
      (row.group && row.group !== hub) || (row.manager && row.manager !== manager)) return '';
  const data = row.readData(), wireOwner = Wire.text(data, 'manager') || Wire.text(data, 'manager_id');
  return wireOwner && wireOwner !== manager ? '' : memberKey(hub, manager, row.machine, session);
}

/** A complete proto.Session omits empty tags. A projection that does not promise membership may omit them for any row. */
export function reportedTags(data: Record<string, Object>, complete: boolean): string[] | undefined {
  const tags = data['tags'];
  if (tags === undefined && complete) return [];
  return Array.isArray(tags) && (tags as Object[]).every((tag: Object) => typeof tag === 'string') ? tags as string[] : undefined;
}

export function sameTags(left: string[] | undefined, right: string[] | undefined): boolean {
  return !!left && !!right && left.length === right.length && left.every((tag, index) => tag === right[index]);
}

export function tagsStillMatch(row: ResourceRow, original: string): boolean {
  return row.raw === original || sameTags(reportedTags(row.readData(), true), reportedTags(Wire.parse(original), true));
}

export function withConversationTags(row: ResourceRow, tags: string[]): ResourceRow {
  const current = row.readData();
  if (sameTags(reportedTags(current, true), tags)) return row;
  const data: Record<string, Object> = {};
  for (const key of Object.keys(current)) data[key] = current[key];
  data['tags'] = tags;
  const copy = row.copy(); copy.raw = JSON.stringify(data);
  return copy;
}

/** One ordinary GET owns two roster publications. A scoped GET may contribute tags, never rows. */
export class RosterMembershipRead {
  private tags: Map<string, string[]> = new Map();
  private published?: WeakMap<ResourceRow, string>;

  observe(key: string, tags: string[]): void { this.tags.set(key, tags); }

  forget(key: string): void { this.tags.delete(key); }

  // Only keep provenance when a scoped reader actually overlaps this roster.
  trackPublications(): void { if (!this.published) this.published = new WeakMap<ResourceRow, string>(); }

  didPublish(row: ResourceRow): boolean { return this.published?.get(row) === row.raw; }

  publishedRows(rows: ResourceRow[]): void {
    if (this.published) for (const row of rows) this.published.set(row, row.raw);
  }

  apply(hub: string, manager: string, row: ResourceRow): ResourceRow {
    if (!this.tags.size) return row;
    const next = this.tags.get(memberRowKey(hub, manager, row));
    return next ? withConversationTags(row, next) : row;
  }
}
