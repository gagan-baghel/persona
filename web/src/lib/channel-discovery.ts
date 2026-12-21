// What a channel's model discovery keeps (docs/assistant/execution-spec.md "Model discovery"): the include / exclude
// name patterns and default thinking levels Settings edits, and the hub's report of the last refresh, read here into
// the one sentence Settings shows. The hub decides what is kept; this only reads and writes the fields.
import type { DiscoveryReport, ModelDiscover } from "./execution";

/** One pattern a line, as Settings shows a list of patterns. */
export const patternsText = (patterns?: string[]): string => (patterns ?? []).join("\n");

/** The patterns typed one a line (or separated by commas): trimmed, empty lines and repeats dropped, in order. */
export function parsePatterns(text: string): string[] {
  const out: string[] = [];
  for (const raw of text.split(/[\n,]/)) {
    const p = raw.trim();
    if (p && !out.includes(p)) out.push(p);
  }
  return out;
}

/** discover with the filter and default levels set, leaving out what is empty so an untouched channel saves as before. */
export function withDiscoveryRules(
  discover: ModelDiscover | undefined,
  rules: { include: string[]; exclude: string[]; efforts: string[]; default_effort: string },
): ModelDiscover {
  const { include: _i, exclude: _e, efforts: _f, default_effort: _d, ...rest } = discover ?? { path: "/v1/models" };
  const next: ModelDiscover = { ...rest, path: rest.path || "/v1/models" };
  if (rules.include.length) next.include = rules.include;
  if (rules.exclude.length) next.exclude = rules.exclude;
  if (rules.efforts.length) {
    next.efforts = rules.efforts;
    if (rules.efforts.includes(rules.default_effort)) next.default_effort = rules.default_effort;
  }
  return next;
}

/** Whether a channel has any discovery rule set, for the collapsed group's summary. */
export const hasDiscoveryRules = (d?: ModelDiscover): boolean =>
  !!(d?.include?.length || d?.exclude?.length || d?.efforts?.length);

/** How the last refresh went, as Settings says it: "ok" when nothing was left out, "over" when the limit cut it. */
export function discoveryOutcome(r?: DiscoveryReport | null): "none" | "ok" | "over" {
  if (!r) return "none";
  return r.over_limit && r.over_limit > 0 ? "over" : "ok";
}
