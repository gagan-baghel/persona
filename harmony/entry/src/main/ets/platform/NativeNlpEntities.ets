import { EntityType, textProcessing } from '@kit.NaturalLanguageKit';
import type { ExtractedNlpEntity, NlpEntityKind, TodoEntityPrefill } from '../core/NlpEntityFallback';
import {
  buildTodoPrefillFromEntities,
  extractFallbackDateTime,
  extractFallbackEntities
} from '../core/NlpEntityFallback';

function mapNativeEntityType(rawType: EntityType): NlpEntityKind | undefined {
  if (rawType === EntityType.DATETIME) return 'datetime';
  if (rawType === EntityType.LOCATION) return 'location';
  if (rawType === EntityType.URL) return 'url';
  if (rawType === EntityType.EMAIL) return 'email';
  if (rawType === EntityType.PHONE_NO) return 'phoneNo';
  return undefined;
}

function formatYmd(date: Date): string {
  const y = String(date.getFullYear());
  const m = String(date.getMonth() + 1).padStart(2, '0');
  const d = String(date.getDate()).padStart(2, '0');
  return y + '-' + m + '-' + d;
}

function formatLocalIso(date: Date): string {
  const offset = -date.getTimezoneOffset();
  const sign = offset >= 0 ? '+' : '-';
  const abs = Math.abs(offset);
  const oh = String(Math.floor(abs / 60)).padStart(2, '0');
  const om = String(abs % 60).padStart(2, '0');
  const hh = String(date.getHours()).padStart(2, '0');
  const mm = String(date.getMinutes()).padStart(2, '0');
  return formatYmd(date) + 'T' + hh + ':' + mm + ':00' + sign + oh + ':' + om;
}

function parseNativeEntity(entity: textProcessing.Entity, referenceMs: number): ExtractedNlpEntity | undefined {
  const kind = mapNativeEntityType(entity.type);
  if (!kind) return undefined;
  const text = (entity.text || '').trim();
  if (!text) return undefined;
  const out: ExtractedNlpEntity = {
    type: kind,
    text: text,
    charOffset: typeof entity.charOffset === 'number' && Number.isFinite(entity.charOffset) ? entity.charOffset : 0,
    normalized: text
  };
  if (kind === 'datetime') {
    let parsedFromJson = false;
    if (entity.jsonObject) {
      try {
        const meta = JSON.parse(entity.jsonObject) as Record<string, Object>;
        const tsRaw = meta['timestamp'] ?? meta['startTimestamp'] ?? meta['time'];
        if (typeof tsRaw === 'number' && Number.isFinite(tsRaw) && tsRaw > 0) {
          const epochMs = tsRaw < 100000000000 ? tsRaw * 1000 : tsRaw;
          const date = new Date(epochMs);
          out.isoDate = formatYmd(date);
          const hasTime = meta['hasTime'] === true || date.getHours() !== 0 || date.getMinutes() !== 0;
          out.hasTime = hasTime;
          if (hasTime) out.isoDateTime = formatLocalIso(date);
          parsedFromJson = true;
        }
      } catch (_) { }
    }
    if (!parsedFromJson) {
      const fallback = extractFallbackDateTime(text, referenceMs);
      if (fallback) {
        out.isoDate = fallback.isoDate;
        out.isoDateTime = fallback.isoDateTime;
        out.hasTime = fallback.hasTime;
      }
    }
  }
  return out;
}

export class NativeNlpEntities {
  static isSupported(): boolean {
    try {
      return canIUse('SystemCapability.AI.NaturalLanguage.TextProcessing');
    } catch (_) {
      return false;
    }
  }

  /**
   * Extract structured entities on-device using HarmonyOS `@kit.NaturalLanguageKit`
   * `textProcessing.getEntity(text, { entityTypes, timestamp })`, with transparent fallback
   * to the pure-TS parser when the NLP kit is unavailable or returns no entities.
   */
  static async extractTodoPrefill(text: string, referenceMs: number = Date.now()): Promise<TodoEntityPrefill> {
    const cleaned = (text || '').trim();
    if (!cleaned) {
      return { dueDate: '', dueAt: '', location: '', urls: [], emails: [], phones: [], entities: [], source: 'fallback' };
    }
    const safeRef = Number.isFinite(referenceMs) ? Math.floor(referenceMs) : Date.now();
    if (NativeNlpEntities.isSupported()) {
      try {
        const config: textProcessing.EntityConfig = {
          entityTypes: [
            EntityType.DATETIME,
            EntityType.LOCATION,
            EntityType.URL,
            EntityType.EMAIL,
            EntityType.PHONE_NO
          ],
          timestamp: safeRef
        };
        const rawEntities = await textProcessing.getEntity(cleaned.slice(0, 1000), config);
        const mapped: ExtractedNlpEntity[] = [];
        for (const item of rawEntities || []) {
          const parsed = parseNativeEntity(item, safeRef);
          if (parsed) mapped.push(parsed);
        }
        if (mapped.length > 0) {
          // Enrich missing due/location slots if native NLP only returned a subset.
          const prefill = buildTodoPrefillFromEntities(mapped, 'native_nlp');
          if (!prefill.dueDate || !prefill.location) {
            const fallback = buildTodoPrefillFromEntities(extractFallbackEntities(cleaned, safeRef), 'fallback');
            if (!prefill.dueDate && fallback.dueDate) {
              prefill.dueDate = fallback.dueDate;
              prefill.dueAt = fallback.dueAt;
            }
            if (!prefill.location && fallback.location) {
              prefill.location = fallback.location;
            }
          }
          return prefill;
        }
      } catch (_) {
        // Fall through to pure-TS parser on emulator / unsupported device / timeout.
      }
    }
    const fallbackEntities = extractFallbackEntities(cleaned, safeRef);
    return buildTodoPrefillFromEntities(fallbackEntities, 'fallback');
  }
}
