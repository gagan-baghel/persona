// The user's own model groups (docs/web/web.md "The user's own groups"; Settings › Models › Connections › Model groups,
// views/settings/ModelGroups.tsx): rules the model panel tries before the series it recognizes by itself
// (lib/model-families.ts), for the models a gateway names its own way. This is only what a rule is and what it matches;
// the list this browser keeps, and the hook that follows it, are the panel's store's (ui/model-panel/store.ts), beside
// its favorites. A rule's `match` is a pattern in which `*` stands for any text and every other character for itself, in
// any case, and it must fit one of a model's texts (ruleTexts) whole. The first rule that matches puts the model under
// `group`.

export interface ModelGroupRule {
  /** `*` for any text; any case; the whole of a text must fit. */
  match: string;
  /** The group's name, as the panel's header shows it. */
  group: string;
}

/** What a rule is tried on: one of the panel's models (lib/model-families.ts FamilyModelRef). */
export interface RuleSubject {
  id: string;
  name?: string;
  /** What an alias stands for (`opus` → `claude-opus-5-5`). */
  resolved?: string;
  /** A model listed once per thinking level (lib/model-panel.ts EffortVariants): its ID without the level. */
  variants?: { base: string };
}

/** Rules kept, and the longest pattern and group name. */
export const MODEL_GROUP_RULES_MAX = 100;
export const MODEL_GROUP_MATCH_MAX = 120;
export const MODEL_GROUP_NAME_MAX = 40;

const NONE: readonly ModelGroupRule[] = Object.freeze([]);
const CONTROL = /\p{Cc}/u;

/** One rule as a list may hold it: both fields trimmed, present, within the limits and free of control characters;
 *  undefined otherwise. */
export function cleanModelGroupRule(r: unknown): ModelGroupRule | undefined {
  const o = r && typeof r === "object" ? (r as Record<string, unknown>) : {};
  const match = typeof o.match === "string" ? o.match.trim() : "";
  const group = typeof o.group === "string" ? o.group.trim() : "";
  if (!match || !group || [...match].length > MODEL_GROUP_MATCH_MAX || [...group].length > MODEL_GROUP_NAME_MAX) return undefined;
  if (CONTROL.test(match) || CONTROL.test(group)) return undefined;
  return { match, group };
}

/** What a stored or edited list may hold: its clean rules (cleanModelGroupRule), no more than the most; anything else
 *  is left out. */
export function cleanModelGroupRules(list: unknown): readonly ModelGroupRule[] {
  if (!Array.isArray(list)) return NONE;
  const out: ModelGroupRule[] = [];
  for (const r of list) {
    if (out.length >= MODEL_GROUP_RULES_MAX) break;
    const rule = cleanModelGroupRule(r);
    if (rule) out.push(rule);
  }
  return out.length ? out : NONE;
}

/** Whether `text` fits `pattern` (both lowercased): `*` takes any run of characters, the rest must match one for one.
 *  It only ever backs up to the last `*`, so it takes at most (pattern length + 1) × (text length + 1) steps whatever
 *  the pattern, where a regular expression built from one could backtrack exponentially. `count`, when given, adds one
 *  per step (the tests read it). */
export function fits(pattern: string, text: string, count?: { steps: number }): boolean {
  let p = 0;
  let s = 0;
  let star = -1;
  let from = 0;
  while (s < text.length) {
    if (count) count.steps++;
    if (p < pattern.length && pattern[p] === "*") {
      star = p++;
      from = s;
    } else if (p < pattern.length && pattern[p] === text[s]) {
      p++;
      s++;
    } else if (star >= 0) {
      p = star + 1;
      s = ++from;
    } else {
      return false;
    }
  }
  while (p < pattern.length && pattern[p] === "*") p++;
  return p === pattern.length;
}

/** The texts a rule is tried on, lowercased. A model listed once per thinking level is tried by its ID without the
 *  level alone, so it stays in one group whichever level its row stands for (the row's own ID changes with the level);
 *  any other model by its ID, what it resolves to (an alias's model), both of them also after their last `/` (a
 *  gateway's vendor path dropped), and its name. */
function ruleTexts(model: RuleSubject): string[] {
  const out: string[] = [];
  const add = (text: string | undefined, path: boolean) => {
    const v = text?.trim().toLowerCase();
    if (!v) return;
    if (!out.includes(v)) out.push(v);
    const bare = path ? v.slice(v.lastIndexOf("/") + 1) : "";
    if (bare && !out.includes(bare)) out.push(bare);
  };
  if (model.variants?.base?.trim()) {
    add(model.variants.base, true);
  } else {
    add(model.id, true);
    add(model.resolved, true);
    add(model.name, false);
  }
  return out;
}

/** The group the first matching rule gives `model`; undefined when no rule matches (or there are none). */
export function ruleGroup(rules: readonly ModelGroupRule[] | undefined, model: RuleSubject): string | undefined {
  if (!rules?.length) return undefined;
  const texts = ruleTexts(model);
  for (const r of rules) {
    const pattern = r.match.toLowerCase();
    if (texts.some((text) => fits(pattern, text))) return r.group;
  }
  return undefined;
}
