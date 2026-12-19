// Lazy API helpers and deterministic content hashing for plan & decision second opinions.
import { api } from "./api";
import type { PlanTask } from "./feed";
import { MANAGER_HEADER } from "./manager-choice";
import type { TodoAsk } from "./todos";

const PREFIX = "/modules/second-opinion";

export const SECOND_OPINION_FEATURE = "module.second-opinion";

export type SecondOpinionKind = "plan" | "decision";
export type SecondOpinionOutcome = "blocking_found" | "no_blocking_found";
export type FindingSeverity = "blocking" | "concern" | "note";

export interface SecondOpinionDraftTask {
  title?: string;
  prompt?: string;
  machine?: string;
  cwd?: string;
  launcher?: string;
  model?: string;
  effort?: string;
  permission?: string;
  readonly?: boolean;
}

export interface SecondOpinionFinding {
  severity: FindingSeverity;
  title: string;
  detail: string;
  evidence_ref: string;
  what_would_change_decision: string;
}

export interface SecondOpinionFileReceipt {
  path: string;
  sha256: string;
  bytes_read: number;
  truncated?: boolean;
}

export interface SecondOpinionQuota {
  direction_id: string;
  used: number;
  limit: number;
  resets_at: string;
}

export interface SecondOpinionResponse {
  opinion_id: string;
  kind: SecondOpinionKind;
  plan_id?: string;
  todo_id?: string;
  outcome: SecondOpinionOutcome;
  summary: string;
  findings: SecondOpinionFinding[];
  uncovered_scope: string[];
  content_hash: string;
  report_markdown: string;
  provider: string;
  model: string;
  cached: boolean;
  advisory_only: boolean;
  context_files?: SecondOpinionFileReceipt[];
  quota: SecondOpinionQuota;
}

export interface SecondOpinionStatus {
  configured: boolean;
  provider?: string;
  model?: string;
  daily_limit: number;
  provider_repo_allowlist_count: number;
}

export interface SecondOpinionPolicy {
  daily_limit: number;
  provider_repo_allowlist: Record<string, string[]>;
}

export interface SecondOpinionRequest {
  kind: SecondOpinionKind;
  plan_id?: string;
  todo_id?: string;
  draft_tasks?: SecondOpinionDraftTask[];
  focus?: string;
  force_refresh?: boolean;
  lang?: string;
}

const SHA256_K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

/** Pure-JS SHA-256 fallback for insecure contexts or test environments without crypto.subtle. */
export function sha256HexFallback(input: string): string {
  const bytes = new TextEncoder().encode(input);
  const bitLen = bytes.length * 8;
  const padLen = ((bytes.length + 9 + 63) >> 6) << 6;
  const buf = new Uint8Array(padLen);
  buf.set(bytes);
  buf[bytes.length] = 0x80;
  const view = new DataView(buf.buffer);
  view.setUint32(padLen - 8, Math.floor(bitLen / 0x100000000), false);
  view.setUint32(padLen - 4, bitLen >>> 0, false);

  let h0 = 0x6a09e667;
  let h1 = 0xbb67ae85;
  let h2 = 0x3c6ef372;
  let h3 = 0xa54ff53a;
  let h4 = 0x510e527f;
  let h5 = 0x9b05688c;
  let h6 = 0x1f83d9ab;
  let h7 = 0x5be0cd19;
  const w = new Uint32Array(64);

  const rotr = (x: number, n: number) => (x >>> n) | (x << (32 - n));

  for (let offset = 0; offset < padLen; offset += 64) {
    for (let i = 0; i < 16; i++) w[i] = view.getUint32(offset + i * 4, false);
    for (let i = 16; i < 64; i++) {
      const s0 = rotr(w[i - 15]!, 7) ^ rotr(w[i - 15]!, 18) ^ (w[i - 15]! >>> 3);
      const s1 = rotr(w[i - 2]!, 17) ^ rotr(w[i - 2]!, 19) ^ (w[i - 2]! >>> 10);
      w[i] = (w[i - 16]! + s0 + w[i - 7]! + s1) >>> 0;
    }
    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;
    let f = h5;
    let g = h6;
    let h = h7;
    for (let i = 0; i < 64; i++) {
      const S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
      const ch = (e & f) ^ (~e & g);
      const temp1 = (h + S1 + ch + SHA256_K[i]! + w[i]!) >>> 0;
      const S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;
      h = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
    h5 = (h5 + f) >>> 0;
    h6 = (h6 + g) >>> 0;
    h7 = (h7 + h) >>> 0;
  }

  return [h0, h1, h2, h3, h4, h5, h6, h7].map((v) => v.toString(16).padStart(8, "0")).join("");
}

export async function sha256Hex(input: string): Promise<string> {
  if (typeof crypto !== "undefined" && crypto.subtle && typeof crypto.subtle.digest === "function") {
    try {
      const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(input));
      return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, "0")).join("");
    } catch {
      return sha256HexFallback(input);
    }
  }
  return sha256HexFallback(input);
}

/** Canonical draft task fields matching server-side secondopinionadapt.PlanContentHash. */
export function planDraftTasks(tasks: readonly (Pick<PlanTask, "title" | "prompt" | "machine" | "cwd" | "launcher" | "model" | "effort" | "permission" | "readonly"> | SecondOpinionDraftTask)[]): SecondOpinionDraftTask[] {
  return tasks.map((task) => {
    const rawPerm = (task.permission ?? "").trim();
    return {
      title: (task.title ?? "").trim(),
      prompt: (task.prompt ?? "").trim(),
      machine: (task.machine ?? "").trim(),
      cwd: (task.cwd ?? "").trim(),
      launcher: (task.launcher ?? "").trim(),
      model: (task.model ?? "").trim(),
      effort: (task.effort ?? "").trim(),
      permission: rawPerm === "default" ? "" : rawPerm,
      readonly: Boolean(task.readonly),
    };
  });
}

/** Deterministic sha256:<64hex> matching Go secondopinionadapt.PlanContentHash byte-for-byte. */
export async function planContentHash(
  planId: string,
  tasks: readonly (Pick<PlanTask, "title" | "prompt" | "machine" | "cwd" | "launcher" | "model" | "effort" | "permission" | "readonly"> | SecondOpinionDraftTask)[],
): Promise<string> {
  const payload = JSON.stringify({
    kind: "plan",
    plan_id: planId,
    tasks: planDraftTasks(tasks),
  });
  return `sha256:${await sha256Hex(payload)}`;
}

function canonicalAskedAt(raw?: string): string {
  const s = (raw ?? "").trim();
  if (!s) return "";
  const parsed = Date.parse(s);
  if (Number.isNaN(parsed)) return s;
  const sec = Math.floor(parsed / 1000) * 1000;
  const d = new Date(sec);
  if (d.getUTCFullYear() <= 1) return "";
  return d.toISOString().replace(/\.\d{3}Z$/, "Z");
}

/** Deterministic sha256:<64hex> matching Go secondopinionadapt.DecisionContentHash byte-for-byte. */
export async function decisionContentHash(todoId: string, title: string, ask?: TodoAsk): Promise<string> {
  const options = (ask?.options ?? []).map((o) => ({
    label: (o.label ?? "").trim(),
    leads_to: (o.leads_to ?? "").trim(),
  }));
  const payload = JSON.stringify({
    kind: "decision",
    todo_id: todoId,
    asked_at: canonicalAskedAt(ask?.asked_at),
    title: title.trim(),
    question: (ask?.question ?? "").trim(),
    headline: (ask?.headline ?? "").trim(),
    detail: (ask?.detail ?? "").trim(),
    recommend: (ask?.recommend ?? "").trim(),
    why_owner: (ask?.why_owner ?? "").trim(),
    cost_of_waiting: (ask?.cost_of_waiting ?? "").trim(),
    options,
  });
  return `sha256:${await sha256Hex(payload)}`;
}

function managerHeaders(manager?: string): Record<string, string> | undefined {
  return manager ? { [MANAGER_HEADER]: manager } : undefined;
}

export function fetchSecondOpinionStatus(manager?: string): Promise<SecondOpinionStatus> {
  return api<SecondOpinionStatus>(`${PREFIX}/status`, { headers: managerHeaders(manager) });
}

export function requestSecondOpinion(
  req: SecondOpinionRequest,
  manager?: string,
  signal?: AbortSignal,
): Promise<SecondOpinionResponse> {
  return api<SecondOpinionResponse>(`${PREFIX}/review`, {
    method: "POST",
    json: req,
    headers: managerHeaders(manager),
    signal,
  });
}

export function fetchSecondOpinionPolicy(manager?: string): Promise<SecondOpinionPolicy> {
  return api<SecondOpinionPolicy>(`${PREFIX}/policy`, { headers: managerHeaders(manager) });
}

export function updateSecondOpinionPolicy(policy: SecondOpinionPolicy, manager?: string): Promise<SecondOpinionPolicy> {
  return api<SecondOpinionPolicy>(`${PREFIX}/policy`, {
    method: "PUT",
    json: policy,
    headers: managerHeaders(manager),
  });
}
