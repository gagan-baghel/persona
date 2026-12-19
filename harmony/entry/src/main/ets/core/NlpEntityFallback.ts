/**
 * Pure-TS fallback on-device NLP entity extractor for dates/times, locations, URLs, emails, and phones.
 * Used when `@kit.NaturalLanguageKit` is unavailable (e.g., emulator, host tests, older devices)
 * and to normalize extracted entities into To-do dueDate / dueAt / location pre-fills.
 */

export type NlpEntityKind = 'datetime' | 'location' | 'url' | 'email' | 'phoneNo';

export interface ExtractedNlpEntity {
  type: NlpEntityKind;
  text: string;
  charOffset: number;
  isoDate?: string;
  isoDateTime?: string;
  hasTime?: boolean;
  normalized?: string;
}

export interface TodoEntityPrefill {
  dueDate: string;
  dueAt: string;
  location: string;
  urls: string[];
  emails: string[];
  phones: string[];
  entities: ExtractedNlpEntity[];
  source: 'native_nlp' | 'fallback';
}

function pad2(value: number): string {
  return String(Math.floor(value)).padStart(2, '0');
}

function formatYmd(date: Date): string {
  return String(date.getFullYear()) + '-' + pad2(date.getMonth() + 1) + '-' + pad2(date.getDate());
}

function formatLocalIsoDateTime(date: Date): string {
  const offset = -date.getTimezoneOffset();
  const sign = offset >= 0 ? '+' : '-';
  const absOffset = Math.abs(offset);
  const oh = pad2(Math.floor(absOffset / 60));
  const om = pad2(absOffset % 60);
  return formatYmd(date) + 'T' + pad2(date.getHours()) + ':' + pad2(date.getMinutes()) + ':00' + sign + oh + ':' + om;
}

function parseTimeOfDay(raw: string): { hour: number; minute: number } | undefined {
  // Match 12h/24h English and CJK time-of-day expressions (e.g. 14:30, 3pm, 3:15 pm, half-past).
  const zh = raw.match(/(上午|早上|清晨|中午|下午|傍晚|晚上)?\s*(\d{1,2})\s*[点點時时]\s*(半|(\d{1,2})\s*[分]?)?/); // i18n-ignore
  if (zh) {
    let hour = Number(zh[2]);
    const period = zh[1] || '';
    const min = zh[3] === '半' ? 30 : (zh[4] ? Number(zh[4]) : 0); // i18n-ignore
    if ((period === '下午' || period === '傍晚' || period === '晚上') && hour >= 1 && hour <= 11) { // i18n-ignore
      hour += 12;
    } else if (period === '中午' && hour >= 1 && hour <= 5) { // i18n-ignore
      hour += 12;
    }
    if (hour >= 0 && hour <= 23 && min >= 0 && min <= 59) {
      return { hour: hour, minute: min };
    }
  }
  const ampm = raw.match(/\b(\d{1,2})(?::(\d{2}))?\s*(am|pm)\b/i);
  if (ampm) {
    let hour = Number(ampm[1]);
    const min = ampm[2] ? Number(ampm[2]) : 0;
    const suffix = ampm[3].toLowerCase();
    if (suffix === 'pm' && hour < 12) hour += 12;
    if (suffix === 'am' && hour === 12) hour = 0;
    if (hour >= 0 && hour <= 23 && min >= 0 && min <= 59) {
      return { hour: hour, minute: min };
    }
  }
  const hm = raw.match(/\b([01]?\d|2[0-3]):([0-5]\d)\b/);
  if (hm) {
    return { hour: Number(hm[1]), minute: Number(hm[2]) };
  }
  return undefined;
}

function nextWeekdayDate(base: Date, targetWeekday: number, forceNextWeek: boolean): Date {
  const current = base.getDay(); // 0=Sun..6=Sat
  let diff = (targetWeekday - current + 7) % 7;
  if (diff === 0 || forceNextWeek) {
    diff = diff === 0 ? 7 : diff + (forceNextWeek && targetWeekday > current ? 7 : 0);
  }
  return new Date(base.getFullYear(), base.getMonth(), base.getDate() + diff);
}

export function extractFallbackDateTime(text: string, referenceMs: number = Date.now()): ExtractedNlpEntity | undefined {
  const ref = new Date(Number.isFinite(referenceMs) ? referenceMs : Date.now());

  // 1. Relative hours/minutes (English "in N hours/minutes" and CJK equivalents)
  const relEn = text.match(/\bin\s+(\d{1,2})\s*(hour|hours|hr|hrs|minute|minutes|min|mins)\b/i);
  if (relEn) {
    const qty = Number(relEn[1]);
    const unit = relEn[2].toLowerCase();
    const deltaMs = unit.startsWith('h') ? qty * 3600000 : qty * 60000;
    const target = new Date(ref.getTime() + deltaMs);
    return {
      type: 'datetime',
      text: relEn[0],
      charOffset: relEn.index || 0,
      isoDate: formatYmd(target),
      isoDateTime: formatLocalIsoDateTime(target),
      hasTime: true
    };
  }
  const relZh = text.match(/(\d{1,2})\s*(?:个)?(小时|分钟)后/); // i18n-ignore
  if (relZh) {
    const qty = Number(relZh[1]);
    const deltaMs = relZh[2] === '小时' ? qty * 3600000 : qty * 60000; // i18n-ignore
    const target = new Date(ref.getTime() + deltaMs);
    return {
      type: 'datetime',
      text: relZh[0],
      charOffset: relZh.index || 0,
      isoDate: formatYmd(target),
      isoDateTime: formatLocalIsoDateTime(target),
      hasTime: true
    };
  }

  // 2. Explicit ISO / YYYY-MM-DD (optional time)
  const ymdMatch = text.match(/\b(20\d{2})[-/.](1[0-2]|0?[1-9])[-/.](3[01]|[12]\d|0?[1-9])(?:[T\s]+([01]?\d|2[0-3]):([0-5]\d))?/);
  if (ymdMatch) {
    const y = Number(ymdMatch[1]);
    const m = Number(ymdMatch[2]) - 1;
    const d = Number(ymdMatch[3]);
    const hasTime = ymdMatch[4] !== undefined;
    const target = hasTime ? new Date(y, m, d, Number(ymdMatch[4]), Number(ymdMatch[5]), 0) : new Date(y, m, d);
    return {
      type: 'datetime',
      text: ymdMatch[0],
      charOffset: ymdMatch.index || 0,
      isoDate: formatYmd(target),
      isoDateTime: hasTime ? formatLocalIsoDateTime(target) : undefined,
      hasTime: hasTime
    };
  }

  // 3. CJK Month-Day expressions with optional time-of-day
  const mdZh = text.match(/(1[0-2]|0?[1-9])月(3[01]|[12]\d|0?[1-9])[日号](?:\s*(?:上午|早上|中午|下午|晚上)?\s*\d{1,2}(?:[:点點時时]\d{0,2}[分]?|点半)?)?/); // i18n-ignore
  if (mdZh) {
    const month = Number(mdZh[1]) - 1;
    const day = Number(mdZh[2]);
    let year = ref.getFullYear();
    const candidate = new Date(year, month, day);
    if (candidate.getTime() < new Date(ref.getFullYear(), ref.getMonth(), ref.getDate()).getTime() - 86400000) {
      year += 1;
    }
    const tod = parseTimeOfDay(mdZh[0]);
    const target = tod ? new Date(year, month, day, tod.hour, tod.minute, 0) : new Date(year, month, day);
    return {
      type: 'datetime',
      text: mdZh[0].trim(),
      charOffset: mdZh.index || 0,
      isoDate: formatYmd(target),
      isoDateTime: tod ? formatLocalIsoDateTime(target) : undefined,
      hasTime: !!tod
    };
  }

  // 4. Relative day keywords (English and CJK today/tomorrow/day-after-tomorrow) + optional time
  const dayMatch = text.match(
    /(today|tomorrow|day after tomorrow|今天|明天|后天|後天|今日|明日|明後日)(?:(?:\s*(?:at|@)?\s*)((?:上午|早上|清晨|中午|下午|傍晚|晚上)?\s*\d{1,2}(?::\d{2}\s*(?:am|pm)?|\s*(?:am|pm)|[点點時时](?:半|\d{1,2}分?)?)))?/i // i18n-ignore
  );
  if (dayMatch) {
    const token = dayMatch[1].toLowerCase();
    let offsetDays = 0;
    if (token === 'tomorrow' || token === '明天' || token === '明日') offsetDays = 1; // i18n-ignore
    else if (token === 'day after tomorrow' || token === '后天' || token === '後天' || token === '明後日') offsetDays = 2; // i18n-ignore
    const base = new Date(ref.getFullYear(), ref.getMonth(), ref.getDate() + offsetDays);
    const tod = parseTimeOfDay(dayMatch[2] || text.slice((dayMatch.index || 0) + dayMatch[1].length, (dayMatch.index || 0) + dayMatch[0].length + 14));
    const target = tod ? new Date(base.getFullYear(), base.getMonth(), base.getDate(), tod.hour, tod.minute, 0) : base;
    return {
      type: 'datetime',
      text: dayMatch[0].trim(),
      charOffset: dayMatch.index || 0,
      isoDate: formatYmd(target),
      isoDateTime: tod ? formatLocalIsoDateTime(target) : undefined,
      hasTime: !!tod
    };
  }

  // 5. Weekdays (English and CJK weekday references with optional time)
  const zhWeek = text.match(/(下?)(?:周|星期|礼拜)([一二三四五六日天])(?:\s*(?:上午|早上|中午|下午|晚上)?\s*\d{1,2}(?:[:点點時时]\d{0,2}[分]?|点半)?)?/); // i18n-ignore
  if (zhWeek) {
    const map: Record<string, number> = { '日': 0, '天': 0, '一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6 }; // i18n-ignore
    const weekday = map[zhWeek[2]];
    const base = nextWeekdayDate(ref, weekday, zhWeek[1] === '下'); // i18n-ignore
    const tod = parseTimeOfDay(zhWeek[0]);
    const target = tod ? new Date(base.getFullYear(), base.getMonth(), base.getDate(), tod.hour, tod.minute, 0) : base;
    return {
      type: 'datetime',
      text: zhWeek[0].trim(),
      charOffset: zhWeek.index || 0,
      isoDate: formatYmd(target),
      isoDateTime: tod ? formatLocalIsoDateTime(target) : undefined,
      hasTime: !!tod
    };
  }

  const enWeek = text.match(/\b(next\s+)?(monday|tuesday|wednesday|thursday|friday|saturday|sunday)(?:\s+(?:at\s+)?(\d{1,2}(?::\d{2})?\s*(?:am|pm)?))?/i);
  if (enWeek) {
    const map: Record<string, number> = {
      sunday: 0, monday: 1, tuesday: 2, wednesday: 3, thursday: 4, friday: 5, saturday: 6
    };
    const weekday = map[enWeek[2].toLowerCase()];
    const base = nextWeekdayDate(ref, weekday, !!enWeek[1]);
    const tod = enWeek[3] ? parseTimeOfDay(enWeek[3]) : undefined;
    const target = tod ? new Date(base.getFullYear(), base.getMonth(), base.getDate(), tod.hour, tod.minute, 0) : base;
    return {
      type: 'datetime',
      text: enWeek[0].trim(),
      charOffset: enWeek.index || 0,
      isoDate: formatYmd(target),
      isoDateTime: tod ? formatLocalIsoDateTime(target) : undefined,
      hasTime: !!tod
    };
  }

  // 6. Standalone clock time (e.g. "at 15:30" or CJK time-of-day)
  const standaloneTod = parseTimeOfDay(text);
  if (standaloneTod) {
    let target = new Date(ref.getFullYear(), ref.getMonth(), ref.getDate(), standaloneTod.hour, standaloneTod.minute, 0);
    if (target.getTime() < ref.getTime()) {
      target = new Date(ref.getFullYear(), ref.getMonth(), ref.getDate() + 1, standaloneTod.hour, standaloneTod.minute, 0);
    }
    return {
      type: 'datetime',
      text: pad2(standaloneTod.hour) + ':' + pad2(standaloneTod.minute),
      charOffset: 0,
      isoDate: formatYmd(target),
      isoDateTime: formatLocalIsoDateTime(target),
      hasTime: true
    };
  }

  return undefined;
}

export function extractFallbackLocation(text: string): ExtractedNlpEntity | undefined {
  // Match CJK location preposition phrase bounded by punctuation or action verbs
  const zh = text.match(/(?:在|去|到)\s*([^\s,，。；;！!？?]{2,24}?)(?=(?:开会|吃饭|见面|讨论|汇报|喝咖啡|取|买|办|处理|，|,|。|$|\s))/); // i18n-ignore
  if (zh && zh[1] && !/^(今天|明天|后天|下午|上午|晚上|这里|那里)$/.test(zh[1])) { // i18n-ignore
    return {
      type: 'location',
      text: zh[1].trim(),
      charOffset: (zh.index || 0) + 1,
      normalized: zh[1].trim()
    };
  }
  // Match English "at <Place>" / "in <Place>" (capitalized proper phrase or room/office/cafe)
  const en = text.match(/\b(?:at|in)\s+([A-Z][A-Za-z0-9'&-]+(?:\s+[A-Z0-9][A-Za-z0-9'&-]+){0,3})/);
  if (en && en[1] && !/^(Monday|Tuesday|Wednesday|Thursday|Friday|Saturday|Sunday|January|February|March|April|May|June|July|August|September|October|November|December)$/i.test(en[1])) {
    return {
      type: 'location',
      text: en[1].trim(),
      charOffset: (en.index || 0) + 3,
      normalized: en[1].trim()
    };
  }
  return undefined;
}

export function extractFallbackEntities(text: string, referenceMs: number = Date.now()): ExtractedNlpEntity[] {
  const input = (text || '').trim();
  if (!input) return [];
  const entities: ExtractedNlpEntity[] = [];

  const dt = extractFallbackDateTime(input, referenceMs);
  if (dt) entities.push(dt);

  const loc = extractFallbackLocation(input);
  if (loc) entities.push(loc);

  // URLs
  const urlRegex = /https?:\/\/[^\s<>"')\]，。；]+/gi;
  let match: RegExpExecArray | null = urlRegex.exec(input);
  while (match !== null) {
    entities.push({ type: 'url', text: match[0], charOffset: match.index, normalized: match[0] });
    match = urlRegex.exec(input);
  }

  // Emails
  const emailRegex = /\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b/g;
  match = emailRegex.exec(input);
  while (match !== null) {
    entities.push({ type: 'email', text: match[0], charOffset: match.index, normalized: match[0] });
    match = emailRegex.exec(input);
  }

  // Phone numbers (excluding YYYY-MM-DD patterns)
  const phoneRegex = /(?<!\d)(?:\+?\d{1,3}[\s-]?)?(?:\(?\d{3}\)?[\s-]?)\d{3,4}[\s-]?\d{4}(?!\d)/g;
  match = phoneRegex.exec(input);
  while (match !== null) {
    const val = match[0].trim();
    if (!/^\d{4}-\d{2}-\d{2}$/.test(val)) {
      entities.push({ type: 'phoneNo', text: val, charOffset: match.index, normalized: val });
    }
    match = phoneRegex.exec(input);
  }

  return entities;
}

export function buildTodoPrefillFromEntities(
  entities: ExtractedNlpEntity[],
  source: 'native_nlp' | 'fallback'
): TodoEntityPrefill {
  let dueDate = '';
  let dueAt = '';
  let location = '';
  const urls: string[] = [];
  const emails: string[] = [];
  const phones: string[] = [];

  for (const entity of entities) {
    if (entity.type === 'datetime' && !dueDate && !dueAt) {
      if (entity.hasTime && entity.isoDateTime) {
        dueAt = entity.isoDateTime;
        dueDate = entity.isoDate || entity.isoDateTime.slice(0, 10);
      } else if (entity.isoDate) {
        dueDate = entity.isoDate;
      }
    } else if (entity.type === 'location' && !location) {
      location = (entity.normalized || entity.text).trim();
    } else if (entity.type === 'url' && !urls.includes(entity.text)) {
      urls.push(entity.text);
    } else if (entity.type === 'email' && !emails.includes(entity.text)) {
      emails.push(entity.text);
    } else if (entity.type === 'phoneNo' && !phones.includes(entity.text)) {
      phones.push(entity.text);
    }
  }

  return {
    dueDate: dueDate,
    dueAt: dueAt,
    location: location,
    urls: urls,
    emails: emails,
    phones: phones,
    entities: entities,
    source: source
  };
}
