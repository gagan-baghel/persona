/**
 * Pure TypeScript specification for unified `Disclosure` fold controls (parity with iOS `Disclosure.swift`).
 * Keeps leading chevron orientation, preset label resolution ("Show Full Text"/"Show Less",
 * "Show All N [unit]", "Details"/"Hide", "Original"), and accessible state descriptions deterministic
 * and directly importable by Node unit tests without ArkUI runtime dependencies.
 */

export type DisclosureKind = 'full' | 'all' | 'details' | 'raw';

export type DisclosureUnit = 'items' | 'lines' | 'files';

export interface DisclosureSpec {
  readonly kind: DisclosureKind;
  readonly open: boolean;
  readonly count?: number;
  readonly unit?: DisclosureUnit;
  readonly customLabel?: string;
}

export type DisclosureTranslator = (key: string) => string;

export function disclosureLabel(spec: DisclosureSpec, t: DisclosureTranslator): string {
  if (spec.customLabel && spec.customLabel.trim().length > 0) {
    return spec.customLabel;
  }
  switch (spec.kind) {
    case 'full':
      return spec.open ? t('disclosure_show_less') : t('disclosure_show_full_text');
    case 'all': {
      if (spec.open) {
        return t('disclosure_show_less');
      }
      const count = typeof spec.count === 'number' && Number.isFinite(spec.count) ? Math.max(0, Math.floor(spec.count)) : 0;
      const unit: DisclosureUnit = spec.unit || 'items';
      const key = unit === 'files'
        ? 'disclosure_show_all_files'
        : unit === 'lines'
          ? 'disclosure_show_all_lines'
          : 'disclosure_show_all_items';
      return t(key).replace('{n}', String(count));
    }
    case 'details':
      return spec.open ? t('disclosure_hide') : t('disclosure_details');
    case 'raw':
      return spec.open ? t('disclosure_hide') : t('disclosure_original');
  }
}

export function disclosureChevronAngle(open: boolean): number {
  return open ? 90 : 0;
}

export function disclosureAccessibilityStateKey(open: boolean): string {
  return open ? 'work_expanded' : 'work_collapsed';
}
