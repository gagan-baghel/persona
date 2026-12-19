// Descriptive picker eligibility; the hub re-attests before execution.
import { managedProvider } from "./compatibility";
import { assistantEngineId } from "./assistant-execution";
import type { Launcher } from "./types";

export function launcherSupervisionPolicy(target: Launcher): boolean {
  if (!target.name || target.name.startsWith("persona_ext_")) return false;
  const native = !target.source || ["zshrc", "path", "builtin"].includes(target.source) || managedProvider(target.source);
  const agent = target.agent_type || target.agent;
  if (native && (!agent || agent === "claude" || agent === "codex")) return true;
  return Boolean(target.assistant && target.supervision_policy);
}

/** Whether a synthetic `execution:<channel>:<runtime>` route can carry a supervised conversation's work. The route runs
 *  on the launcher alias the hub gives its (runtime, channel) — a managed launcher (`lib/execution.ts`
 *  passthroughModelProviders), which `launcherSupervisionPolicy` attests for a Persona-managed provider whose agent is
 *  claude or codex. The node's `assistant.segment.check` attests the same for such an alias
 *  (`policy := agent == "claude" || agent == "codex"`), so every other runtime's route stays off, as the hub would
 *  refuse the switch. A direction leader on an attested one keeps the route it runs on pickable. */
export function routeSupervisionPolicy(runtime: string | undefined): boolean {
  if (!runtime?.trim()) return false; // a route with no runtime attests nothing (agentId("") would read as Claude)
  const engine = assistantEngineId(runtime);
  return engine === "claude" || engine === "codex";
}
