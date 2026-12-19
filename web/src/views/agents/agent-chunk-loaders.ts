// Shared lazy chunk loaders for Highlights and By-repo agent views so test overrides and LocalAgentsTab
// share the same state without forcing Sidebar to import LocalAgentsTab eagerly on the first screen.
import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { onCredentialChange } from "../../lib/api";
import { reportBoundary } from "../../lib/error-hook";
import { useStore } from "../../lib/store";
import { isChunkError, reloadForStaleChunk } from "../PageBoundary";

let highlightsUnsupported = false;
const highlightsSupportListeners = new Set<() => void>();
const readHighlightsUnsupported = () => highlightsUnsupported;
const subHighlightsUnsupported = (f: () => void) => {
  highlightsSupportListeners.add(f);
  return () => {
    highlightsSupportListeners.delete(f);
  };
};

export function markHighlightsUnsupported() {
  if (highlightsUnsupported) return;
  highlightsUnsupported = true;
  highlightsSupportListeners.forEach((f) => f());
}

onCredentialChange(() => {
  if (!highlightsUnsupported) return;
  highlightsUnsupported = false;
  highlightsSupportListeners.forEach((f) => f());
});

/** Tests: clear any cached 404 fallback state for the Highlights endpoint. */
export function resetHighlightsUnsupportedForTest() {
  highlightsUnsupported = false;
  highlightsSupportListeners.forEach((f) => f());
}

export function useHighlightsEnabled(): boolean {
  const on = useStore((s) => s.assistant?.agents_highlights === true);
  const unsupported = useSyncExternalStore(subHighlightsUnsupported, readHighlightsUnsupported, () => false);
  return on && !unsupported;
}

type HighlightsMod = typeof import("./HighlightsList");
let highlightsLoader: () => Promise<HighlightsMod> = () => import("./HighlightsList");
let loadedHighlights: HighlightsMod | null = null;
let loadingHighlights: Promise<HighlightsMod> | null = null;

/** Tests: override the lazy Highlights chunk loader and reset its cache. */
export function setHighlightsLoaderForTest(loader: (() => Promise<HighlightsMod>) | null) {
  highlightsLoader = loader ?? (() => import("./HighlightsList"));
  loadedHighlights = null;
  loadingHighlights = null;
}

export function useHighlightsModule(enabled: boolean): {
  mod: HighlightsMod | null;
  error: { message: string; chunk: boolean } | null;
  retry: () => void;
} {
  const [mod, setMod] = useState<HighlightsMod | null>(() => loadedHighlights);
  const [error, setError] = useState<{ message: string; chunk: boolean } | null>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!enabled || mod) return;
    let live = true;
    const req = (loadingHighlights ??= highlightsLoader().then((m) => {
      loadedHighlights = m;
      return m;
    }));
    req.then(
      (m) => {
        if (live) {
          setError(null);
          setMod(m);
        }
      },
      (err: unknown) => {
        if (loadingHighlights === req) loadingHighlights = null;
        if (reloadForStaleChunk(err)) return;
        const chunk = isChunkError(err);
        reportBoundary(err, "sidebar_agent_highlights", chunk);
        if (live) setError({ message: err instanceof Error ? err.message : String(err), chunk });
      },
    );
    return () => {
      live = false;
    };
  }, [enabled, mod, attempt]);
  const retry = useCallback(() => {
    setError(null);
    setAttempt((n) => n + 1);
  }, []);
  return enabled ? { mod, error, retry } : { mod: null, error: null, retry };
}

type AgentReposMod = typeof import("../../lib/agent-repos");
let agentReposLoader: () => Promise<AgentReposMod> = () => import("../../lib/agent-repos");
let loadedAgentRepos: AgentReposMod | null = null;
let loadingAgentRepos: Promise<AgentReposMod> | null = null;

/** Tests: override the dynamic chunk loader and reset its cache. */
export function setAgentReposLoaderForTest(loader: (() => Promise<AgentReposMod>) | null) {
  agentReposLoader = loader ?? (() => import("../../lib/agent-repos"));
  loadedAgentRepos = null;
  loadingAgentRepos = null;
}

export function useAgentReposModule(enabled: boolean): {
  mod: AgentReposMod | null;
  error: { message: string; chunk: boolean } | null;
  retry: () => void;
} {
  const [mod, setMod] = useState<AgentReposMod | null>(() => loadedAgentRepos);
  const [error, setError] = useState<{ message: string; chunk: boolean } | null>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!enabled || mod) return;
    let live = true;
    const req = (loadingAgentRepos ??= agentReposLoader().then((m) => {
      loadedAgentRepos = m;
      return m;
    }));
    req.then(
      (m) => {
        if (live) {
          setError(null);
          setMod(m);
        }
      },
      (err: unknown) => {
        if (loadingAgentRepos === req) loadingAgentRepos = null;
        if (reloadForStaleChunk(err)) return;
        const chunk = isChunkError(err);
        reportBoundary(err, "sidebar_agent_repos", chunk);
        if (live) setError({ message: err instanceof Error ? err.message : String(err), chunk });
      },
    );
    return () => {
      live = false;
    };
  }, [enabled, mod, attempt]);
  const retry = useCallback(() => {
    setError(null);
    setAttempt((n) => n + 1);
  }, []);
  return enabled ? { mod, error, retry } : { mod: null, error: null, retry };
}
