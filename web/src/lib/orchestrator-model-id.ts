// Whether a model id names the Gemini orchestrator. Its own file because the chat on every first screen reads it
// (lib/model-change.ts), while the rest of orchestrator-models.ts serves only the settings and new-Agent pickers:
// importing that file put all of it on the first screen.

const ORCHESTRATOR_MODEL_RE = /^gemini-(?:pro-)?orchestrator(?:-[a-z0-9-]+)?$/i;

export function isOrchestratorModelId(id: string | undefined | null): boolean {
  const s = id?.trim() ?? "";
  return s !== "" && ORCHESTRATOR_MODEL_RE.test(s);
}
