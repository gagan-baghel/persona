/** Reference-counted mounts: two composers for one key must not make the last cleanup look unmounted. */
export class MountReferences {
  private readonly counts = new Map<string, number>();

  retain(key: string): void {
    this.counts.set(key, (this.counts.get(key) ?? 0) + 1);
  }

  release(key: string): void {
    const count = this.counts.get(key) ?? 0;
    if (count <= 1) this.counts.delete(key);
    else this.counts.set(key, count - 1);
  }

  has(key: string): boolean {
    return (this.counts.get(key) ?? 0) > 0;
  }
}
