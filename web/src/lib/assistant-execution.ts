import { markId, sessionAgent } from "./agent-kind";
import { managedProvider } from "./compatibility";
import type { Launcher, Session } from "./types";

/** Normalizes a runtime/agent identifier for assistant cross-engine comparisons, aligning with server `assistantKind`. */
export const assistantEngineId = (raw: string | undefined | null): string => {
  const id = markId(raw);
  return id === "ohmypi" ? "omp" : id;
};

/** Whether a launcher is a runtime-sourced connection (neither native machine launcher nor Persona-managed provider). */
export const isRuntimeLauncher = (target: Pick<Launcher, "source">): boolean =>
  !managedProvider(target.source) && !["", "zshrc", "path", "builtin"].includes(target.source ?? "");

/** A runtime connection cannot resume a native transcript of the same engine,
 * nor another runtime's session. Different connection identity needs staging. */
export function assistantSwitchNeeded(session: Session, target: Launcher, engine: string): boolean {
  if (session.launcher === target.name) return false;
  if (session.launcher?.startsWith("agy@") || target.name.startsWith("agy@")) return true;
  if (assistantEngineId(sessionAgent(session).agent || "claude") !== assistantEngineId(engine)) return true;
  if (session.launcher?.startsWith("persona_ext_") || target.name.startsWith("persona_ext_")) return true;
  const runtimeTarget = isRuntimeLauncher(target);
  if (session.source_kind === "runtime") {
    // Local wrappers and managed channels share the AGY companion. The hub checks the target before saving.
    if (session.source_instance_id === "agy" && assistantEngineId(engine) === "agy" && !runtimeTarget) return false;
    return !runtimeTarget || session.source_instance_id !== target.source;
  }
  return runtimeTarget;
}
