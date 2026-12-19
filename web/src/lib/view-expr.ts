// UI v14 deterministic pure TypeScript `$expr` evaluator & bounded `View.model` engine (RFC 4.2, ADR-5).
// Exact parity with `sdk/go/wire/expr.go`:
// - All 28 allowlisted pure ops:
//   Arithmetic: add, sub, mul, div, mod, round, clamp, min, max
//   Comparison & logic: eq, ne, lt, lte, gt, gte, and, or, not, if
//   String & formatting: fmt, concat, fixed, percent
//   Array & lookup: get, len, map, index, lookup
// - Max AST depth 8, max 200 AST nodes, max 16 args per call, single-level `map` only.
// - Prototype-chain rejection (`__proto__`, `constructor`, `prototype`) on all paths, keys, and models.
// - `< 1 ms` evaluation budget guard + safe static fallback on error, non-finite numbers, or division by 0.
import { colorOf } from "./extension-ui-colors";
import { TONES } from "./extension-tone";
import type { UITone } from "./extension-ui-slots";
import type { UIColor } from "./extension-ui-v6";

export const DATA_MODEL_BYTES_MOST = 32 * 1024;
export const DATA_MODEL_KEYS_MOST = 128;
export const DATA_MODEL_DEPTH_MOST = 4;
export const DATA_MODEL_ARRAY_MOST = 256;
export const DATA_MODEL_STRING_MOST = 2000;

export const EXPR_DEPTH_MOST = 8;
export const EXPR_NODES_MOST = 200;
export const EXPR_ARGS_MOST = 16;
export const SET_ACTION_KEYS_MOST = 16;
/** Single-expression wall-clock budget in milliseconds (RFC 4.2: < 1 ms). */
export const EXPR_BUDGET_MS = 1;

export const EXPR_OPS = [
  "add", "sub", "mul", "div", "mod", "round", "clamp", "min", "max",
  "eq", "ne", "lt", "lte", "gt", "gte", "and", "or", "not", "if",
  "fmt", "concat", "fixed", "percent",
  "get", "len", "map", "index", "lookup",
] as const;

export type ExprOp = (typeof EXPR_OPS)[number];

const ALLOWLISTED_OPS: ReadonlySet<string> = new Set(EXPR_OPS);
const FORBIDDEN_PROTO_KEYS: ReadonlySet<string> = new Set(["__proto__", "constructor", "prototype"]);

export type ExprValue = string | number | boolean | null | ExprValue[] | { [key: string]: ExprValue };
export type DataModelMap = Record<string, unknown>;

export interface ExprObject {
  $expr: unknown[];
}

export interface ExprCheckResult {
  ok: true;
  nodes: number;
}
export interface ExprCheckError {
  ok: false;
  error: string;
}

export interface EvalResult<T = unknown> {
  ok: boolean;
  value: T;
  error?: string;
  elapsedMs: number;
}

const isPlainObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" && v !== null && !Array.isArray(v);

const hasOwn = (obj: object, key: string): boolean => Object.prototype.hasOwnProperty.call(obj, key);

export function isForbiddenProtoKey(key: string): boolean {
  if (FORBIDDEN_PROTO_KEYS.has(key)) return true;
  if (key.includes(".")) {
    for (const seg of key.split(".")) {
      if (FORBIDDEN_PROTO_KEYS.has(seg)) return true;
    }
  }
  return false;
}

export function isAllowlistedExprOp(op: unknown): op is ExprOp {
  return typeof op === "string" && ALLOWLISTED_OPS.has(op);
}

/** True when `v` is an expression wrapper object `{"$expr": [...]}`. */
export function isExprCall(v: unknown): v is ExprObject {
  if (!isPlainObject(v)) return false;
  const keys = Object.keys(v);
  return keys.length === 1 && keys[0] === "$expr" && Array.isArray(v.$expr);
}

function utf8Bytes(s: string): number {
  return new TextEncoder().encode(s).length;
}

function runeLength(s: string): number {
  return Array.from(s).length;
}

// ── Bounded DataModel validation ──────────────────────────────────────────

export function validateDataModel(model: unknown): { ok: true } | { ok: false; error: string } {
  if (model === null || model === undefined) return { ok: true };
  if (!isPlainObject(model)) return { ok: false, error: "model: must be a JSON object" };
  let serialized: string;
  try {
    serialized = JSON.stringify(model);
  } catch {
    return { ok: false, error: "model: not JSON-serializable" };
  }
  if (utf8Bytes(serialized) > DATA_MODEL_BYTES_MOST) {
    return { ok: false, error: `model: serialized size exceeds ${DATA_MODEL_BYTES_MOST} bytes` };
  }
  const counter = { keys: 0 };
  const err = checkDataModelObject(model, 1, counter);
  return err ? { ok: false, error: err } : { ok: true };
}

function checkDataModelObject(obj: Record<string, unknown>, depth: number, counter: { keys: number }): string | null {
  if (depth > DATA_MODEL_DEPTH_MOST) return `model: nesting depth exceeds ${DATA_MODEL_DEPTH_MOST}`;
  for (const k of Object.keys(obj)) {
    if (!k || runeLength(k) > 128) return `model: key "${k}" must be 1..128 characters`;
    if (isForbiddenProtoKey(k)) return `model: forbidden prototype-chain key "${k}"`;
    counter.keys += 1;
    if (counter.keys > DATA_MODEL_KEYS_MOST) return `model: total keys exceed ${DATA_MODEL_KEYS_MOST}`;
    const err = checkDataModelValue(obj[k], depth, counter);
    if (err) return err;
  }
  return null;
}

function checkDataModelValue(v: unknown, parentDepth: number, counter: { keys: number }): string | null {
  if (v === null || typeof v === "boolean") return null;
  if (typeof v === "string") {
    if (runeLength(v) > DATA_MODEL_STRING_MOST) return `model: leaf string exceeds ${DATA_MODEL_STRING_MOST} characters`;
    return null;
  }
  if (typeof v === "number") {
    if (!Number.isFinite(v)) return "model: non-finite number";
    return null;
  }
  if (Array.isArray(v)) {
    if (parentDepth + 1 > DATA_MODEL_DEPTH_MOST) return `model: array nesting depth exceeds ${DATA_MODEL_DEPTH_MOST}`;
    if (v.length > DATA_MODEL_ARRAY_MOST) return `model: array length ${v.length} exceeds ${DATA_MODEL_ARRAY_MOST}`;
    for (const elem of v) {
      const err = checkDataModelValue(elem, parentDepth + 1, counter);
      if (err) return err;
    }
    return null;
  }
  if (isPlainObject(v)) {
    return checkDataModelObject(v, parentDepth + 1, counter);
  }
  return `model: unsupported value type ${typeof v}`;
}

// ── Static AST validation ─────────────────────────────────────────────────

export function validateExprNode(node: unknown): ExprCheckResult | ExprCheckError {
  const counter = { nodes: 0 };
  const err = checkExprValue(node, 0, counter, false, false);
  return err ? { ok: false, error: err } : { ok: true, nodes: counter.nodes };
}

function checkExprValue(
  v: unknown,
  depth: number,
  counter: { nodes: number },
  inMap: boolean,
  allowLookupObj: boolean,
): string | null {
  if (depth > EXPR_DEPTH_MOST) return `expr: AST depth exceeds ${EXPR_DEPTH_MOST}`;
  counter.nodes += 1;
  if (counter.nodes > EXPR_NODES_MOST) return `expr: AST node count exceeds ${EXPR_NODES_MOST}`;

  if (v === null || typeof v === "boolean") return null;
  if (typeof v === "string") {
    if (runeLength(v) > DATA_MODEL_STRING_MOST) return `expr: string literal exceeds ${DATA_MODEL_STRING_MOST} characters`;
    return null;
  }
  if (typeof v === "number") {
    if (!Number.isFinite(v)) return "expr: non-finite number";
    return null;
  }
  if (Array.isArray(v)) {
    return checkExprArray(v, depth + 1, counter, inMap);
  }
  if (isPlainObject(v)) {
    if (isExprCall(v)) {
      return checkExprArray(v.$expr, depth + 1, counter, inMap);
    }
    if (allowLookupObj) {
      const keys = Object.keys(v);
      if (keys.length > DATA_MODEL_KEYS_MOST) return `expr: lookup table exceeds ${DATA_MODEL_KEYS_MOST} entries`;
      for (const k of keys) {
        if (isForbiddenProtoKey(k)) return `expr: forbidden prototype-chain key "${k}"`;
        const err = checkExprValue(v[k], depth + 1, counter, inMap, false);
        if (err) return err;
      }
      return null;
    }
    return "expr: unexpected object in expression AST";
  }
  return `expr: unsupported AST value ${typeof v}`;
}

function checkExprArray(
  arr: unknown[],
  depth: number,
  counter: { nodes: number },
  inMap: boolean,
): string | null {
  if (depth > EXPR_DEPTH_MOST) return `expr: AST depth exceeds ${EXPR_DEPTH_MOST}`;
  if (arr.length < 1 || arr.length > EXPR_ARGS_MOST) {
    return `expr: call array length ${arr.length} must be 1..${EXPR_ARGS_MOST}`;
  }
  counter.nodes += 1;
  if (counter.nodes > EXPR_NODES_MOST) return `expr: AST node count exceeds ${EXPR_NODES_MOST}`;

  const op = arr[0];
  if (!isAllowlistedExprOp(op)) {
    return `expr: operator ${String(op)} is not in the allowlist`;
  }
  let nextInMap = inMap;
  if (op === "map") {
    if (inMap) return "expr: nested map is not allowed";
    nextInMap = true;
  }
  if (op === "get") {
    if (arr.length < 2) return "expr: get requires at least one path segment";
    for (let i = 1; i < arr.length; i++) {
      if (typeof arr[i] === "string" && isForbiddenProtoKey(arr[i] as string)) {
        return `expr: forbidden prototype-chain key "${arr[i]}" in get`;
      }
    }
  }
  for (let i = 1; i < arr.length; i++) {
    const argIndex = i - 1;
    const allowLookup = op === "lookup" && argIndex === 1;
    if (op === "lookup" && argIndex === 0 && typeof arr[i] === "string" && isForbiddenProtoKey(arr[i] as string)) {
      return `expr: forbidden prototype-chain key "${arr[i]}" in lookup`;
    }
    const err = checkExprValue(arr[i], depth, counter, nextInMap, allowLookup);
    if (err) return err;
  }
  return null;
}

// ── Runtime evaluation ────────────────────────────────────────────────────

const nowMs = (): number => (typeof performance !== "undefined" && typeof performance.now === "function" ? performance.now() : Date.now());

function finiteOrNull(n: number): number | null {
  return Number.isFinite(n) ? (Object.is(n, -0) ? 0 : n) : null;
}

function toNumber(v: unknown): number | null {
  if (typeof v === "number" && Number.isFinite(v)) return v;
  return null;
}

function truthy(v: unknown): boolean {
  if (v === null || v === undefined) return false;
  if (typeof v === "boolean") return v;
  if (typeof v === "number") return v !== 0 && !Number.isNaN(v);
  if (typeof v === "string") return v.length > 0;
  if (Array.isArray(v)) return v.length > 0;
  if (isPlainObject(v)) return Object.keys(v).length > 0;
  return false;
}

function exprEqual(a: unknown, b: unknown, depth = 0): boolean {
  if (a === b) return true;
  const na = toNumber(a);
  const nb = toNumber(b);
  if (na !== null || nb !== null) return na !== null && nb !== null && na === nb;
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length || depth > EXPR_DEPTH_MOST * 2) return false;
    for (let i = 0; i < a.length; i++) {
      if (!exprEqual(a[i], b[i], depth + 1)) return false;
    }
    return true;
  }
  if (isPlainObject(a) && isPlainObject(b)) {
    const keysA = Object.keys(a);
    if (keysA.length !== Object.keys(b).length || depth > EXPR_DEPTH_MOST * 2) return false;
    for (const k of keysA) {
      if (!hasOwn(b, k) || !exprEqual(a[k], b[k], depth + 1)) return false;
    }
    return true;
  }
  return false;
}

function exprString(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "string") return v;
  if (typeof v === "boolean") return v ? "true" : "false";
  if (typeof v === "number") return Number.isFinite(v) ? String(Object.is(v, -0) ? 0 : v) : "";
  return String(v);
}

interface EvalState {
  budget: number;
  deadlineMs: number;
  error: string | null;
}

function evalAST(
  node: unknown,
  model: DataModelMap,
  item: unknown,
  depth: number,
  state: EvalState,
): unknown {
  if (state.error) return null;
  if (depth > EXPR_DEPTH_MOST + 2) {
    state.error = `expr: evaluation depth exceeds ${EXPR_DEPTH_MOST}`;
    return null;
  }
  state.budget -= 1;
  if (state.budget < 0) {
    state.error = "expr: evaluation budget exceeded";
    return null;
  }
  // Check wall-clock budget periodically to stay strictly under 1 ms without syscall overhead on every node.
  if ((state.budget & 31) === 0 && nowMs() > state.deadlineMs) {
    state.error = "expr: evaluation time budget exceeded";
    return null;
  }

  if (node === null || typeof node === "boolean" || typeof node === "string") return node;
  if (typeof node === "number") return finiteOrNull(node);
  if (Array.isArray(node)) return evalCall(node, model, item, depth + 1, state);
  if (isPlainObject(node)) {
    if (isExprCall(node)) return evalCall(node.$expr, model, item, depth + 1, state);
    return node;
  }
  return null;
}

function evalCall(
  arr: unknown[],
  model: DataModelMap,
  item: unknown,
  depth: number,
  state: EvalState,
): unknown {
  if (arr.length === 0) {
    state.error = "expr: empty call";
    return null;
  }
  const op = arr[0] as ExprOp;
  const args = arr.slice(1);

  const evalArg = (i: number): unknown => (i < args.length ? evalAST(args[i], model, item, depth, state) : null);

  // Short-circuit & higher-order ops
  switch (op) {
    case "if": {
      if (args.length < 2) return null;
      const cond = evalArg(0);
      if (state.error) return null;
      if (truthy(cond)) return evalArg(1);
      return args.length >= 3 ? evalArg(2) : null;
    }
    case "and": {
      for (let i = 0; i < args.length; i++) {
        const v = evalArg(i);
        if (state.error) return null;
        if (!truthy(v)) return false;
      }
      return true;
    }
    case "or": {
      for (let i = 0; i < args.length; i++) {
        const v = evalArg(i);
        if (state.error) return null;
        if (truthy(v)) return true;
      }
      return false;
    }
    case "not": {
      const v = evalArg(0);
      if (state.error) return null;
      return !truthy(v);
    }
    case "map": {
      if (args.length < 2) return [];
      const listVal = evalArg(0);
      if (state.error) return null;
      if (!Array.isArray(listVal)) return [];
      if (listVal.length > DATA_MODEL_ARRAY_MOST) {
        state.error = `expr: map input length exceeds ${DATA_MODEL_ARRAY_MOST}`;
        return null;
      }
      const out: unknown[] = [];
      for (let i = 0; i < listVal.length; i++) {
        const res = evalAST(args[1], model, listVal[i], depth, state);
        if (state.error) return null;
        out.push(res);
      }
      return out;
    }
  }

  const vals: unknown[] = new Array(args.length);
  for (let i = 0; i < args.length; i++) {
    vals[i] = evalArg(i);
    if (state.error) return null;
  }

  switch (op) {
    case "add": {
      let sum = 0;
      for (const v of vals) {
        const n = toNumber(v);
        if (n === null) return null;
        sum += n;
      }
      return finiteOrNull(sum);
    }
    case "sub": {
      if (vals.length === 0) return null;
      let a = toNumber(vals[0]);
      if (a === null) return null;
      if (vals.length === 1) return finiteOrNull(-a);
      for (let i = 1; i < vals.length; i++) {
        const b = toNumber(vals[i]);
        if (b === null) return null;
        a -= b;
      }
      return finiteOrNull(a);
    }
    case "mul": {
      let prod = 1;
      for (const v of vals) {
        const n = toNumber(v);
        if (n === null) return null;
        prod *= n;
      }
      return finiteOrNull(prod);
    }
    case "div": {
      if (vals.length < 2) return null;
      const a = toNumber(vals[0]);
      const b = toNumber(vals[1]);
      if (a === null || b === null || b === 0) return null;
      return finiteOrNull(a / b);
    }
    case "mod": {
      if (vals.length < 2) return null;
      const a = toNumber(vals[0]);
      const b = toNumber(vals[1]);
      if (a === null || b === null || b === 0) return null;
      return finiteOrNull(a % b);
    }
    case "round": {
      if (vals.length < 1) return null;
      const a = toNumber(vals[0]);
      if (a === null) return null;
      let digits = 0;
      if (vals.length >= 2) {
        const d = toNumber(vals[1]);
        if (d !== null) digits = Math.max(0, Math.min(10, Math.trunc(d)));
      }
      const pow = 10 ** digits;
      return finiteOrNull(Math.round(a * pow) / pow);
    }
    case "clamp": {
      if (vals.length < 3) return null;
      const v = toNumber(vals[0]);
      const lo = toNumber(vals[1]);
      const hi = toNumber(vals[2]);
      if (v === null || lo === null || hi === null) return null;
      return finiteOrNull(Math.max(lo, Math.min(hi, v)));
    }
    case "min": {
      if (vals.length === 0) return null;
      let best = toNumber(vals[0]);
      if (best === null) return null;
      for (let i = 1; i < vals.length; i++) {
        const n = toNumber(vals[i]);
        if (n === null) return null;
        if (n < best) best = n;
      }
      return finiteOrNull(best);
    }
    case "max": {
      if (vals.length === 0) return null;
      let best = toNumber(vals[0]);
      if (best === null) return null;
      for (let i = 1; i < vals.length; i++) {
        const n = toNumber(vals[i]);
        if (n === null) return null;
        if (n > best) best = n;
      }
      return finiteOrNull(best);
    }
    case "eq":
      return vals.length >= 2 ? exprEqual(vals[0], vals[1]) : false;
    case "ne":
      return vals.length >= 2 ? !exprEqual(vals[0], vals[1]) : false;
    case "lt":
    case "lte":
    case "gt":
    case "gte": {
      if (vals.length < 2) return false;
      const a = toNumber(vals[0]);
      const b = toNumber(vals[1]);
      if (a === null || b === null) return false;
      if (op === "lt") return a < b;
      if (op === "lte") return a <= b;
      if (op === "gt") return a > b;
      return a >= b;
    }
    case "fmt": {
      if (vals.length === 0) return "";
      const tpl = exprString(vals[0]);
      if (vals.length === 1) return tpl;
      const replacements = vals.slice(1).map(exprString);
      return tpl.replace(/\{(0|[1-9]\d*)\}/g, (match, rawIdx: string) => {
        const idx = Number(rawIdx);
        return idx < replacements.length ? replacements[idx] : match;
      });
    }
    case "concat":
      return vals.map(exprString).join("");
    case "fixed": {
      if (vals.length < 1) return "";
      const n = toNumber(vals[0]);
      if (n === null) return "";
      let digits = 0;
      if (vals.length >= 2) {
        const d = toNumber(vals[1]);
        if (d !== null) digits = Math.max(0, Math.min(10, Math.trunc(d)));
      }
      return n.toFixed(digits);
    }
    case "percent": {
      if (vals.length < 1) return "";
      const n = toNumber(vals[0]);
      if (n === null) return "";
      const scaled = n * 100;
      if (!Number.isFinite(scaled)) return "";
      let digits = 0;
      if (vals.length >= 2) {
        const d = toNumber(vals[1]);
        if (d !== null) digits = Math.max(0, Math.min(10, Math.trunc(d)));
      }
      return `${scaled.toFixed(digits)}%`;
    }
    case "get": {
      let cur: unknown = model;
      if (vals.length === 1 && vals[0] === "$item") return item;
      let start = 0;
      if (vals.length > 0 && vals[0] === "$item") {
        cur = item;
        start = 1;
      }
      for (let i = start; i < vals.length; i++) {
        const seg = vals[i];
        if (typeof seg === "string") {
          if (isForbiddenProtoKey(seg)) return null;
          for (const part of seg.split(".")) {
            if (isForbiddenProtoKey(part)) return null;
            if (!isPlainObject(cur) || !hasOwn(cur, part)) return null;
            cur = cur[part];
          }
        } else if (typeof seg === "number" && Number.isFinite(seg)) {
          const idx = Math.trunc(seg);
          if (!Array.isArray(cur) || idx < 0 || idx >= cur.length) return null;
          cur = cur[idx];
        } else {
          return null;
        }
      }
      return typeof cur === "number" ? finiteOrNull(cur) : cur;
    }
    case "len": {
      if (vals.length < 1) return 0;
      const x = vals[0];
      if (typeof x === "string") return runeLength(x);
      if (Array.isArray(x)) return x.length;
      if (isPlainObject(x)) return Object.keys(x).length;
      return 0;
    }
    case "index": {
      if (vals.length < 2) return null;
      const idxNum = toNumber(vals[1]);
      if (idxNum === null) return null;
      const idx = Math.trunc(idxNum);
      if (Array.isArray(vals[0]) && idx >= 0 && idx < vals[0].length) return vals[0][idx];
      return null;
    }
    case "lookup": {
      if (vals.length < 2) return null;
      const key = exprString(vals[0]);
      if (isForbiddenProtoKey(key)) return null;
      if (isPlainObject(vals[1])) {
        if (hasOwn(vals[1], key)) {
          const val = vals[1][key];
          return typeof val === "number" ? finiteOrNull(val) : val;
        }
        return vals.length >= 3 ? vals[2] : null;
      }
      return null;
    }
    default:
      state.error = `expr: unknown op "${String(op)}"`;
      return null;
  }
}

/**
 * Evaluates a validated UI v14 `$expr` node (or scalar literal) against `model` with strict
 * depth (8), node (200), prototype-chain, and `< 1 ms` wall-clock budget guards.
 */
export function evalExpr(
  node: unknown,
  model: DataModelMap = {},
  opts?: { budgetMs?: number },
): EvalResult {
  const started = nowMs();
  const checked = validateExprNode(node);
  if (!checked.ok) {
    return { ok: false, value: null, error: checked.error, elapsedMs: Math.max(0, nowMs() - started) };
  }
  const state: EvalState = {
    budget: EXPR_NODES_MOST * 4,
    deadlineMs: started + Math.max(0.1, opts?.budgetMs ?? EXPR_BUDGET_MS),
    error: null,
  };
  const value = evalAST(node, model, null, 0, state);
  const elapsedMs = Math.max(0, nowMs() - started);
  if (state.error) {
    return { ok: false, value: null, error: state.error, elapsedMs };
  }
  return { ok: true, value, elapsedMs };
}

// ── Typed Bindable* helpers ───────────────────────────────────────────────

export function evalBindableString(v: unknown, model: DataModelMap, fallback = ""): string {
  if (typeof v === "string") return v;
  if (!isExprCall(v)) return fallback;
  const res = evalExpr(v, model);
  if (!res.ok || res.value === null || res.value === undefined) return fallback;
  return exprString(res.value);
}

export function evalBindableNumber(v: unknown, model: DataModelMap, fallback = 0): number {
  if (typeof v === "number" && Number.isFinite(v)) return v;
  if (!isExprCall(v)) return fallback;
  const res = evalExpr(v, model);
  if (!res.ok) return fallback;
  const n = toNumber(res.value);
  return n !== null ? n : fallback;
}

export function evalBindableBoolean(v: unknown, model: DataModelMap, fallback = false): boolean {
  if (typeof v === "boolean") return v;
  if (!isExprCall(v)) return fallback;
  const res = evalExpr(v, model);
  if (!res.ok || res.value === null || res.value === undefined) return fallback;
  return truthy(res.value);
}

export function evalBindableTone(v: unknown, model: DataModelMap): UITone | undefined {
  const raw = typeof v === "string" ? v : isExprCall(v) ? evalBindableString(v, model, "") : "";
  return TONES.includes(raw) ? (raw as UITone) : undefined;
}

export function evalBindableColor(v: unknown, model: DataModelMap): UIColor | undefined {
  const raw = typeof v === "string" ? v : isExprCall(v) ? evalBindableString(v, model, "") : "";
  return colorOf(raw);
}

/**
 * Applies an `Action.set` mutation map locally against `model` (zero Hub roundtrip).
 * Returns the validated next model, or the original model if validation fails.
 */
export function applySetAction(
  model: DataModelMap,
  setTarget: Record<string, unknown>,
): { ok: true; model: DataModelMap } | { ok: false; model: DataModelMap; error: string } {
  const entries = Object.entries(setTarget);
  if (entries.length < 1 || entries.length > SET_ACTION_KEYS_MOST) {
    return { ok: false, model, error: `set: key count must be 1..${SET_ACTION_KEYS_MOST}` };
  }
  const next: DataModelMap = { ...model };
  for (const [key, expr] of entries) {
    if (!key || isForbiddenProtoKey(key)) {
      return { ok: false, model, error: `set: forbidden key "${key}"` };
    }
    const res = evalExpr(expr, model);
    if (!res.ok) {
      return { ok: false, model, error: res.error ?? "set: eval failed" };
    }
    next[key] = res.value;
  }
  const checked = validateDataModel(next);
  if (!checked.ok) {
    return { ok: false, model, error: checked.error };
  }
  return { ok: true, model: next };
}

/** Evaluates `Action.values` (where values may be plain strings or `$expr` BindableString nodes). */
export function evaluateActionValues(
  rawValues: Record<string, unknown> | undefined,
  model: DataModelMap,
): Record<string, string> {
  if (!rawValues) return {};
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(rawValues)) {
    if (isForbiddenProtoKey(k)) continue;
    if (typeof v === "string") out[k] = v;
    else if (isExprCall(v)) out[k] = evalBindableString(v, model, "");
  }
  return out;
}

/**
 * Resolves all `Bindable*` `$expr` fields on a raw component item (both existing UI v1–v13 items
 * like `stat_grid`, `text`, `metric`, `progress`, `row`, `button`, and UI v14 primitives
 * `cell_strip`, `matrix_grid`, `diagram`, `formula`, `control_bar`) against the live `model`.
 */
export function resolveItemBindings(raw: Record<string, unknown>, model: DataModelMap): Record<string, unknown> {
  if (!isPlainObject(raw)) return raw;
  const out: Record<string, unknown> = { ...raw };

  // Common string/number/tone/color bindable fields across existing components
  for (const field of ["text", "label", "value", "detail", "title", "subtitle", "caption", "alt"] as const) {
    if (isExprCall(raw[field])) out[field] = evalBindableString(raw[field], model, "");
  }
  if (isExprCall(raw.ratio)) out.ratio = evalBindableNumber(raw.ratio, model, 0);
  if (isExprCall(raw.tone)) out.tone = evalBindableTone(raw.tone, model) ?? "neutral";
  if (isExprCall(raw.color)) out.color = evalBindableColor(raw.color, model);

  if (isPlainObject(raw.badge)) {
    out.badge = resolveBadgeBindings(raw.badge, model);
  }
  if (raw.type === "table" && Array.isArray(raw.cell_styles)) {
    out.cell_styles = raw.cell_styles.map((style) => (
      isPlainObject(style) && isPlainObject(style.badge)
        ? { ...style, badge: resolveBadgeBindings(style.badge, model) }
        : style
    ));
  }

  if (raw.type === "stat_grid" && Array.isArray(raw.stats)) {
    out.stats = raw.stats.map((st) => {
      if (!isPlainObject(st)) return st;
      return {
        ...st,
        label: evalBindableString(st.label, model, ""),
        value: evalBindableString(st.value, model, ""),
        ...(st.detail !== undefined ? { detail: evalBindableString(st.detail, model, "") } : {}),
        ...(st.tone !== undefined ? { tone: evalBindableTone(st.tone, model) } : {}),
      };
    });
  }

  if ((raw.type === "cell_strip" || raw.type === "matrix_grid") && Array.isArray(raw.cells)) {
    out.cells = raw.cells.map((cell) => resolveCellItem(cell, model));
    if (Array.isArray(raw.row_labels)) {
      out.row_labels = raw.row_labels.map((l) => evalBindableString(l, model, ""));
    }
    if (Array.isArray(raw.col_labels)) {
      out.col_labels = raw.col_labels.map((l) => evalBindableString(l, model, ""));
    }
  }

  if (raw.type === "diagram" && Array.isArray(raw.nodes)) {
    out.nodes = raw.nodes.map((n) => resolveDiagramNode(n, model, 0));
  }

  if (raw.type === "formula" && Array.isArray(raw.terms)) {
    out.terms = raw.terms.map((term) => resolveFormulaTerm(term, model, 0));
  }

  return out;
}

function resolveBadgeBindings(badge: Record<string, unknown>, model: DataModelMap): Record<string, unknown> {
  return {
    ...badge,
    ...(isExprCall(badge.text) ? { text: evalBindableString(badge.text, model, "") } : {}),
    ...(isExprCall(badge.tone) ? { tone: evalBindableTone(badge.tone, model) } : {}),
    ...(isExprCall(badge.color) ? { color: evalBindableColor(badge.color, model) } : {}),
  };
}

function resolveCellItem(raw: unknown, model: DataModelMap): Record<string, unknown> {
  if (!isPlainObject(raw)) return {};
  return {
    ...raw,
    label: evalBindableString(raw.label, model, ""),
    ...(raw.value !== undefined ? { value: evalBindableString(raw.value, model, "") } : {}),
    ...(raw.tone !== undefined ? { tone: evalBindableTone(raw.tone, model) } : {}),
    ...(raw.color !== undefined ? { color: evalBindableColor(raw.color, model) } : {}),
    ...(raw.active !== undefined ? { active: evalBindableBoolean(raw.active, model, false) } : {}),
    ...(raw.width_ratio !== undefined ? { width_ratio: evalBindableNumber(raw.width_ratio, model, 1) } : {}),
  };
}

function resolveDiagramNode(raw: unknown, model: DataModelMap, depth: number): Record<string, unknown> {
  if (!isPlainObject(raw) || depth > 8) return {};
  const out: Record<string, unknown> = { ...raw };
  for (const numField of ["x", "y", "x2", "y2", "w", "h", "r", "rx", "stroke_width", "opacity"] as const) {
    if (raw[numField] !== undefined) out[numField] = evalBindableNumber(raw[numField], model, 0);
  }
  if (raw.text !== undefined) out.text = evalBindableString(raw.text, model, "");
  if (raw.fill_tone !== undefined) out.fill_tone = evalBindableTone(raw.fill_tone, model);
  if (raw.fill_color !== undefined) out.fill_color = evalBindableColor(raw.fill_color, model);
  if (raw.stroke_tone !== undefined) out.stroke_tone = evalBindableTone(raw.stroke_tone, model);
  if (raw.stroke_color !== undefined) out.stroke_color = evalBindableColor(raw.stroke_color, model);
  if (Array.isArray(raw.children)) {
    out.children = raw.children.map((c) => resolveDiagramNode(c, model, depth + 1));
  }
  return out;
}

function resolveFormulaTerm(raw: unknown, model: DataModelMap, depth: number): Record<string, unknown> {
  if (!isPlainObject(raw) || depth > 8) return {};
  const out: Record<string, unknown> = { ...raw };
  if (raw.text !== undefined) out.text = evalBindableString(raw.text, model, "");
  if (raw.sub !== undefined) out.sub = evalBindableString(raw.sub, model, "");
  if (raw.sup !== undefined) out.sup = evalBindableString(raw.sup, model, "");
  if (raw.tone !== undefined) out.tone = evalBindableTone(raw.tone, model);
  if (raw.color !== undefined) out.color = evalBindableColor(raw.color, model);
  if (Array.isArray(raw.num)) out.num = raw.num.map((t) => resolveFormulaTerm(t, model, depth + 1));
  if (Array.isArray(raw.den)) out.den = raw.den.map((t) => resolveFormulaTerm(t, model, depth + 1));
  if (Array.isArray(raw.children)) out.children = raw.children.map((t) => resolveFormulaTerm(t, model, depth + 1));
  return out;
}

/**
 * Resolves all `Bindable*` `$expr` bindings on a raw page object (`{ sections, ... }`) against `model`,
 * measuring total evaluation time in milliseconds.
 */
export function resolvePageBindings(
  rawPage: Record<string, unknown>,
  model: DataModelMap,
): { resolved: Record<string, unknown>; elapsedMs: number } {
  const started = nowMs();
  if (!Array.isArray(rawPage.sections)) {
    return { resolved: rawPage, elapsedMs: 0 };
  }
  const sections = rawPage.sections.map((sec) => {
    if (!isPlainObject(sec) || !Array.isArray(sec.items)) return sec;
    return {
      ...sec,
      items: sec.items.map((it) => (isPlainObject(it) ? resolveItemBindings(it, model) : it)),
    };
  });
  return {
    resolved: { ...rawPage, sections },
    elapsedMs: Math.max(0, nowMs() - started),
  };
}
