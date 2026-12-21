// What a topic, a subtopic or a group of topics stands on (Labs, kb_topic_tree): its points and the entries (chat
// summaries, projects) they came from, counted, so the map and the topic page can say "12 points from 4 sources" and open
// each source. Only sources the topic's detail names are counted, as `pointSources` has it: no raw ids on the page.
import type { KBEntry } from "./kb";
import { pointSources, type TopicPoint } from "./kb-points";

export interface SourceTally {
  entry: KBEntry;
  /** how many of the points came from it */
  points: number;
}

export interface Support {
  points: number;
  /** the named sources, the one behind most points first */
  sources: SourceTally[];
}

/** The points with the links of the topic each belongs to. */
export type SupportInput = { point: TopicPoint; links?: KBEntry[] | null };

export function supportOf(items: readonly SupportInput[]): Support {
  const by = new Map<string, SourceTally>();
  for (const { point, links } of items) {
    for (const entry of pointSources(point, links)) {
      const key = `${entry.kind}/${entry.id}`;
      const cur = by.get(key);
      if (cur) cur.points++;
      else by.set(key, { entry, points: 1 });
    }
  }
  const sources = [...by.values()].sort((a, b) => b.points - a.points || a.entry.name.localeCompare(b.entry.name));
  return { points: items.length, sources };
}
