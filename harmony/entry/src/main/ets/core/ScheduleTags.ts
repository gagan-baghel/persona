// Match strings.TrimSpace on the Hub, including NEXT LINE and excluding BOM.
const SCHEDULE_TAG_SPACE = /[\u0009-\u000d \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/;

export function trimScheduleTag(value: string): string {
  let start = 0;
  let end = value.length;
  while (start < end && SCHEDULE_TAG_SPACE.test(value.charAt(start))) start++;
  while (end > start && SCHEDULE_TAG_SPACE.test(value.charAt(end - 1))) end--;
  return value.slice(start, end);
}

export function normalizeScheduleTags(values: readonly string[]): string[] {
  const unique = new Set<string>();
  for (const value of values) {
    const tag = trimScheduleTag(value);
    if (tag) unique.add(tag);
  }
  return Array.from(unique);
}

export function sameScheduleTags(left: readonly string[], right: readonly string[]): boolean {
  return left.length === right.length && left.every((tag: string, i: number) => tag === right[i]);
}

export function scheduleTagError(tags: readonly string[]): string {
  if (tags.some((tag: string) => Array.from(tag).length > 64)) return 'schedule_tag_too_long';
  return tags.length > 16 ? 'schedule_tags_too_many' : '';
}
