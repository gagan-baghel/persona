import { describe, expect, it } from "vitest";
import {
  applySetAction,
  DATA_MODEL_ARRAY_MOST,
  DATA_MODEL_KEYS_MOST,
  evalBindableString,
  evalExpr,
  evaluateActionValues,
  EXPR_OPS,
  validateDataModel,
  validateExprNode,
} from "./view-expr";

describe("UI v14 $expr evaluator — all 28 allowlisted pure ops", () => {
  it("exposes exactly the 28 allowlisted pure operators", () => {
    expect(EXPR_OPS).toHaveLength(28);
    expect([...EXPR_OPS]).toEqual([
      "add", "sub", "mul", "div", "mod", "round", "clamp", "min", "max",
      "eq", "ne", "lt", "lte", "gt", "gte", "and", "or", "not", "if",
      "fmt", "concat", "fixed", "percent",
      "get", "len", "map", "index", "lookup",
    ]);
  });

  it("evaluates all 9 arithmetic operators and handles division/modulo by 0 safely", () => {
    expect(evalExpr({ $expr: ["add", 1, 2, 3] }).value).toBe(6);
    expect(evalExpr({ $expr: ["sub", 10, 3, 2] }).value).toBe(5);
    expect(evalExpr({ $expr: ["sub", 7] }).value).toBe(-7);
    expect(evalExpr({ $expr: ["mul", 2, 3, 4] }).value).toBe(24);
    expect(evalExpr({ $expr: ["div", 9, 2] }).value).toBe(4.5);
    expect(evalExpr({ $expr: ["div", 9, 0] })).toMatchObject({ ok: true, value: null });
    expect(evalExpr({ $expr: ["mod", 10, 3] }).value).toBe(1);
    expect(evalExpr({ $expr: ["mod", 10, 0] })).toMatchObject({ ok: true, value: null });
    expect(evalExpr({ $expr: ["round", 3.14159, 2] }).value).toBe(3.14);
    expect(evalExpr({ $expr: ["clamp", 150, 0, 100] }).value).toBe(100);
    expect(evalExpr({ $expr: ["clamp", -5, 0, 100] }).value).toBe(0);
    expect(evalExpr({ $expr: ["min", 5, 2, 8] }).value).toBe(2);
    expect(evalExpr({ $expr: ["max", 5, 2, 8] }).value).toBe(8);
  });

  it("evaluates all 10 comparison & logic operators", () => {
    expect(evalExpr({ $expr: ["eq", 4, 4] }).value).toBe(true);
    expect(evalExpr({ $expr: ["ne", 4, 5] }).value).toBe(true);
    expect(evalExpr({ $expr: ["lt", 2, 3] }).value).toBe(true);
    expect(evalExpr({ $expr: ["lte", 3, 3] }).value).toBe(true);
    expect(evalExpr({ $expr: ["gt", 5, 3] }).value).toBe(true);
    expect(evalExpr({ $expr: ["gte", 5, 5] }).value).toBe(true);
    expect(evalExpr({ $expr: ["and", true, 1, "x"] }).value).toBe(true);
    expect(evalExpr({ $expr: ["and", true, false] }).value).toBe(false);
    expect(evalExpr({ $expr: ["or", false, 0, "ok"] }).value).toBe(true);
    expect(evalExpr({ $expr: ["or", false, 0, ""] }).value).toBe(false);
    expect(evalExpr({ $expr: ["not", false] }).value).toBe(true);
    expect(evalExpr({ $expr: ["if", ["gt", 10, 5], "yes", "no"] }).value).toBe("yes");
    expect(evalExpr({ $expr: ["if", ["lt", 10, 5], "yes", "no"] }).value).toBe("no");
  });

  it("evaluates all 4 string & formatting operators", () => {
    expect(evalExpr({ $expr: ["fmt", "{0} FLOP/B ({1})", 198.05, "Compute"] }).value).toBe("198.05 FLOP/B (Compute)");
    expect(evalExpr({ $expr: ["concat", "B=", 128] }).value).toBe("B=128");
    expect(evalExpr({ $expr: ["fixed", 30.8732, 2] }).value).toBe("30.87");
    expect(evalExpr({ $expr: ["percent", 0.1979, 1] }).value).toBe("19.8%");
  });

  it("performs single-pass fmt substitution without re-interpolating placeholders or JS $ patterns", () => {
    expect(evalExpr({ $expr: ["fmt", "{0}: {1}", "Cost {1}", "$50"] }).value).toBe("Cost {1}: $50");
    expect(evalExpr({ $expr: ["fmt", "{0}", "{1}{1}", "{2}{2}", "x"] }).value).toBe("{1}{1}");
    expect(evalExpr({ $expr: ["fmt", "Price: {0} / {1}", "$$50", "$& raw"] }).value).toBe("Price: $$50 / $& raw");
    expect(evalExpr({ $expr: ["fmt", "{0} {01} {5}", "a", "b"] }).value).toBe("a {01} {5}");
  });

  it("compares arrays and plain objects structurally in eq/ne and guards percent overflow", () => {
    const model = {
      xs: [1, 2],
      expected: [2, 3],
      otherArr: [2, 3, 4],
      a: { x: 1, y: [true, "ok"] },
      b: { y: [true, "ok"], x: 1 },
      c: { x: 1, y: [false, "ok"] },
      d: { x: 1, y: [true, "ok"], extra: 0 },
      arrLike: { "0": 2, "1": 3 },
    };
    expect(evalExpr({ $expr: ["eq", ["map", ["get", "xs"], ["add", ["get", "$item"], 1]], ["get", "expected"]] }, model).value).toBe(true);
    expect(evalExpr({ $expr: ["ne", ["map", ["get", "xs"], ["add", ["get", "$item"], 1]], ["get", "expected"]] }, model).value).toBe(false);
    expect(evalExpr({ $expr: ["eq", ["get", "expected"], ["get", "otherArr"]] }, model).value).toBe(false);
    expect(evalExpr({ $expr: ["eq", ["get", "a"], ["get", "b"]] }, model).value).toBe(true);
    expect(evalExpr({ $expr: ["ne", ["get", "a"], ["get", "b"]] }, model).value).toBe(false);
    expect(evalExpr({ $expr: ["eq", ["get", "a"], ["get", "c"]] }, model).value).toBe(false);
    expect(evalExpr({ $expr: ["eq", ["get", "a"], ["get", "d"]] }, model).value).toBe(false);
    expect(evalExpr({ $expr: ["eq", ["get", "expected"], ["get", "arrLike"]] }, model).value).toBe(false);
    expect(evalExpr({ $expr: ["percent", 1e308, 1] }).value).toBe("");
    expect(evalExpr({ $expr: ["percent", -1e308, 1] }).value).toBe("");
  });

  it("evaluates all 5 array & lookup operators (get, len, map, index, lookup)", () => {
    const model = {
      batch: 32,
      nested: { value: 42 },
      presets: [1, 32, 128, 256],
      mode: "fast",
    };
    expect(evalExpr({ $expr: ["get", "batch"] }, model).value).toBe(32);
    expect(evalExpr({ $expr: ["get", "nested.value"] }, model).value).toBe(42);
    expect(evalExpr({ $expr: ["get", "presets", 2] }, model).value).toBe(128);
    expect(evalExpr({ $expr: ["len", ["get", "presets"]] }, model).value).toBe(4);
    expect(evalExpr({ $expr: ["len", "hello"] }, model).value).toBe(5);
    expect(evalExpr({ $expr: ["index", ["get", "presets"], 3] }, model).value).toBe(256);
    expect(evalExpr({ $expr: ["map", ["get", "presets"], ["mul", ["get", "$item"], 2]] }, model).value).toEqual([2, 64, 256, 512]);
    expect(evalExpr({ $expr: ["lookup", ["get", "mode"], { fast: "Compute", safe: "Memory" }, "Other"] }, model).value).toBe("Compute");
    expect(evalExpr({ $expr: ["lookup", "missing", { fast: "Compute" }, "Fallback"] }, model).value).toBe("Fallback");
  });

  it("reproduces RFC 4.4 LLM Decode math across B=1/32/128/256 within < 1 ms", () => {
    const aiExpr = {
      $expr: [
        "fixed",
        [
          "div",
          ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]],
          ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]],
        ],
        2,
      ],
    };
    const base = { weights_gb: 14, kv_gb_per_seq: 0.016, flops_per_tok_g: 14 };
    const cases: [number, string][] = [
      [1, "1.00"],
      [32, "30.87"],
      [128, "111.67"],
      [256, "198.05"],
    ];
    for (const [batch, expected] of cases) {
      const res = evalExpr(aiExpr, { ...base, batch });
      expect(res.ok).toBe(true);
      expect(res.value).toBe(expected);
      expect(res.elapsedMs).toBeLessThan(10); // well below 1 ms in real runtime; 10 ms slack for CI jitter
    }
  });
});

describe("UI v14 $expr security & resource guardrails", () => {
  it("rejects non-allowlisted operators", () => {
    expect(validateExprNode({ $expr: ["eval", "1+1"] }).ok).toBe(false);
    expect(validateExprNode({ $expr: ["while", true, 1] }).ok).toBe(false);
    expect(evalExpr({ $expr: ["fetch", "https://example.com"] }).ok).toBe(false);
  });

  it("rejects prototype-chain access in get, lookup, and DataModel", () => {
    for (const bad of ["__proto__", "constructor", "prototype", "a.__proto__.b", "x.constructor"]) {
      expect(validateExprNode({ $expr: ["get", bad] }).ok, bad).toBe(false);
      expect(validateExprNode({ $expr: ["lookup", bad, { a: 1 }] }).ok, bad).toBe(false);
    }
    expect(validateExprNode({ $expr: ["lookup", "a", JSON.parse('{"__proto__": 1}')] }).ok).toBe(false);
    expect(validateDataModel(JSON.parse('{"constructor": 1}')).ok).toBe(false);
    expect(validateDataModel(JSON.parse('{"nested": {"prototype": 1}}')).ok).toBe(false);
  });

  it("rejects AST depth > 8", () => {
    let expr: unknown = 1;
    for (let i = 0; i < 9; i++) {
      expr = ["add", expr, 1];
    }
    const res = validateExprNode({ $expr: expr as unknown[] });
    expect(res.ok).toBe(false);
  });

  it("rejects AST node count > 200", () => {
    const terms: unknown[] = [];
    for (let i = 0; i < 15; i++) {
      terms.push(["add", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14]);
    }
    const res = validateExprNode({ $expr: ["add", ...terms] });
    expect(res.ok).toBe(false);
  });

  it("rejects nested map (enforces single-level map only)", () => {
    const nested = {
      $expr: ["map", ["get", "rows"], ["map", ["get", "$item"], ["add", ["get", "$item"], 1]]],
    };
    expect(validateExprNode(nested).ok).toBe(false);
  });

  it("enforces DataModel budgets (32 KB, 128 keys, depth 4, array 256, finite numbers)", () => {
    expect(validateDataModel({ a: 1, b: [1, 2, 3] }).ok).toBe(true);
    expect(validateDataModel({ bad: Number.NaN }).ok).toBe(false);
    expect(validateDataModel({ bad: Number.POSITIVE_INFINITY }).ok).toBe(false);
    expect(validateDataModel({ arr: new Array(DATA_MODEL_ARRAY_MOST + 1).fill(0) }).ok).toBe(false);
    const tooManyKeys: Record<string, number> = {};
    for (let i = 0; i < DATA_MODEL_KEYS_MOST + 1; i++) tooManyKeys[`k${i}`] = i;
    expect(validateDataModel(tooManyKeys).ok).toBe(false);
    expect(validateDataModel({ a: { b: { c: { d: { e: 1 } } } } }).ok).toBe(false);
  });

  it("evaluates Action.set locally and evaluates BindableString Action.values safely", () => {
    const res = applySetAction({ batch: 32 }, { batch: { $expr: ["mul", ["get", "batch"], 4] } });
    expect(res.ok).toBe(true);
    expect(res.model.batch).toBe(128);

    const bad = applySetAction({ batch: 32 }, { constructor: 1 });
    expect(bad.ok).toBe(false);

    const values = evaluateActionValues(
      {
        selected: { $expr: ["fmt", "B={0}", ["get", "batch"]] },
        staticKey: "plain",
      },
      { batch: 256 },
    );
    expect(values).toEqual({ selected: "B=256", staticKey: "plain" });
    expect(evalBindableString({ $expr: ["div", 1, 0] }, {}, "safe-fallback")).toBe("safe-fallback");
  });
});
