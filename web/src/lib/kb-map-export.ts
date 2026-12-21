// The topic tree as Markdown (Labs, kb_topic_tree): the map's topics, subtopics and points as a document the person can
// keep, edit or paste anywhere. Read only: it is built from the map already drawn, nothing is read from the hub.
import { t } from "../i18n";
import type { MapNode } from "./kb-map";
import { pointDay, pointKindLabel, pointSources } from "./kb-points";

const heading = (level: number, text: string) => (level <= 6 ? `${"#".repeat(level)} ${text}` : `**${text}**`);
/** The map's closed "Other" bucket of loose points is a drawing aid: its points belong to the node above it. */
const isOther = (n: MapNode) => n.id.endsWith("/~other");

function pointLine(n: MapNode): string {
  const p = n.point!;
  const names = pointSources(p, n.links).map((s) => s.name);
  const tail = [p.why ? (p.kind === "pitfall" ? t("lib-kb-map.md_cause", { text: p.why }) : t("lib-kb-map.md_reason", { text: p.why })) : "",
    names.length ? t("lib-kb-map.md_sources", { names: names.join(", ") }) : "", p.when ? t("lib-kb-map.md_confirmed", { day: pointDay(p.when) }) : ""].filter(Boolean);
  return `- **${pointKindLabel(p.kind)}**: ${p.text.replace(/\s*\n\s*/g, " ")}${tail.length ? ` (${tail.join("; ")})` : ""}`;
}

function topic(n: MapNode, level: number, out: string[]) {
  out.push(heading(level, n.title), "");
  if (n.body) out.push(n.body, "");
  const loose = n.kids.flatMap((k) => (isOther(k) ? k.kids : k.point ? [k] : [])).filter((k) => k.point);
  if (loose.length) out.push(...loose.map(pointLine), "");
  for (const k of n.kids) if (k.isTopic && !isOther(k)) topic(k, level + 1, out);
}

/** The whole tree: the map's title, then every topic as a heading (a subtopic is a heading below its topic), its one line
 *  and its points, each with its kind, reason, sources and day. */
export function topicTreeMarkdown(root: MapNode): string {
  const out = [heading(1, root.title), ""];
  for (const k of root.kids) topic(k, 2, out);
  return `${out.join("\n").replace(/\n{3,}/g, "\n\n").trimEnd()}\n`;
}

/** A file name for the export: `knowledge-topics-YYYY-MM-DD.md`. */
export function exportName(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `knowledge-topics-${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}.md`;
}
