// What the sidebar and the assistant's readiness card read about adding and confirming computers on every first screen
// (lib/add-computer.ts): whether this hub takes them, and which computers wait to be confirmed or never connected.
// Their own file because the rest of add-computer.ts (the Add a computer dialog's request, commands, stages and error
// words) loads with that dialog and the Machines pages.
import { hubHas } from "./store";
import type { Machine } from "./types";

export const MACHINES_ADD_FEATURE = "machines_add";

/** Machines carry `trust` and take POST /machines/{id}/confirm | reject (docs/protocol/protocol.md "Computer trust"). */
export const MACHINE_TRUST_FEATURE = "machine_trust";

/** Whether this hub lets a signed-in device add a computer; an old hub (or one that sent no features) does not. */
export function canAddComputer(features: string[]): boolean {
  return hubHas(features, MACHINES_ADD_FEATURE, false);
}

/** Whether this hub says which computers wait to be confirmed and takes "It's mine" / "Not mine". */
export function canConfirmComputer(features: string[]): boolean {
  return hubHas(features, MACHINE_TRUST_FEATURE, false);
}

export function isPending(m: Pick<Machine, "trust"> | undefined): boolean {
  return m?.trust === "pending";
}

/** A computer added here that has not come online once (the hub's error_code never_connected, or one waiting to be
 *  confirmed that the hub has never seen): it is not "Offline", it was never there. */
export function neverConnected(m: Pick<Machine, "online" | "trust" | "error_code" | "last_seen">): boolean {
  if (m.online) return false;
  return m.error_code === "never_connected" || (isPending(m) && !m.last_seen);
}

/**
 * The computer "Confirm computer" opens: `preferred` (the step's machine) while it waits to be confirmed, else the first one waiting
 * that is online (it can be asked about now), else the first one waiting; undefined when none waits.
 */
export function pendingToConfirm(machines: Machine[], preferred?: string): Machine | undefined {
  const waiting = machines.filter(isPending);
  return waiting.find((m) => preferred && m.id === preferred) ?? waiting.find((m) => m.online) ?? waiting[0];
}
