// Display metadata only. The Hub owns the account id, grouping and quota calculations.
export function quotaAccountLabel(raw: Object | null | undefined): string {
  if (typeof raw !== 'string' || raw.length > 128) return '';
  const label = raw.replace(/[\u0000-\u0020\u007f-\u009f\u2028\u2029]+/g, ' ').trim();
  // The wire limit is 128 UTF-8 bytes. Reject malformed or oversized labels rather
  // than displaying an ambiguous prefix shared by two different accounts.
  try {
    return encodeURIComponent(label).replace(/%[0-9A-F]{2}/g, 'x').length <= 128 ? label : '';
  } catch (_) {
    return '';
  }
}

export function quotaAccountTitle(name: string, plan: string, label: string): string {
  // Older collectors may put the account itself in name. Keep their separate plan line.
  const tier = plan.trim();
  if (!label || !tier || name.toLowerCase().includes(tier.toLowerCase())) return name;
  return (name + ' ' + tier).trim();
}

export type UsageAccountUseState = 'active' | 'standby' | 'cooling';

export interface UsageAccountUse {
  readonly state: UsageAccountUseState;
  readonly activeOn: readonly string[];
  readonly coolingUntilMs: number;
}

export interface UsageAccountUseLine {
  readonly state: UsageAccountUseState;
  readonly text: string;
}

export interface UsageAccountUseTemplates {
  readonly active: string;
  readonly activeCooling: string;
  readonly standby: string;
  readonly cooling: string;
}

/**
 * Parses additive `UsageAccount.use` (`#34644`). Unknown states return `null` so clients stay quiet.
 */
export function parseUsageAccountUse(raw: Object | null | undefined): UsageAccountUse | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  const rawState = typeof rec['state'] === 'string' ? (rec['state'] as string).trim() : '';
  if (rawState !== 'active' && rawState !== 'standby' && rawState !== 'cooling') {
    return null;
  }
  const activeOn: string[] = [];
  if (Array.isArray(rec['active_on'])) {
    const items = rec['active_on'] as Object[];
    for (let i = 0; i < items.length; i += 1) {
      if (typeof items[i] === 'string') {
        const name = (items[i] as string).trim();
        if (name) activeOn.push(name);
      }
    }
  }
  const rawCooling = typeof rec['cooling_until'] === 'string' ? (rec['cooling_until'] as string).trim() : '';
  const coolingUntilMs = rawCooling ? Date.parse(rawCooling) : Number.NaN;
  return {
    state: rawState,
    activeOn: activeOn,
    coolingUntilMs: Number.isFinite(coolingUntilMs) ? coolingUntilMs : Number.NaN
  };
}

/** Parses optional per-machine local launcher bindings (`machine_launchers`) on `UsageAccount`. */
export function parseMachineLaunchers(raw: Object | null | undefined): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return out;
  const rec = raw as Record<string, Object>;
  const keys = Object.keys(rec);
  for (let i = 0; i < keys.length; i += 1) {
    const key = keys[i].trim();
    const val = rec[keys[i]];
    if (!key || !Array.isArray(val)) continue;
    const list: string[] = [];
    const items = val as Object[];
    for (let j = 0; j < items.length; j += 1) {
      if (typeof items[j] === 'string') {
        const launcher = (items[j] as string).trim();
        if (launcher) list.push(launcher);
      }
    }
    if (list.length > 0) {
      out[key] = list;
    }
  }
  return out;
}

/**
 * Formats the per-account Antigravity use status line matching Web `accountUseLine` (#34644).
 * `standby` is shown only when `usedAccountsCount > 1` so single-account cards stay quiet.
 */
export function formatUsageAccountUse(
  use: UsageAccountUse | null | undefined,
  usedAccountsCount: number,
  nowMs: number,
  formatReset: (resetMs: number) => string,
  templates: UsageAccountUseTemplates
): UsageAccountUseLine | null {
  if (!use) return null;
  const coolingReset = (Number.isFinite(use.coolingUntilMs) && use.coolingUntilMs > nowMs)
    ? formatReset(use.coolingUntilMs).trim()
    : '';
  if (use.state === 'active') {
    const machines = use.activeOn.join(', ');
    if (!machines) return null;
    if (coolingReset) {
      return {
        state: 'active',
        text: templates.activeCooling
          .replace('{machines}', () => machines)
          .replace('{reset}', () => coolingReset)
      };
    }
    return {
      state: 'active',
      text: templates.active.replace('{machines}', () => machines)
    };
  }
  if (use.state === 'cooling') {
    if (!coolingReset) return null;
    return {
      state: 'cooling',
      text: templates.cooling.replace('{reset}', () => coolingReset)
    };
  }
  if (use.state === 'standby') {
    return usedAccountsCount > 1 ? { state: 'standby', text: templates.standby } : null;
  }
  return null;
}
