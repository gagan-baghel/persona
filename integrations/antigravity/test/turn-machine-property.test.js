// Deterministic property tests for the pure Antigravity turn-lifecycle state machine.
//
// Zero external dependencies: a seeded PRNG drives 25-60 step interleaved event traces,
// an independent ideal-model oracle checks the four frozen hard invariants after every
// step, and a delta-debugging shrinker reduces any counterexample to a minimal trace.
// There are no timers / sleeps: time is an explicit logical clock advanced by actions.
//
// Run one seed:  PROPERTY_SEED=35511 node --test test/turn-machine-property.test.js

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  createTurnMachineState,
  steerSent,
  markForegroundActivity,
  evaluateForegroundSettle,
  settleEvidence,
  applyForegroundSettled,
  applyYielded,
  applyCancelled,
  applyFailed,
  applyDetached,
  applyCompaction,
  decideQueueDrive,
  isReleased,
  foregroundWorkActive,
} from "../lib/turn-machine.js";

const QUIET_MS = 5_000;
const GRACE_MS = 5_000;

// Deterministic seeded PRNG (mulberry32).
function mulberry32(seed) {
  let a = seed >>> 0;
  return function next() {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const pick = (rng, arr) => arr[Math.floor(rng() * arr.length)];

// ---------------------------------------------------------------------------
// Action generation
// ---------------------------------------------------------------------------

// One coherent foreground cycle with randomized evidence / disruptions. The backbone
// is the production motif: reply evidence -> timing -> settle -> (later) steer.
function genCycle(rng, cycle) {
  const acts = [];
  const noise = (n) => {
    for (let i = 0; i < n; i++) {
      const choice = rng();
      if (choice < 0.25) acts.push({ k: "thought", on: rng() < 0.5 });
      else if (choice < 0.5) acts.push({ k: "tool", on: rng() < 0.5 });
      else if (choice < 0.7) acts.push({ k: "pendingThought", on: rng() < 0.5 });
      else acts.push({ k: "tick", ms: 1 + Math.floor(rng() * 1500) });
    }
  };

  noise(1 + Math.floor(rng() * 2));
  // Stream text appears for most cycles.
  if (rng() < 0.9) acts.push({ k: "stream", on: true });
  // Foreground work may still be active when the reply lands (adversarial).
  const workAtReply = rng() < 0.28;
  if (workAtReply) {
    acts.push(pick(rng, [
      { k: "thought", on: true },
      { k: "tool", on: true },
      { k: "pendingThought", on: true },
    ]));
  }
  // Transcript reply evidence: usually complete + aligned, sometimes faulty.
  const complete = rng() < 0.92;
  const aligned = rng() < 0.85;
  const matches = rng() < 0.9;
  acts.push({ k: "export", complete, aligned, matches });
  if (rng() < 0.7) acts.push({ k: "replyEnded" });
  if (rng() < 0.7) acts.push({ k: "bgTask", on: rng() < 0.7 });
  if (rng() < 0.4) acts.push({ k: "nativeIdle", on: true });
  // Advance the logical clock across the quiet/grace window often.
  if (rng() < 0.8) acts.push({ k: "tick", ms: 4_000 + Math.floor(rng() * 4_000) });
  else acts.push({ k: "tick", ms: 1 + Math.floor(rng() * 2_000) });
  if (rng() < 0.3) acts.push({ k: "markForeground" });

  // Poll decides whether to settle. The replay also checks the gate independently.
  acts.push({ k: "settlePoll", index: 100 + cycle * 10 });

  // Clear any injected work so the next cycle can settle cleanly when intended.
  if (workAtReply) {
    acts.push({ k: "thought", on: false }, { k: "pendingThought", on: false }, { k: "tool", on: false });
    acts.push({ k: "tick", ms: QUIET_MS });
    acts.push({ k: "settlePoll", index: 100 + cycle * 10 + 1 });
  }

  // A confirmed steer opens the next cycle (the #35511 interleaving).
  if (rng() < 0.9) acts.push({ k: "steer" });
  return acts;
}

function genSequence(seed) {
  const rng = mulberry32(seed);
  const target = 25 + Math.floor(rng() * 36); // 25..60 steps
  const actions = [];
  let cycle = 0;
  while (actions.length < target) {
    // Mostly coherent cycles, with free-floating disruptive actions interleaved.
    if (rng() < 0.78) {
      actions.push(...genCycle(rng, cycle++));
    } else {
      actions.push(genFreeAction(rng));
    }
  }
  return actions.slice(0, target);
}

function genFreeAction(rng) {
  const choices = [
    () => ({ k: "tick", ms: 1 + Math.floor(rng() * 12_000) }),
    () => ({ k: "stream", on: rng() < 0.6 }),
    () => ({ k: "thought", on: rng() < 0.5 }),
    () => ({ k: "pendingThought", on: rng() < 0.5 }),
    () => ({ k: "tool", on: rng() < 0.5 }),
    () => ({ k: "replyEnded" }),
    () => ({ k: "export", complete: rng() < 0.9, aligned: rng() < 0.85, matches: rng() < 0.9 }),
    () => ({ k: "bgTask", on: rng() < 0.5 }),
    () => ({ k: "nativeIdle", on: rng() < 0.5 }),
    () => ({ k: "compaction", on: rng() < 0.5 }),
    () => ({ k: "queueAdd", compatible: rng() < 0.85, sendable: rng() < 0.9 }),
    () => ({ k: "queueDrive" }),
    () => ({ k: "yield", stale: rng() < 0.4 }),
    () => ({ k: "cancel" }),
    () => ({ k: "fail" }),
    () => ({ k: "detach" }),
    () => ({ k: "newTurn" }),
    () => ({ k: "settlePoll", index: 500 }),
    () => ({ k: "markForeground" }),
  ];
  return pick(rng, choices)();
}

// The exact online 4-step reproduction, used as a guaranteed motif in the sweep.
export const REPRO_SEQUENCE = [
  { k: "export", complete: true, aligned: true, matches: true }, // Turn 1 reply + bg task
  { k: "bgTask", on: true },
  { k: "replyEnded" },
  { k: "tick", ms: QUIET_MS }, // 5s quiet settle
  { k: "settlePoll", index: 4 }, // Turn 1 bg-settles (bgSettledIndex = 4)
  { k: "steer" }, // Turn 2 injected via runner.steer
  { k: "stream", on: true },
  { k: "export", complete: true, aligned: true, matches: true }, // Turn 2 reply landed
  { k: "replyEnded" },
  { k: "tick", ms: QUIET_MS }, // Turn 2 quiet 5s
  { k: "settlePoll", index: 7 }, // must settle, not stay stuck
];

// ---------------------------------------------------------------------------
// Replay + independent ideal oracle
// ---------------------------------------------------------------------------

function freshWorld() {
  return {
    m: createTurnMachineState(0, 1),
    clock: 0,
    queue: [],
    nextQueueId: 1,
    settledCycle: undefined,
    nativeOpen: true,
    finishPending: false,
    procAlive: true,
    lastSteer: null,
  };
}

// Independent Ideal Model: decides whether the CURRENT inputCount cycle should be
// settleable from the raw facts, using the oracle's own settled-cycle marker instead
// of the machine's sticky bgSettledIndex latch.
function oracleShouldSettle(m, now, settledCycle) {
  if (m.cancelled || m.failed || m.pendingDetach || m.compaction) return false;
  if (settledCycle === m.inputCount) return false;
  const silence = now - m.foregroundAt;
  const quietDue = m.quietMs > 0 && silence >= m.quietMs;
  const graceDue = m.graceMs > 0 && silence >= m.graceMs && m.streamingText.trim() !== "";
  const latestEnded = m.latestPromptEndedAt !== undefined;
  const forced = m.forceAfter !== undefined;
  if (!latestEnded && !quietDue && !graceDue && !forced) return false;
  if (foregroundWorkActive(m)) return false;
  if (!m.hasCompletedReply || !m.replyAligned) return false;
  if (!quietDue && !latestEnded && !forced) {
    if (!m.streamMatchesReply) return false;
    if (!m.freshBackgroundTask && !m.nativeIdle) return false;
  }
  return true;
}

function applyEffects(world, effects) {
  const m = world.m;
  for (const effect of effects) {
    if (effect === "clearSettledTurn") m.settledMemory = false;
    else if (effect === "clearCompletionMarker") m.markerWritten = false;
    else if (effect === "rebuildLiveTracker") m.liveGeneration += 1;
    else if (effect === "parkQueue") m.parkQueue = true;
    else if (effect === "markStaleWorking") m.parkQueue = true;
  }
}

function runAction(world, action) {
  const m = world.m;
  switch (action.k) {
    case "tick":
      world.clock += action.ms;
      break;
    case "stream":
      m.streamingText = action.on ? "the streamed reply text" : "";
      break;
    case "thought":
      m.activeThought = action.on;
      break;
    case "pendingThought":
      m.pendingThought = action.on;
      break;
    case "tool":
      m.runningToolCalls = Math.max(0, m.runningToolCalls + (action.on ? 1 : -1));
      break;
    case "replyEnded":
      m.latestPromptEndedAt = world.clock;
      break;
    case "export":
      m.hasCompletedReply = action.complete;
      m.replyAligned = action.aligned;
      m.streamMatchesReply = action.matches;
      break;
    case "bgTask":
      m.freshBackgroundTask = action.on;
      break;
    case "nativeIdle":
      m.nativeIdle = action.on;
      break;
    case "force":
      m.forceAfter = action.on ? world.clock : undefined;
      break;
    case "markForeground":
      applyEffects(world, markForegroundActivity(m, world.clock, true));
      break;
    case "steer": {
      const before = m.inputCount;
      const genBefore = m.liveGeneration;
      const hardLimitBefore = m.hardLimitAt;
      const effects = steerSent(m, world.clock);
      applyEffects(world, effects);
      world.lastSteer = { before, after: m.inputCount, effects, genBefore, genAfter: m.liveGeneration, hardLimitBefore };
      break;
    }
    case "settlePoll": {
      const verdict = evaluateForegroundSettle(m, settleEvidence(m, world.clock));
      if (verdict.allowed) {
        applyEffects(world, applyForegroundSettled(m, action.index));
        m.settledMemory = true;
        m.markerWritten = true;
        m.settledInputCount = m.inputCount;
        world.settledCycle = m.inputCount;
      }
      world.lastVerdict = verdict;
      break;
    }
    case "yield":
      applyEffects(world, applyYielded(m, action.stale));
      if (action.stale) m.failed = true; // runtime parks queue + marks failed on stalled verdict
      break;
    case "cancel":
      applyEffects(world, applyCancelled(m));
      break;
    case "fail":
      applyEffects(world, applyFailed(m));
      break;
    case "detach":
      applyEffects(world, applyDetached(m));
      break;
    case "compaction":
      applyEffects(world, applyCompaction(m, action.on));
      break;
    case "queueAdd":
      world.queue.push({
        id: `q${world.nextQueueId++}`,
        compatible: action.compatible,
        sendable: action.sendable,
      });
      break;
    case "queueDrive": {
      const ctx = {
        nativeOpen: world.nativeOpen,
        finishPending: world.finishPending,
        steerEnabled: !m.cancelled && !m.failed && !m.compaction,
        procAlive: world.procAlive,
      };
      world.lastDrive = decideQueueDrive(m, world.queue, ctx);
      break;
    }
    case "newTurn":
      world.m = createTurnMachineState(world.clock, 1);
      world.settledCycle = undefined;
      break;
    default:
      throw new Error(`unknown action ${action.k}`);
  }
}

function checkInvariants(world, action, stepIndex) {
  const m = world.m;

  // ---- Invariant 3: atomic steer reset (checked immediately after a steer) ----
  if (action.k === "steer" && world.lastSteer) {
    const s = world.lastSteer;
    if (s.after !== s.before + 1) {
      return fail("I3_steer_inputCount", stepIndex, action, `inputCount ${s.before} -> ${s.after}`);
    }
    if (m.bgSettledIndex !== undefined) {
      return fail("I3_steer_bgSettledIndex", stepIndex, action, `stale bgSettledIndex=${m.bgSettledIndex}`);
    }
    if (m.yielded !== false) return fail("I3_steer_yielded", stepIndex, action, `yielded=${m.yielded}`);
    if (m.latestPromptEndedAt !== undefined) {
      return fail("I3_steer_latestEnded", stepIndex, action, `latestPromptEndedAt=${m.latestPromptEndedAt}`);
    }
    const required = ["clearSettledTurn", "clearCompletionMarker", "rebuildLiveTracker"];
    for (const effect of required) {
      if (!s.effects.includes(effect)) {
        return fail("I3_steer_effect", stepIndex, action, `missing effect ${effect}; got ${JSON.stringify(s.effects)}`);
      }
    }
    if (m.settledMemory || m.markerWritten) {
      return fail("I3_steer_residue", stepIndex, action, "settledTurns/marker residue survived the steer");
    }
    if (m.liveGeneration !== s.genBefore + 1) {
      return fail("I3_steer_live", stepIndex, action, "live tracker was not rebuilt exactly once");
    }
    if (m.foregroundAt !== world.clock) {
      return fail("I3_steer_clock", stepIndex, action, "foregroundAt was not restarted at steer time");
    }
    if (m.hardLimitAt !== s.hardLimitBefore) {
      return fail("I3_steer_hard_limit", stepIndex, action,
        `steer moved the hard-cap anchor ${s.hardLimitBefore} -> ${m.hardLimitAt}; a steer must not extend the deadline`);
    }
  }

  // ---- Invariant 4: no premature idle ----
  const workActive = foregroundWorkActive(m);
  const verdict = evaluateForegroundSettle(m, settleEvidence(m, world.clock));
  if ((workActive || !m.hasCompletedReply || !m.replyAligned) && verdict.allowed) {
    return fail("I4_premature_idle", stepIndex, action,
      `settle allowed while work=${workActive} reply=${m.hasCompletedReply} aligned=${m.replyAligned}`);
  }

  // ---- Invariant 1: liveness / mandatory settle vs independent oracle ----
  const oracleDue = oracleShouldSettle(m, world.clock, world.settledCycle);
  if (verdict.allowed !== oracleDue) {
    return fail("I1_liveness", stepIndex, action,
      `machine allowed=${verdict.allowed} reason=${verdict.allowed ? "-" : verdict.reason} oracleDue=${oracleDue} ` +
      `cycle=${m.inputCount} settledCycle=${world.settledCycle} latch=${m.bgSettledIndex} ` +
      `work=${workActive} reply=${m.hasCompletedReply} aligned=${m.replyAligned} ` +
      `silence=${world.clock - m.foregroundAt} latestEnded=${m.latestPromptEndedAt}`);
  }

  // ---- Invariant 2: queue non-starvation (decision level) ----
  const head = world.queue.find((e) => e.sendable);
  if (head && head.compatible && isReleased(m) && !m.parkQueue && world.procAlive) {
    const drive = decideQueueDrive(m, world.queue, {
      nativeOpen: world.nativeOpen,
      finishPending: world.finishPending,
      steerEnabled: !m.cancelled && !m.failed && !m.compaction,
      procAlive: world.procAlive,
    });
    if (drive.op !== "dispatch" && drive.op !== "steer") {
      return fail("I2_queue_starvation", stepIndex, action,
        `released with compatible head but drive=${JSON.stringify(drive)}`);
    }
  }
  return { ok: true };
}

function fail(invariant, stepIndex, action, detail) {
  return { ok: false, invariant, stepIndex, action, detail };
}

function runSequence(actions) {
  const world = freshWorld();
  for (let i = 0; i < actions.length; i++) {
    const action = actions[i];
    runAction(world, action);
    const result = checkInvariants(world, action, i);
    if (!result.ok) return { ...result, actions: actions.slice(0, i + 1) };
  }
  return { ok: true };
}

// ---------------------------------------------------------------------------
// Delta-debugging minimizer (remove actions; chunk removal; shrink tick values).
// ---------------------------------------------------------------------------

function minimize(actions, isFailure) {
  let cur = actions.slice();
  // Single-action removal to a fixed point.
  let changed = true;
  while (changed) {
    changed = false;
    for (let i = 0; i < cur.length; i++) {
      const candidate = cur.slice(0, i).concat(cur.slice(i + 1));
      if (isFailure(candidate)) {
        cur = candidate;
        changed = true;
        break;
      }
    }
  }
  // Chunk ddmin pass for faster contraction.
  let chunk = 2;
  while (chunk <= cur.length) {
    const size = Math.ceil(cur.length / chunk);
    let removed = false;
    for (let start = 0; start < cur.length; start += size) {
      const candidate = cur.slice(0, start).concat(cur.slice(start + size));
      if (isFailure(candidate)) {
        cur = candidate;
        removed = true;
        break;
      }
    }
    if (!removed) chunk *= 2;
  }
  // Reduce large clock jumps while preserving the failure.
  for (let i = 0; i < cur.length; i++) {
    const a = cur[i];
    if (a && a.k === "tick" && a.ms > 1) {
      for (const ms of [1, 100, 1000, QUIET_MS]) {
        if (ms >= a.ms) continue;
        const candidate = cur.slice();
        candidate[i] = { ...a, ms };
        if (isFailure(candidate)) {
          cur = candidate;
          break;
        }
      }
    }
  }
  return cur;
}

function formatCounterexample(seed, result, minimal) {
  return [
    `PROPERTY FAILURE invariant=${result.invariant} at step ${result.stepIndex}`,
    `seed=${seed}`,
    `detail=${result.detail}`,
    `reproduce: PROPERTY_SEED=${seed} node --test test/turn-machine-property.test.js`,
    `minimal_actions=${JSON.stringify(minimal)}`,
    `raw_actions=${JSON.stringify(result.actions)}`,
  ].join("\n");
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

test("the frozen 4-step production reproduction settles across the steer", () => {
  const result = runSequence(REPRO_SEQUENCE);
  assert.ok(result.ok, result.ok ? "" : formatCounterexample("repro", result, REPRO_SEQUENCE));
  const world = freshWorld();
  for (const action of REPRO_SEQUENCE) runAction(world, action);
  assert.equal(world.m.bgSettledIndex, 7, "Turn 2 must settle at its reply index");
  assert.equal(world.settledCycle, 2);
});

test("randomized interleaved traces satisfy all four hard invariants", () => {
  const started = process.hrtime.bigint();
  const SEED_COUNT = 400;
  const onlySeed = process.env.PROPERTY_SEED ? Number(process.env.PROPERTY_SEED) : undefined;
  for (let seed = onlySeed ?? 1; seed <= (onlySeed ?? SEED_COUNT); seed++) {
    const actions = genSequence(seed);
    const result = runSequence(actions);
    if (!result.ok) {
      const minimal = minimize(actions, (candidate) => !runSequence(candidate).ok);
      const message = formatCounterexample(seed, result, minimal);
      console.error(message);
      assert.fail(message);
    }
  }
  const elapsedMs = Number(process.hrtime.bigint() - started) / 1e6;
  console.log(`turn-machine property sweep: ${onlySeed ? 1 : SEED_COUNT} sequences in ${elapsedMs.toFixed(1)}ms`);
  assert.ok(elapsedMs < 2000, `property sweep took ${elapsedMs}ms, budget 2000ms`);
});

test("queue non-starvation: released + compatible head always advances over random states", () => {
  const rng = mulberry32(35511);
  for (let i = 0; i < 5000; i++) {
    const m = createTurnMachineState(Math.floor(rng() * 20_000), 1 + Math.floor(rng() * 5));
    m.yielded = rng() < 0.4;
    m.bgSettledIndex = rng() < 0.5 ? 10 + Math.floor(rng() * 40) : undefined;
    m.parkQueue = rng() < 0.1;
    const queue = [{
      id: "h",
      compatible: rng() < 0.9,
      sendable: rng() < 0.95,
    }];
    const ctx = {
      nativeOpen: rng() < 0.8,
      finishPending: rng() < 0.3,
      steerEnabled: rng() < 0.9,
      procAlive: rng() < 0.95,
    };
    const d = decideQueueDrive(m, queue, ctx);
    const head = queue[0];
    if (isReleased(m) && head.compatible && head.sendable && !m.parkQueue && ctx.procAlive) {
      assert.ok(d.op === "dispatch" || d.op === "steer", `starved: ${JSON.stringify(d)} ctx=${JSON.stringify(ctx)}`);
    }
  }
});

test("queue drain simulation never leaves a compatible entry behind", () => {
  const rng = mulberry32(777);
  for (let trial = 0; trial < 200; trial++) {
    const world = freshWorld();
    const count = 1 + Math.floor(rng() * 5);
    for (let i = 0; i < count; i++) {
      world.queue.push({ id: `q${i}`, compatible: true, sendable: true });
    }
    let processed = 0;
    for (let step = 0; step < 400 && processed < count; step++) {
      // Give the active cycle a complete aligned reply and enough quiet time.
      world.m.hasCompletedReply = true;
      world.m.replyAligned = true;
      world.m.streamMatchesReply = true;
      world.m.streamingText = "reply";
      world.m.latestPromptEndedAt = world.clock;
      world.m.activeThought = false;
      world.m.pendingThought = false;
      world.m.runningToolCalls = 0;
      world.clock += QUIET_MS;
      const verdict = evaluateForegroundSettle(world.m, settleEvidence(world.m, world.clock));
      if (verdict.allowed) {
        applyForegroundSettled(world.m, 100 + processed);
        world.settledCycle = world.m.inputCount;
      }
      const drive = decideQueueDrive(world.m, world.queue, {
        nativeOpen: true, finishPending: false, steerEnabled: true, procAlive: true,
      });
      if (drive.op === "dispatch" || drive.op === "steer") {
        const idx = world.queue.findIndex((e) => e.id === drive.id);
        if (idx >= 0) world.queue.splice(idx, 1);
        processed += 1;
        // The dispatched entry opens a new active cycle.
        world.m.inputCount += 1;
        world.m.bgSettledIndex = undefined;
        world.m.yielded = false;
        world.m.latestPromptEndedAt = undefined;
        world.m.foregroundAt = world.clock;
        world.m.hasCompletedReply = false;
        world.m.replyAligned = false;
      }
    }
    assert.equal(processed, count, `trial ${trial}: only ${processed}/${count} entries drained`);
    assert.equal(world.queue.length, 0);
  }
});
