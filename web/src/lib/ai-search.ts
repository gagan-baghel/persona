// Client library for click-triggered AI semantic session search in the Command Palette.
// Prioritizes fast, low-cost models by default, honors server-configured model exclusions,
// and collects rich candidate metadata for the backend's 2-stage hybrid + LLM reranker.
import { api } from "./api";
import { activityOf, sessionTitle } from "./format";
import { machineWithHub } from "./mesh";
import { plainMarkdown } from "./plain-markdown";
import { byTime } from "./times";
import type { Machine, Session } from "./types";
import { spaceLabel } from "./space-name";

export const AI_SEARCH_MODEL_STORAGE_KEY = "persona.aiSearchModel.v1";
export const AI_SEARCH_AUTO_MODEL_ID = "__auto__";
export const AI_SEARCH_LOCAL_MODEL_ID = "local-hybrid";
export const AI_SEARCH_MAX_CANDIDATES = 400;

export interface AiSearchModelOption {
  id: string;
  label: string;
  provider: string;
  model: string;
  default?: boolean;
  source?: string;
}

export interface AiSearchModelsResponse {
  models: AiSearchModelOption[];
  default_model_id: string;
  blocked_families: string[];
}

export interface AiSearchCandidate {
  id: string;
  machine_id?: string;
  session_id?: string;
  title?: string;
  space?: string;
  cwd?: string;
  branch?: string;
  agent?: string;
  state?: string;
  snippet?: string;
  updated_at?: string;
  assistant?: boolean;
}

export interface AiSearchMatch {
  id: string;
  machine_id?: string;
  session_id?: string;
  title?: string;
  space?: string;
  updated_at?: string;
  assistant?: boolean;
  score: number;
  confidence: number;
  reason?: string;
  match_fields?: string[];
}

export interface AiSearchResponse {
  engine: "llm" | "local-hybrid";
  model_id?: string;
  model_label?: string;
  took_ms: number;
  cached?: boolean;
  fallback_reason?: string;
  matches: AiSearchMatch[];
}

export interface AiSearchRunParams {
  query: string;
  modelId?: string;
  limit?: number;
  bypassCache?: boolean;
  allowFallback?: boolean;
  candidates: AiSearchCandidate[];
}

function matchesBlockedFamily(text: string, blockedFamilies: readonly string[] = []): boolean {
  if (blockedFamilies.length === 0) return false;
  const low = text.toLowerCase();
  return blockedFamilies.some((fam) => {
    const tok = fam.trim().toLowerCase();
    return tok !== "" && low.includes(tok);
  });
}

export function isAllowedAiSearchModel(
  model: Pick<AiSearchModelOption, "id" | "label" | "provider" | "model">,
  blockedFamilies: readonly string[] = [],
): boolean {
  const combined = `${model.id} ${model.label} ${model.provider} ${model.model}`;
  return !matchesBlockedFamily(combined, blockedFamilies);
}

function modelPriority(m: Pick<AiSearchModelOption, "id" | "label" | "provider" | "model">): number {
  const text = `${m.model} ${m.provider} ${m.label}`.toLowerCase();
  if (text.includes("deepseek")) {
    return text.includes("flash") || text.includes("chat") ? 0 : 1;
  }
  if (text.includes("gemini") && text.includes("flash")) return 2;
  if (text.includes("qwen") && (text.includes("flash") || text.includes("turbo"))) return 3;
  if (text.includes("haiku")) return 4;
  if (text.includes("mini") || text.includes("nano") || text.includes("lite") || text.includes("turbo")) return 5;
  if (text.includes("qwen")) return 6;
  if (text.includes("kimi") || text.includes("moonshot")) return 7;
  if (text.includes("glm")) return 8;
  if (text.includes("ollama")) return 9;
  if (text.includes("opus") || text.includes("o1") || text.includes("o3") || text.includes("thinking")) return 20;
  return 12;
}

export function filterAndOrderAiSearchModels(
  models: readonly AiSearchModelOption[],
  blockedFamilies: readonly string[] = [],
): AiSearchModelOption[] {
  const seen = new Set<string>();
  const allowed: AiSearchModelOption[] = [];
  for (const m of models) {
    if (!m?.id || seen.has(m.id) || !isAllowedAiSearchModel(m, blockedFamilies)) continue;
    seen.add(m.id);
    allowed.push({ ...m, default: false });
  }
  allowed.sort((a, b) => modelPriority(a) - modelPriority(b) || a.label.localeCompare(b.label));
  if (allowed.length > 0) {
    allowed[0]!.default = true;
  }
  return allowed;
}

export function readPreferredAiSearchModel(blockedFamilies: readonly string[] = []): string {
  try {
    const saved = localStorage.getItem(AI_SEARCH_MODEL_STORAGE_KEY)?.trim() ?? "";
    if (!saved || matchesBlockedFamily(saved, blockedFamilies)) return "";
    return saved;
  } catch {
    return "";
  }
}

export function savePreferredAiSearchModel(modelId: string, blockedFamilies: readonly string[] = []) {
  const cleaned = modelId.trim();
  if (cleaned && matchesBlockedFamily(cleaned, blockedFamilies)) return;
  try {
    if (!cleaned) localStorage.removeItem(AI_SEARCH_MODEL_STORAGE_KEY);
    else localStorage.setItem(AI_SEARCH_MODEL_STORAGE_KEY, cleaned);
  } catch {
    // Ignore storage quota restrictions.
  }
}

export function resolveSelectedAiSearchModel(
  models: readonly AiSearchModelOption[],
  preferredId: string,
  serverDefaultId = "",
  blockedFamilies: readonly string[] = [],
): string {
  if (preferredId === AI_SEARCH_LOCAL_MODEL_ID) return AI_SEARCH_LOCAL_MODEL_ID;
  if (models.length === 0) return AI_SEARCH_LOCAL_MODEL_ID;
  if (preferredId === AI_SEARCH_AUTO_MODEL_ID) {
    return models.length >= 2 ? AI_SEARCH_AUTO_MODEL_ID : models[0]!.id;
  }
  if (preferredId && !matchesBlockedFamily(preferredId, blockedFamilies)) {
    const exact = models.find((m) => m.id === preferredId || m.model === preferredId);
    if (exact) return exact.id;
  }
  if (serverDefaultId === AI_SEARCH_LOCAL_MODEL_ID) return AI_SEARCH_LOCAL_MODEL_ID;
  if (serverDefaultId && !matchesBlockedFamily(serverDefaultId, blockedFamilies)) {
    const srv = models.find((m) => m.id === serverDefaultId);
    if (srv) return srv.id;
  }
  return models.find((m) => m.default)?.id ?? models[0]!.id;
}

function cleanSnippet(raw: string | undefined): string {
  if (!raw) return "";
  const plain = plainMarkdown(raw).replace(/\s+/g, " ").trim();
  return plain.length > 160 ? `${plain.slice(0, 160)}…` : plain;
}

function quickClientRelevance(query: string, cand: AiSearchCandidate): number {
  const q = query.trim().toLowerCase();
  if (!q) return 0;
  const hay = `${cand.title} ${cand.space ?? ""} ${cand.cwd ?? ""} ${cand.snippet ?? ""} ${cand.agent ?? ""}`.toLowerCase();
  if (!hay) return 0;
  let score = 0;
  if (hay.includes(q)) score += 10;
  const tokens = q.split(/[\s,，。；;/_-]+/).filter((tok) => tok.length >= 2);
  for (const tok of tokens) {
    if (hay.includes(tok)) score += 3;
  }
  // CJK character bigrams so unspaced Chinese queries recall historical sessions accurately.
  const cjkRuns = q.match(/[\u3400-\u9fff\u3040-\u30ff]+/g) ?? [];
  for (const run of cjkRuns) {
    if (run.length === 1) {
      if (hay.includes(run)) score += 1;
      continue;
    }
    for (let i = 0; i < run.length - 1; i++) {
      if (hay.includes(run.slice(i, i + 2))) score += 1.5;
    }
  }
  return score;
}

export function collectAiSearchCandidates(
  sessions: readonly Session[],
  assistantConversations: readonly Session[],
  machines: readonly Machine[],
  preferTab = false,
  query = "",
): AiSearchCandidate[] {
  const allAgents: AiSearchCandidate[] = [];
  const allAssistant: AiSearchCandidate[] = [];
  const seen = new Set<string>();

  for (const s of sessions) {
    const id = `s:${s.machine_id}/${s.session_id}`;
    if (seen.has(id)) continue;
    seen.add(id);
    const machineName = machineWithHub(s.machine_id, machines as Machine[]);
    const space = [machineName, spaceLabel(s), s.slot_name].filter(Boolean).join(" / ");
    allAgents.push({
      id,
      machine_id: s.machine_id,
      session_id: s.session_id,
      title: sessionTitle(s, preferTab),
      space,
      cwd: s.cwd || undefined,
      agent: s.agent_label || s.agent || undefined,
      state: activityOf(s),
      snippet: cleanSnippet(s.last_text),
      updated_at: s.updated_at || undefined,
      assistant: false,
    });
  }

  for (const c of assistantConversations) {
    const id = `j:${c.session_id}`;
    if (seen.has(id)) continue;
    seen.add(id);
    allAssistant.push({
      id,
      machine_id: c.machine_id,
      session_id: c.session_id,
      title: c.title || "Persona",
      space: "Persona",
      state: activityOf(c),
      snippet: cleanSnippet(c.last_text),
      updated_at: c.updated_at || undefined,
      assistant: true,
    });
  }

  allAgents.sort((a, b) => byTime(b.updated_at ?? "", a.updated_at ?? ""));
  allAssistant.sort((a, b) => byTime(b.updated_at ?? "", a.updated_at ?? ""));

  const combined = [...allAgents, ...allAssistant];
  if (combined.length <= AI_SEARCH_MAX_CANDIDATES) {
    return combined;
  }

  const out: AiSearchCandidate[] = [];
  const picked = new Set<string>();
  const add = (cand: AiSearchCandidate) => {
    if (picked.has(cand.id) || out.length >= AI_SEARCH_MAX_CANDIDATES) return;
    picked.add(cand.id);
    out.push(cand);
  };

  // 1. Recall query-matching historical sessions first so older sessions beyond the recency cap stay searchable.
  if (query.trim()) {
    const lexicalQuota = Math.floor(AI_SEARCH_MAX_CANDIDATES * 0.4);
    const scored = combined
      .map((cand) => ({ cand, score: quickClientRelevance(query, cand) }))
      .filter((item) => item.score > 0)
      .sort((a, b) => b.score - a.score || byTime(b.cand.updated_at ?? "", a.cand.updated_at ?? ""));
    for (const item of scored) {
      if (out.length >= lexicalQuota) break;
      add(item.cand);
    }
  }

  // 2. Guarantee recent Persona assistant conversations are never starved by large agent session lists.
  const assistantQuota = Math.min(24, allAssistant.length);
  for (let i = 0; i < assistantQuota; i++) {
    add(allAssistant[i]!);
  }

  // 3. Fill remaining slots with the most recently updated sessions across agents and assistant threads.
  for (const cand of allAgents) {
    if (out.length >= AI_SEARCH_MAX_CANDIDATES) break;
    add(cand);
  }
  for (const cand of allAssistant) {
    if (out.length >= AI_SEARCH_MAX_CANDIDATES) break;
    add(cand);
  }

  return out;
}

export async function fetchAiSearchModels(signal?: AbortSignal): Promise<AiSearchModelsResponse> {
  const raw = await api<AiSearchModelsResponse>("/assistant/ai-search/models", { signal });
  const blockedFamilies = Array.isArray(raw?.blocked_families) ? raw.blocked_families : [];
  const models = filterAndOrderAiSearchModels(raw?.models ?? [], blockedFamilies);
  const defaultId = resolveSelectedAiSearchModel(models, "", raw?.default_model_id ?? "", blockedFamilies);
  return {
    models,
    default_model_id: defaultId,
    blocked_families: blockedFamilies,
  };
}

export async function runAiSessionSearch(
  params: AiSearchRunParams,
  signal?: AbortSignal,
): Promise<AiSearchResponse> {
  const modelId = params.modelId?.trim() ?? "";
  const raw = await api<AiSearchResponse>("/assistant/ai-search", {
    method: "POST",
    signal,
    json: {
      query: params.query.trim(),
      ...(modelId ? { model_id: modelId } : {}),
      limit: params.limit ?? 10,
      ...(params.bypassCache ? { bypass_cache: true } : {}),
      ...(params.allowFallback ? { allow_fallback: true } : {}),
      candidates: params.candidates.slice(0, AI_SEARCH_MAX_CANDIDATES),
    },
  });
  return {
    engine: raw?.engine === "llm" ? "llm" : "local-hybrid",
    model_id: raw?.model_id,
    model_label: raw?.model_label,
    took_ms: typeof raw?.took_ms === "number" && Number.isFinite(raw.took_ms) ? raw.took_ms : 0,
    cached: Boolean(raw?.cached),
    fallback_reason: raw?.fallback_reason,
    matches: Array.isArray(raw?.matches) ? raw.matches : [],
  };
}
