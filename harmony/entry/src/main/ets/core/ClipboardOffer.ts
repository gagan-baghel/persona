/**
 * Pure-TS state & privacy-first policy engine for HarmonyOS Smart `ClipboardOffer`
 * (parity with iOS `ClipboardOffer.swift`, upgraded with HarmonyOS `pasteboard.detectPatterns` gate
 * so unrelated clipboard text never triggers an unsolicited system paste privacy prompt).
 */

export const CLIPBOARD_OFFER_PREFS_NAME: string = 'persona.clipboard-offer';
export const CLIPBOARD_OFFER_ENABLED_KEY: string = 'clipboard.offerOnReturn';
export const CLIPBOARD_OFFER_LAST_MACHINE_KEY: string = 'clipboard.lastMachine';
export const CLIPBOARD_OFFER_SEEN_COUNT_KEY: string = 'clipboard.seenChangeCount';

export type ClipboardPatternKind = 'url' | 'http_url' | 'email' | 'number' | 'flight_number';

export interface ClipboardMachineTarget {
  id: string;
  name: string;
  path: string;
  online: boolean;
  pending: boolean;
  clipboardUsable: boolean;
}

export interface ClipboardOfferGateInput {
  enabled: boolean;
  away: boolean;
  seenChangeCount: number | undefined;
  currentChangeCount: number;
  detectedPatterns: ClipboardPatternKind[];
  assistiveActive?: boolean;
}

export interface ClipboardOfferBannerState {
  changeCount: number;
  patterns: ClipboardPatternKind[];
  machineId: string;
  machineName: string;
  machinePath: string;
}

/**
 * Select the best machine to offer sending the clipboard to:
 * prefers the last machine sent to if still online and clipboard-usable,
 * otherwise the first online non-pending clipboard-usable machine.
 */
export function selectClipboardTarget(
  machines: ClipboardMachineTarget[],
  preferredPath: string = ''
): ClipboardMachineTarget | undefined {
  const ready = machines.filter((m: ClipboardMachineTarget): boolean => m.online && !m.pending && m.clipboardUsable && !!m.id);
  if (ready.length === 0) return undefined;
  if (preferredPath) {
    const preferred = ready.find((m: ClipboardMachineTarget): boolean => m.path === preferredPath || m.id === preferredPath);
    if (preferred) return preferred;
  }
  return ready[0];
}

/**
 * Privacy-first gate: offer ONLY when enabled, returning from background (`away`),
 * `changeCount` actually advanced since leaving, assistive mode isn't suppressing toasts,
 * and `pasteboard.detectPatterns` matched at least one actionable pattern (URL, email, number, flight)
 * without reading raw clipboard text.
 */
export function shouldOfferClipboard(input: ClipboardOfferGateInput): boolean {
  if (!input.enabled || !input.away || input.assistiveActive === true) return false;
  if (input.seenChangeCount === undefined || !Number.isFinite(input.seenChangeCount)) return false;
  if (!Number.isFinite(input.currentChangeCount) || input.currentChangeCount === input.seenChangeCount) return false;
  return input.detectedPatterns.length > 0;
}

/** Human-readable localization key describing the detected clipboard pattern. */
export function clipboardPatternSummaryKey(patterns: ClipboardPatternKind[]): string {
  if (patterns.includes('http_url') || patterns.includes('url')) return 'clipboard_offer_pattern_link';
  if (patterns.includes('email')) return 'clipboard_offer_pattern_email';
  if (patterns.includes('flight_number')) return 'clipboard_offer_pattern_flight';
  if (patterns.includes('number')) return 'clipboard_offer_pattern_number';
  return 'clipboard_offer_pattern_item';
}

export function createClipboardOfferState(
  changeCount: number,
  patterns: ClipboardPatternKind[],
  target: ClipboardMachineTarget | undefined
): ClipboardOfferBannerState {
  return {
    changeCount: changeCount,
    patterns: patterns.slice(),
    machineId: target ? target.id : '',
    machineName: target ? target.name : '',
    machinePath: target ? target.path : ''
  };
}
