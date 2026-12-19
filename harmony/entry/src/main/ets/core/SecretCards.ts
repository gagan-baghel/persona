/**
 * Pure TypeScript protocol helpers for Secret Handoff (`secret_handoff`),
 * Secret Run (`secret_run` + `SecretRunToolDetail`), and Extension `secret_references` (`op://`)
 * & `SecretProviderSections` (`secret_users`, `handoff_rules`).
 */

export const SECRET_HANDOFF_TOOL = 'secret_handoff';
export const SECRET_HANDOFF_FEATURE = 'secret_handoff';
export const SECRET_HANDOFF_REFUSED_CODE = 'secret_handoff_elsewhere';

export const SECRET_RUN_TOOL = 'secret_run';
export const SECRET_RUN_ENV_FEATURE = 'secret_run_env';
export const SECRET_RUN_ENV_REFUSED_CODE = 'secret_run_env_elsewhere';

export const EXTENSION_SECRET_REFERENCES_FEATURE = 'extension_secret_references';
export const LAUNCHER_SECRET_REFERENCES_FEATURE = 'launcher_secret_references';
export const EXTENSION_FEATURE_SECRET_REFERENCES = 'secret_references';

export type HandoffLauncherKind = 'provider' | 'claude' | 'script' | 'function' | 'alias' | 'shell';
export type SecretRunDelivery = 'stdin' | 'env';
export type SecretRunStatus = 'ran' | 'failed' | 'declined' | 'expired' | 'refused';
export type SecretRunOutcomeKind = 'exited' | 'timed_out' | 'not_run';

export interface SecretHandoffVariable {
  readonly name: string;
  readonly provider: string;
  readonly providerName: string;
  readonly title: string;
  readonly item: string;
}

export interface SecretHandoffRequest {
  readonly storeOperation: string;
  readonly isStore: boolean;
  readonly storeTargetReady: boolean;
  readonly variables: readonly SecretHandoffVariable[];
  readonly agent: string;
  readonly machineName: string;
  readonly cwd: string;
  readonly prompt: string;
  readonly launcher: string;
  readonly launcherKind?: HandoffLauncherKind;
  readonly site: string;
  readonly app: string;
  readonly appId: string;
  readonly isAppFill: boolean;
  readonly isFill: boolean;
}

export interface SecretRunField {
  readonly key: string;
  readonly label: string;
  readonly placeholder: string;
  readonly secret: boolean;
}

export interface SecretRunRequest {
  readonly machine: string;
  readonly machineName: string;
  readonly purpose: string;
  readonly commands: readonly string[];
  readonly delivery: SecretRunDelivery;
  readonly subject: string;
}

export interface SecretRunCommandResult {
  readonly command: string;
  readonly exit_code: number;
  readonly timed_out: boolean;
  readonly output: string;
  readonly truncated: boolean;
  readonly output_withheld: boolean;
}

export interface SecretRunResult {
  readonly status: SecretRunStatus;
  readonly machine: string;
  readonly message: string;
  readonly results: readonly SecretRunCommandResult[];
}

export interface SecretRunResultRow {
  readonly command: string;
  readonly outcome: SecretRunOutcomeKind;
  readonly exitCode?: number;
  readonly output: string;
  readonly truncated: boolean;
  readonly withheld: boolean;
}

export interface ExtensionSecretReference {
  readonly provider: string;
  readonly provider_name: string;
  readonly reference: string;
  readonly title: string;
}

export interface ExtensionSecretInfo {
  readonly name: string;
  readonly title: string;
  readonly description: string;
  readonly set: boolean;
  readonly required: boolean;
  readonly isEntrySecret: boolean;
  readonly reference?: ExtensionSecretReference;
}

export interface ExtensionSecretUser {
  readonly id: string;
  readonly kind: 'extension' | 'launcher';
  readonly extension: string;
  readonly extension_name: string;
  readonly secret: string;
  readonly secret_title: string;
  readonly entry_title: string;
  readonly launcher: string;
  readonly launcher_name: string;
  readonly machine: string;
  readonly reference: string;
}

export interface HandoffRule {
  readonly id: string;
  readonly reference: string;
  readonly launcher: string;
  readonly machine: string;
  readonly by: string;
  readonly at: string;
  readonly kind: string;
}

const VALID_LAUNCHER_KINDS: ReadonlySet<string> = new Set([
  'provider',
  'claude',
  'script',
  'function',
  'alias',
  'shell'
]);

const VALID_RUN_STATUSES: ReadonlySet<string> = new Set([
  'ran',
  'failed',
  'declined',
  'expired',
  'refused'
]);

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function trimmedText(rec: Record<string, Object>, key: string): string {
  const val = rec[key];
  return typeof val === 'string' ? val.trim() : '';
}

function rawBool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const val = rec[key];
  return typeof val === 'boolean' ? val : fallback;
}

function rawRows(rec: Record<string, Object>, key: string): Record<string, Object>[] {
  const val = rec[key];
  if (!Array.isArray(val)) return [];
  const out: Record<string, Object>[] = [];
  for (const item of val as Object[]) {
    if (item && typeof item === 'object' && !Array.isArray(item)) out.push(item as Record<string, Object>);
  }
  return out;
}

export function isSecretHandoffInteraction(kind: string, toolName: string): boolean {
  return kind === 'permission' && toolName === SECRET_HANDOFF_TOOL;
}

export function isSecretRunInteraction(kind: string, toolName: string): boolean {
  return kind === 'permission' && toolName === SECRET_RUN_TOOL;
}

export function isSecretCardTool(toolName: string): boolean {
  return toolName === SECRET_HANDOFF_TOOL || toolName === SECRET_RUN_TOOL;
}

export function parseSecretHandoffRequest(toolInput: Record<string, Object> | undefined): SecretHandoffRequest {
  const input = asRecord(toolInput);
  const storeOperation = trimmedText(input, 'store_operation');
  const variables: SecretHandoffVariable[] = [];
  for (const row of rawRows(input, 'variables')) {
    const name = trimmedText(row, 'name');
    if (!name) continue;
    const provider = trimmedText(row, 'provider');
    const providerName = trimmedText(row, 'provider_name');
    const title = trimmedText(row, 'title');
    const providerShown = providerName || provider;
    const item = title ? (providerShown ? `${providerShown} › ${title}` : title) : providerShown;
    variables.push({ name, provider, providerName, title, item });
  }
  const launcher = trimmedText(input, 'launcher');
  const rawKind = trimmedText(input, 'launcher_kind');
  const launcherKind = launcher && VALID_LAUNCHER_KINDS.has(rawKind) ? (rawKind as HandoffLauncherKind) : undefined;
  const site = trimmedText(input, 'site');
  const app = trimmedText(input, 'app');
  const appId = trimmedText(input, 'app_id');
  const isAppFill = app.length > 0;
  const isFill = site.length > 0 || isAppFill;
  return {
    storeOperation,
    isStore: storeOperation !== '',
    // The provider's localized title contains the confirmed operation, vault and item.
    storeTargetReady: (storeOperation === 'create' || storeOperation === 'edit') &&
      Array.isArray(input['variables']) && variables.length === (input['variables'] as Object[]).length &&
      variables.length > 0 && variables.every((field: SecretHandoffVariable) => !!field.provider && !!field.title),
    variables,
    agent: trimmedText(input, 'agent'),
    machineName: trimmedText(input, 'machine_name'),
    cwd: trimmedText(input, 'cwd'),
    prompt: trimmedText(input, 'prompt'),
    launcher,
    launcherKind,
    site,
    app,
    appId,
    isAppFill,
    isFill
  };
}

export function secretHandoffCanApproveFromCard(fromCard: boolean, variablesCount: number): boolean {
  return fromCard && variablesCount > 0;
}

export function parseSecretRunRequest(toolInput: Record<string, Object> | undefined): SecretRunRequest | undefined {
  const input = asRecord(toolInput);
  const rawCommands = input['commands'];
  if (!Array.isArray(rawCommands)) return undefined;
  const commands: string[] = [];
  for (const entry of rawCommands as Object[]) {
    if (typeof entry === 'string') commands.push(entry);
  }
  if (commands.length === 0) return undefined;
  const machineName = trimmedText(input, 'machine_name');
  const machineId = trimmedText(input, 'machine');
  const machine = machineName || machineId;
  const purpose = trimmedText(input, 'purpose');
  const delivery: SecretRunDelivery = input['delivery'] === 'env' ? 'env' : 'stdin';
  return {
    machine,
    machineName,
    purpose,
    commands,
    delivery,
    subject: purpose || machine
  };
}

export function parseSecretRunFields(rawInteraction: Record<string, Object>): SecretRunField[] {
  const fields: SecretRunField[] = [];
  for (const row of rawRows(rawInteraction, 'fields')) {
    const key = trimmedText(row, 'key');
    if (!key) continue;
    fields.push({
      key,
      label: trimmedText(row, 'label') || key,
      placeholder: trimmedText(row, 'placeholder') || trimmedText(row, 'label') || key,
      secret: rawBool(row, 'secret', true)
    });
  }
  return fields;
}

/**
 * Determine the exact per-request `X-Persona-Features` header value for `/api/v1/interactions/{id}/resolve`.
 * Plain declines (`allow: false`, `dismiss: true`, `cancel: true`) never carry these headers.
 * Approvals (`allow: true`) from non-card quick paths return `undefined` (and must be rejected client-side).
 */
export function secretResolveFeaturesHeader(
  kind: string,
  toolName: string,
  toolInput: Record<string, Object> | undefined,
  allow: boolean,
  fromCard: boolean
): string | undefined {
  if (kind !== 'permission' || !allow || !fromCard) return undefined;
  if (toolName === SECRET_HANDOFF_TOOL) return SECRET_HANDOFF_FEATURE;
  if (toolName === SECRET_RUN_TOOL) {
    const input = asRecord(toolInput);
    if (input['delivery'] === 'env') return SECRET_RUN_ENV_FEATURE;
  }
  return undefined;
}

export function isValidSecretRunResolution(
  body: Record<string, Object>,
  fromCard: boolean
): boolean {
  if (body['allow'] === false) {
    return Object.keys(body).length === 1;
  }
  if (!fromCard || body['allow'] !== true) return false;
  const values = asRecord(body['values']);
  const keys = Object.keys(values);
  if (keys.length === 0) return false;
  const pw = values['password'];
  return typeof pw === 'string' && pw.trim().length > 0;
}

const AGY_RESULT_HEADER_RE = /^(?:Created At: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})\r?\nCompleted At: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})(?:\r?\n|$))+/;

export function stripToolResultTimestampHeaders(text: string): string {
  if (!text.startsWith('Created At: ')) return text;
  const match = AGY_RESULT_HEADER_RE.exec(text);
  if (!match) return text;
  const rest = text.slice(match[0].length);
  if (rest.startsWith('Output:\r\n')) return rest.slice('Output:\r\n'.length);
  if (rest.startsWith('Output:\n')) return rest.slice('Output:\n'.length);
  return rest;
}

export function parseSecretRunResult(rawText: string): SecretRunResult | undefined {
  const cleaned = stripToolResultTimestampHeaders(rawText).trim();
  if (!cleaned || !cleaned.startsWith('{')) return undefined;
  let parsed: Object;
  try {
    parsed = JSON.parse(cleaned) as Object;
  } catch (_) {
    return undefined;
  }
  const obj = asRecord(parsed);
  const status = trimmedText(obj, 'status');
  if (!VALID_RUN_STATUSES.has(status)) return undefined;
  const results: SecretRunCommandResult[] = [];
  for (const row of rawRows(obj, 'results')) {
    const command = typeof row['command'] === 'string' ? (row['command'] as string) : '';
    const exitCode = typeof row['exit_code'] === 'number' && Number.isFinite(row['exit_code'] as number)
      ? Math.trunc(row['exit_code'] as number) : -1;
    results.push({
      command,
      exit_code: exitCode,
      timed_out: rawBool(row, 'timed_out', false),
      output: typeof row['output'] === 'string' ? (row['output'] as string) : '',
      truncated: rawBool(row, 'truncated', false),
      output_withheld: rawBool(row, 'output_withheld', false)
    });
  }
  return {
    status: status as SecretRunStatus,
    machine: trimmedText(obj, 'machine'),
    message: trimmedText(obj, 'message'),
    results
  };
}

export function secretRunResultRows(
  result: SecretRunResult,
  commands: readonly string[]
): SecretRunResultRow[] {
  const rows: SecretRunResultRow[] = [];
  for (const r of result.results) {
    const withheld = r.output_withheld === true;
    const trimmedOutput = withheld ? '' : r.output.replace(/^\n+|\n+$/g, '');
    rows.push({
      command: r.command,
      outcome: r.timed_out ? 'timed_out' : 'exited',
      exitCode: r.timed_out ? undefined : r.exit_code,
      output: trimmedOutput,
      truncated: r.truncated && !withheld,
      withheld
    });
  }
  if (commands.length > rows.length) {
    for (let i = rows.length; i < commands.length; i++) {
      rows.push({
        command: commands[i],
        outcome: 'not_run',
        output: '',
        truncated: false,
        withheld: false
      });
    }
  }
  return rows;
}

export function hasExtensionSecretReferencesFeature(
  hubFeatures: readonly string[],
  extensionFeatures: readonly string[] = []
): boolean {
  return hubFeatures.includes(EXTENSION_SECRET_REFERENCES_FEATURE) ||
    hubFeatures.includes('plugin_secret_references') ||
    extensionFeatures.includes(EXTENSION_FEATURE_SECRET_REFERENCES);
}

export function parseExtensionSecretDetails(detail: Record<string, Object>): {
  readonly secrets: ExtensionSecretInfo[];
  readonly secretUsers: ExtensionSecretUser[];
  readonly handoffRules: HandoffRule[];
  readonly extensionFeatures: string[];
} {
  const secrets: ExtensionSecretInfo[] = [];
  for (const row of rawRows(detail, 'secrets')) {
    const name = trimmedText(row, 'name');
    if (!name) continue;
    const rawRef = asRecord(row['reference']);
    const refString = trimmedText(rawRef, 'reference');
    const provider = trimmedText(rawRef, 'provider');
    const providerName = trimmedText(rawRef, 'provider_name');
    const refTitle = trimmedText(rawRef, 'title');
    const reference: ExtensionSecretReference | undefined = refString || provider || providerName
      ? {
          provider,
          provider_name: providerName,
          reference: refString,
          title: refTitle
        }
      : undefined;
    secrets.push({
      name,
      title: trimmedText(row, 'title') || name,
      description: trimmedText(row, 'description'),
      set: rawBool(row, 'set', false),
      required: rawBool(row, 'required', false),
      isEntrySecret: rawBool(row, 'entry_secret', false) || trimmedText(row, 'scope') === 'entry',
      reference
    });
  }

  const secretUsers: ExtensionSecretUser[] = [];
  let userIdx = 0;
  for (const row of rawRows(detail, 'secret_users')) {
    const kind = trimmedText(row, 'kind') === 'launcher' ? 'launcher' : 'extension';
    const extension = trimmedText(row, 'extension');
    const extensionName = trimmedText(row, 'extension_name');
    const secret = trimmedText(row, 'secret');
    const secretTitle = trimmedText(row, 'secret_title');
    const entryTitle = trimmedText(row, 'entry_title');
    const launcher = trimmedText(row, 'launcher');
    const launcherName = trimmedText(row, 'launcher_name');
    const machine = trimmedText(row, 'machine');
    const reference = trimmedText(row, 'reference');
    const id = [kind, extension, secret, entryTitle, launcher, machine, reference, String(userIdx++)].join('|');
    secretUsers.push({
      id,
      kind,
      extension,
      extension_name: extensionName,
      secret,
      secret_title: secretTitle,
      entry_title: entryTitle,
      launcher,
      launcher_name: launcherName,
      machine,
      reference
    });
  }

  const handoffRules: HandoffRule[] = [];
  for (const row of rawRows(detail, 'handoff_rules')) {
    const id = trimmedText(row, 'id');
    const reference = trimmedText(row, 'reference');
    const launcher = trimmedText(row, 'launcher');
    const machine = trimmedText(row, 'machine');
    if (!id) continue;
    handoffRules.push({
      id,
      reference,
      launcher,
      machine,
      by: trimmedText(row, 'by'),
      at: trimmedText(row, 'at'),
      kind: trimmedText(row, 'kind')
    });
  }

  const rawFeatures = detail['features'];
  const extensionFeatures: string[] = [];
  if (Array.isArray(rawFeatures)) {
    for (const f of rawFeatures as Object[]) {
      if (typeof f === 'string' && f.trim()) extensionFeatures.push(f.trim());
    }
  }

  return { secrets, secretUsers, handoffRules, extensionFeatures };
}

/**
 * Build strictly exclusive `{ reference }` XOR `{ value }` payload for
 * `PUT /api/v1/extensions/{id}/-/secrets/{name}`.
 */
export function buildExtensionSecretPutBody(
  mode: 'reference' | 'value',
  rawInput: string
): Record<string, Object> {
  const cleaned = mode === 'reference' ? rawInput.trim() : rawInput;
  if (!cleaned.trim()) {
    throw new Error('invalid_secret');
  }
  const out: Record<string, Object> = {};
  if (mode === 'reference') out['reference'] = cleaned;
  else out['value'] = cleaned;
  return out;
}
