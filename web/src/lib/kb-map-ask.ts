// "Ask Persona about this topic" (Labs, kb_topic_tree): what a topic, or one subtopic of it, hands to Persona's main
// conversation as a context card (the "Add as context" entry in views/link/handoff.ts, no new protocol). The card holds
// the topic's name, where the subtopic sits and its points, so the first question needs no copying of words.
import { t } from "../i18n";
import { href } from "./router";
import { newContext, type ContextRef } from "./links";
import { pointKindLabel, type PointGroup, type TopicPoint } from "./kb-points";

/** The most points, and the most characters in all, one card carries (a point is 200 characters at most). */
export const ASK_MAX_POINTS = 30;
export const ASK_MAX_CHARS = 4000;

function pointLine(p: TopicPoint): string {
  return `- [${pointKindLabel(p.kind)}] ${p.text}${p.why ? ` (${p.why})` : ""}`;
}

/** Every point of a group, its subtopics' too, the group's own first. */
function allPoints(g: PointGroup): TopicPoint[] {
  return [...g.points, ...g.groups.flatMap(allPoints)];
}

/** The card for one topic or subtopic. `way` is the names from the topic down to it ([topic] for the topic itself). */
export function topicAskContext(id: string, way: string[], points: readonly TopicPoint[], oneLine?: string): ContextRef {
  const lines: string[] = [];
  let size = 0;
  for (const p of points.slice(0, ASK_MAX_POINTS)) {
    const line = pointLine(p);
    if (size + line.length > ASK_MAX_CHARS) break;
    lines.push(line);
    size += line.length + 1;
  }
  const more = points.length - lines.length;
  const head = [way.join(" › "), oneLine ? oneLine : ""].filter(Boolean).join("\n");
  const body = [head, lines.join("\n"), more > 0 ? t("lib-kb-map.ask_more", { count: more }) : ""].filter(Boolean).join("\n\n");
  return newContext("context", t("lib-kb-map.ask_context_title", { name: way[way.length - 1] }), href({ name: "kb", kind: "topics", id }), body);
}

/** The card for a subtopic group of a topic page. */
export function groupAskContext(id: string, topicName: string, g: PointGroup): ContextRef {
  return topicAskContext(id, [topicName, ...g.path], allPoints(g));
}
