// What an agent's composer offers and refuses, by what the session can do (iOS ChatView canPickModel / canClear,
// Android canTypeClaudeCommands): the "/" list. The pictures a message takes are the hub's (lib/image-limits.ts).
import { agentName, sessionAgent } from "./agent-kind";
import { WORKFLOWS_COMMAND } from "./background-panel";
import { lookupActiveDescriptor } from "./driver-store";
import { canSwitchModel, isModelCommand, requestModelPicker } from "./model-switch";
import { hasLoop, LOOP_TEXT } from "./loop-command";
import { sessionCan, activityOf } from "./format";
import { parseSessionClearSupport } from "./session-clear-support-wire";
import type { Machine, Session } from "./types";
import { canPickPermissions, isPermissionsCommand, PERMISSIONS_COMMAND, requestPermissionPicker } from "./permissions-command";

/** Handles local composer picker commands (`/model` -> model panel, `/permissions` -> permission menu) when there are
 *  no attached images. Returns true if a picker opened; false when the text should be sent as a normal message. */
export function openPickerCommand(draftKey: string, text: string, images = 0): boolean {
  if (images > 0) return false;
  return (isModelCommand(text) && requestModelPicker(draftKey)) || (isPermissionsCommand(text) && requestPermissionPicker(draftKey));
}

/** Rows the "/" palette lists at most (cindy's filterSlashCommands). */
export const SLASH_LIMIT = 25;

export const SESSION_CLEAR_FEATURE = "session_clear";

type ClearTarget = Pick<Machine, "online" | "session_clear">;

const CLEARABLE_TERMINAL_AGENTS = new Set(["claude", "codex", "agy"]);

function isClaudeDriver(s: Session): boolean {
  const live = lookupActiveDescriptor(s);
  return live ? live.family?.toLowerCase() === "claude" : (!s.agent || s.agent === "claude");
}

/** Claude Code in a herdr pane: it takes `/model` and legacy literal `/clear` typed into its terminal (Codex, a
 *  compatible CLI, the assistant and the read-only sources have no such commands here). */
export function paneClaude(s: Session | undefined): boolean {
  if (!s || s.assistant || s.source_kind || !s.pane_id) return false;
  if (!isClaudeDriver(s)) return false;
  return sessionCan(s, "send") && sessionCan(s, "terminal");
}

/** An explicitly typed /clear still uses the structured endpoint so the hub can explain a refusal. */
export function canRequestTerminalClear(s: Session | undefined, features?: readonly string[]): boolean {
  if (!features?.includes(SESSION_CLEAR_FEATURE)) return false;
  if (!s || s.assistant || s.archived || s.source_kind || s.read_only_reason || !s.pane_id) return false;
  const live = lookupActiveDescriptor(s);
  if (live) {
    const fam = (live.family ?? "").toLowerCase();
    const clearable = CLEARABLE_TERMINAL_AGENTS.has(fam) || (fam !== "traex" && Boolean(live.uses?.terminal_pane && live.behaviors?.run_here));
    if (!clearable) return false;
  } else if (s.agent && !CLEARABLE_TERMINAL_AGENTS.has(s.agent)) {
    return false;
  }
  return sessionCan(s, "send") && sessionCan(s, "terminal");
}

/** An older hub with the endpoint omits session_clear from its machine inventory. */
export function canClearTerminalSession(s: Session | undefined, features?: readonly string[], target?: ClearTarget): boolean {
  if (!s || !target?.online || !canRequestTerminalClear(s, features)) return false;
  if (target.session_clear !== undefined && parseSessionClearSupport(target.session_clear) !== "supported") return false;
  const st = activityOf(s);
  return st !== "working" && st !== "needs_you" && st !== "offline";
}

/** Claude Code's own commands typed into its terminal (`/context`): not a runtime's session or the assistant, which take
 *  no typed commands, nor another agent's terminal. With no row yet, as before. */
export function claudeTerminal(s: Session | undefined): boolean {
  if (!s) return true;
  if (s.assistant || s.source_kind) return false;
  return isClaudeDriver(s);
}

/** Writable companion runtime (e.g. Antigravity CLI, handles `/compact` natively via `session.send`). */
export function isAgyCompanion(s: Session | undefined): boolean {
  if (!s || s.assistant || s.source_kind !== "runtime" || s.host || !sessionCan(s, "send")) return false;
  const live = lookupActiveDescriptor(s);
  return live ? Boolean(live.dispatch?.companion) : s.agent === "agy";
}

/** An agent's own `/compact`: any terminal agent or writable Antigravity CLI companion, never the assistant or other runtimes. */
function takesTypedCommands(s: Session | undefined): boolean {
  return !s || (!s.assistant && !s.source_kind) || isAgyCompanion(s);
}

/** The agent commands the "/" list shows for `s`: /model wherever the model can switch (the same rule as the model pill,
 *  any runtime that says so included), /compact and /context only where something reads them as commands, /permissions
 *  where the permission picker is (lib/permissions-command.ts), /clear for eligible idle terminal Agents when the hub
 *  and target computer support structured clear (or legacy pane Claude while idle), /loop and /workflows (its Background tasks panel,
 *  #5421) for Claude Code Agents. The agent's own slash commands (`agent`) are labelled with its name, the source the
 *  palette shows on their row. */
export function agentCommands<C extends { text: string; agent?: boolean; source?: string }>(
  all: C[],
  s: Session | undefined,
  features?: readonly string[],
  target?: ClearTarget,
): C[] {
  const st = s ? activityOf(s) : "offline";
  const who = s ? sessionAgent(s) : undefined;
  const name = agentName(who?.agent, who?.label);
  const hasSessionClear = Boolean(features?.includes(SESSION_CLEAR_FEATURE));
  return all
    .filter((c) => {
      const word = c.text.trim();
      if (word === "/model") return st !== "offline" && canSwitchModel(s);
      if (word === "/compact") return takesTypedCommands(s);
      if (word === "/context") return claudeTerminal(s);
      if (word === PERMISSIONS_COMMAND) return canPickPermissions(s);
      if (word === "/clear") {
        if (hasSessionClear) return canClearTerminalSession(s, features, target);
        return paneClaude(s) && st !== "working" && st !== "needs_you" && st !== "offline";
      }
      if (c.text === LOOP_TEXT) return hasLoop(s);
      if (word === WORKFLOWS_COMMAND) return hasLoop(s) && !s?.assistant;
      return true;
    })
    .map((c) => (c.agent ? { ...c, source: name } : c));
}

/** The "/" palette's rows for `query` (what follows the "/"), ranked as cindy ranks them: the command's word (without its
 *  "/") equal to the query, then starting with it, then containing it, each kept in the list's order. Commands whose
 *  description contains the query come after every name hit, so a word in the user's language still finds a command
 *  without moving any name hit. An empty query lists them all. At most `limit`. */
export function rankCommands<C extends { word: string; desc: string }>(all: readonly C[], query: string, limit = SLASH_LIMIT): C[] {
  const q = query.trim().toLowerCase();
  const rank = (c: C) => {
    if (!q) return 0;
    const name = c.word.replace(/^\//, "").toLowerCase();
    if (name === q) return 0;
    if (name.startsWith(q)) return 1;
    if (name.includes(q)) return 2;
    return c.desc.toLowerCase().includes(q) ? 3 : -1;
  };
  return all
    .map((c, i) => ({ c, i, r: rank(c) }))
    .filter((e) => e.r >= 0)
    .sort((a, b) => a.r - b.r || a.i - b.i)
    .slice(0, limit)
    .map((e) => e.c);
}

/** Whether a "/" query should also search the active skill catalog; bare "/" stays command-only. */
export function hasSlashSkillQuery(query: string | null | undefined): boolean {
  return Boolean(query?.trim());
}

/** Rank matching skills for a non-empty "/" keyword query; bare "/" returns no skills. */
export function rankSlashSkills<S extends { name: string; description?: string }>(skills: readonly S[], query: string): S[] {
  if (!hasSlashSkillQuery(query) || !skills.length) return [];
  return rankCommands(
    skills.map((skill) => ({ word: skill.name, desc: skill.description ?? "", skill })),
    query,
    skills.length,
  ).map((entry) => entry.skill);
}
