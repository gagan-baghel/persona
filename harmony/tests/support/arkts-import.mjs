import { existsSync } from 'node:fs';

export function resolveArkTSImport(specifier, parentURL) {
  const base = new URL(specifier, parentURL).href;
  if (base.endsWith('.ts') || base.endsWith('.ets')) return { url: base, shortCircuit: true };
  const ts = base + '.ts';
  return { url: existsSync(new URL(ts)) ? ts : base + '.ets', shortCircuit: true };
}
