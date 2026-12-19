/**
 * Pure TypeScript Chinese Lunar Calendar & 24 Solar Terms engine (GB/T 33661-2017, 1900–2100).
 * Zero ArkUI imports, ArkTS strict compatible.
 */

export const LUNAR_MIN_YEAR = 1900;
export const LUNAR_MAX_YEAR = 2100;
export const LUNAR_CACHE_LIMIT = 2048;

export type LunarCellLabelKind = 'festival' | 'solarTerm' | 'month' | 'day';

export interface SolarTermEntry {
  readonly index: number;
  readonly name: string;
  readonly year: number;
  readonly month: number;
  readonly day: number;
  readonly hour: number;
  readonly minute: number;
  readonly second: number;
  readonly dateKey: string;
}

export interface LunarDate {
  readonly year: number;
  readonly month: number;
  readonly day: number;
  readonly lunarYear: number;
  readonly lunarMonth: number;
  readonly lunarDay: number;
  readonly isLeap: boolean;
  readonly monthName: string;
  readonly dayName: string;
  readonly ganZhiYear: string;
  readonly zodiac: string;
  readonly solarTerm: string;
  readonly festival: string;
  readonly solarHoliday: string;
  readonly isStatutoryHoliday: boolean;
}

export interface LunarCellLabel {
  readonly text: string;
  readonly kind: LunarCellLabelKind;
  readonly isStatutoryHoliday: boolean;
}

/**
 * Packed 1900–2100 lunar year table compliant with GB/T 33661-2017 (1900-01-31 -> 2100-12-31).
 * Bits 0..3: leap month (1..12, 0 if none)
 * Bits 4..15: 30-day mask for months 1..12 (0x8000 >> (month - 1))
 * Bit 16: 1 if leap month has 30 days, 0 if 29 days
 */
const LUNAR_INFO: readonly number[] = [
  0x04bd8, 0x04ae0, 0x0a570, 0x054d5, 0x0d260, 0x0d950, 0x16554, 0x056a0, 0x09ad0, 0x055d2,
  0x04ae0, 0x0a5b6, 0x0a4d0, 0x0d250, 0x1d295, 0x0b550, 0x056a0, 0x0ada2, 0x095b0, 0x14977,
  0x049b0, 0x0a4b0, 0x0b4b5, 0x06a50, 0x06d40, 0x1ab54, 0x02b60, 0x09570, 0x052f2, 0x04970,
  0x06566, 0x0d4a0, 0x0ea50, 0x16a95, 0x05ad0, 0x02b60, 0x186e3, 0x092e0, 0x1c8d7, 0x0c950,
  0x0d4a0, 0x1d8a6, 0x0b550, 0x056a0, 0x1a5b4, 0x025d0, 0x092d0, 0x0d2b2, 0x0a950, 0x0b557,
  0x06ca0, 0x0b550, 0x15355, 0x04da0, 0x0a5b0, 0x14573, 0x052b0, 0x0a9a8, 0x0e950, 0x06aa0,
  0x0aea6, 0x0ab50, 0x04b60, 0x0aae4, 0x0a570, 0x05260, 0x0f263, 0x0d950, 0x05b57, 0x056a0,
  0x096d0, 0x04dd5, 0x04ad0, 0x0a4d0, 0x0d4d4, 0x0d250, 0x0d558, 0x0b540, 0x0b6a0, 0x195a6,
  0x095b0, 0x049b0, 0x0a974, 0x0a4b0, 0x0b27a, 0x06a50, 0x06d40, 0x0af46, 0x0ab60, 0x09570,
  0x04af5, 0x04970, 0x064b0, 0x074a3, 0x0ea50, 0x06b58, 0x05ac0, 0x0ab60, 0x096d5, 0x092e0,
  0x0c960, 0x0d954, 0x0d4a0, 0x0da50, 0x07552, 0x056a0, 0x0abb7, 0x025d0, 0x092d0, 0x0cab5,
  0x0a950, 0x0b4a0, 0x0baa4, 0x0ad50, 0x055d9, 0x04ba0, 0x0a5b0, 0x15176, 0x052b0, 0x0a930,
  0x07954, 0x06aa0, 0x0ad50, 0x05b52, 0x04b60, 0x0a6e6, 0x0a4e0, 0x0d260, 0x0ea65, 0x0d530,
  0x05aa0, 0x076a3, 0x096d0, 0x04afb, 0x04ad0, 0x0a4d0, 0x1d0b6, 0x0d250, 0x0d520, 0x0dd45,
  0x0b5a0, 0x056d0, 0x055b2, 0x049b0, 0x0a577, 0x0a4b0, 0x0aa50, 0x1b255, 0x06d20, 0x0ada0,
  0x14b63, 0x09370, 0x049f8, 0x04970, 0x064b0, 0x168a6, 0x0ea50, 0x06aa0, 0x1a6c4, 0x0aae0,
  0x092e0, 0x0d2e3, 0x0c960, 0x0d557, 0x0d4a0, 0x0da50, 0x05d55, 0x056a0, 0x0a6d0, 0x055d4,
  0x052d0, 0x0a9b8, 0x0a950, 0x0b4a0, 0x0b6a6, 0x0ad50, 0x055a0, 0x0aba4, 0x0a5b0, 0x052b0,
  0x0b273, 0x06930, 0x07337, 0x06aa0, 0x0ad50, 0x14b55, 0x04b60, 0x0a570, 0x054e4, 0x0d160,
  0x0e968, 0x0d520, 0x0daa0, 0x16aa6, 0x056d0, 0x04ae0, 0x0a9d4, 0x0a2d0, 0x0d150, 0x0f252,
  0x0d520
];

const HEAVENLY_STEMS: readonly string[] = ['甲', '乙', '丙', '丁', '戊', '己', '庚', '辛', '壬', '癸'];
const EARTHLY_BRANCHES: readonly string[] = ['子', '丑', '寅', '卯', '辰', '巳', '午', '未', '申', '酉', '戌', '亥'];
const ZODIACS: readonly string[] = ['鼠', '牛', '虎', '兔', '龙', '蛇', '马', '羊', '猴', '鸡', '狗', '猪'];
const LUNAR_MONTH_NAMES: readonly string[] = ['正月', '二月', '三月', '四月', '五月', '六月', '七月', '八月', '九月', '十月', '冬月', '腊月'];
const LUNAR_DAY_PREFIX: readonly string[] = ['初', '十', '廿', '三十'];
const LUNAR_DAY_DIGITS: readonly string[] = ['日', '一', '二', '三', '四', '五', '六', '七', '八', '九', '十'];

const SOLAR_TERM_NAMES: readonly string[] = [
  '小寒', '大寒', '立春', '雨水', '惊蛰', '春分',
  '清明', '谷雨', '立夏', '小满', '芒种', '夏至',
  '小暑', '大暑', '立秋', '处暑', '白露', '秋分',
  '寒露', '霜降', '立冬', '小雪', '大雪', '冬至'
];

// VSOP87D Earth heliocentric longitude leading terms (A, B, C triplets, scaled by 1e8 rad).
const VSOP_L0: readonly number[] = [
  175347046, 0, 0, 3341656, 4.6692568, 6283.07585, 34894, 4.6261, 12566.1517,
  3497, 2.7441, 5753.3849, 3418, 2.8289, 3.5231, 3136, 3.6277, 77713.7715,
  2676, 4.4181, 7860.4194, 2343, 6.1352, 3930.2097, 1324, 0.7425, 11506.7698,
  1273, 2.0371, 529.691, 1199, 1.1096, 1577.3435, 990, 5.233, 5884.927,
  902, 2.045, 26.298, 857, 3.508, 398.149, 780, 1.179, 5223.694,
  753, 2.533, 5507.553, 505, 4.583, 18849.228, 492, 4.205, 775.523,
  357, 2.92, 0.067, 317, 5.849, 11790.629, 284, 1.899, 796.298,
  271, 0.315, 10977.079, 243, 0.345, 5486.778, 206, 4.806, 2544.314,
  205, 1.869, 5573.143, 202, 2.458, 6069.777, 156, 0.833, 213.299,
  132, 3.411, 2942.463, 126, 1.083, 20.775, 115, 0.645, 0.98,
  103, 0.636, 4694.003, 102, 0.976, 15720.839, 102, 4.267, 7.114,
  99, 6.21, 2146.17, 98, 0.68, 155.42, 86, 5.98, 161000.69,
  85, 1.3, 6275.96, 85, 3.67, 71430.7, 80, 1.81, 17260.15,
  79, 3.04, 12036.46, 75, 1.76, 5088.63, 74, 3.5, 3154.69,
  74, 4.68, 801.82, 70, 0.83, 9437.76, 62, 3.98, 8827.39,
  61, 1.82, 7084.9, 57, 2.78, 6286.6, 56, 4.39, 14143.5,
  56, 3.47, 6279.55, 52, 0.19, 12139.55, 52, 1.33, 1748.02,
  51, 0.28, 5856.48, 49, 0.49, 1194.45, 41, 5.37, 8429.24,
  41, 2.4, 19651.05, 39, 6.17, 10447.39, 37, 6.04, 10213.29,
  37, 2.57, 1059.38, 36, 1.71, 2352.87, 36, 1.78, 6812.77,
  33, 0.59, 17789.85, 30, 0.44, 83996.85, 30, 2.74, 1349.87,
  25, 3.16, 4690.48
];

const VSOP_L1: readonly number[] = [
  628331966747, 0, 0, 206059, 2.678235, 6283.07585, 4303, 2.6351, 12566.1517,
  425, 1.59, 3.523, 119, 5.796, 26.298, 109, 2.966, 1577.344,
  93, 2.59, 18849.23, 72, 1.14, 529.69, 68, 1.87, 398.15,
  67, 4.41, 5507.55, 59, 2.89, 5223.69, 56, 2.17, 155.42,
  45, 0.4, 796.3, 36, 0.47, 775.52, 29, 2.65, 7.11,
  21, 5.34, 0.98, 19, 1.85, 5486.78, 19, 4.97, 213.3,
  17, 2.99, 6275.96, 16, 0.03, 2544.31, 16, 1.43, 2146.17,
  15, 1.21, 10977.08, 12, 2.83, 1748.02, 12, 3.26, 5088.63,
  12, 5.27, 1194.45, 12, 2.08, 4694, 11, 0.77, 553.57,
  10, 1.3, 6286.6, 10, 4.24, 1349.87, 9, 2.7, 242.73,
  9, 5.64, 951.72, 8, 5.3, 2352.87, 6, 2.65, 9437.76, 6, 4.67, 4690.48
];

const VSOP_L2: readonly number[] = [
  52919, 0, 0, 8720, 1.0721, 6283.0758, 309, 0.867, 12566.152,
  27, 0.05, 3.52, 16, 5.19, 26.3, 16, 3.68, 155.42,
  10, 0.76, 18849.23, 9, 2.06, 77713.77, 7, 0.83, 775.52,
  5, 4.66, 1577.34, 4, 1.03, 7.11, 4, 3.44, 5573.14,
  3, 5.14, 796.3, 3, 6.05, 5507.55, 3, 1.19, 242.73,
  3, 6.12, 529.69, 3, 0.31, 398.15, 3, 2.28, 553.57,
  2, 4.38, 5223.69, 2, 3.75, 0.98
];

const VSOP_L3: readonly number[] = [
  289, 5.844, 6283.076, 35, 0, 0, 17, 5.49, 12566.15,
  3, 5.2, 155.42, 1, 4.72, 3.52, 1, 5.3, 18849.23, 1, 5.97, 242.73
];

const VSOP_L4: readonly number[] = [114, 3.142, 0, 8, 4.13, 6283.08, 1, 3.84, 12566.15];
const VSOP_L5: readonly number[] = [1, 3.14, 0];

const BASE_UTC_DAYS = Math.floor(Date.UTC(1900, 0, 31) / 86400000);
const MAX_UTC_DAYS = Math.floor(Date.UTC(2100, 11, 31) / 86400000);

const solarTermCache: Map<number, readonly SolarTermEntry[]> = new Map();
const solarTermDayCache: Map<number, Map<string, string>> = new Map();
const lunarDateCache: Map<string, LunarDate> = new Map();

export function isChineseLunarLocale(locale: string): boolean {
  return typeof locale === 'string' && /^zh(?:[-_]|$)/i.test(locale.trim());
}

function isValidLunarYear(year: number): boolean {
  return Number.isInteger(year) && year >= LUNAR_MIN_YEAR && year <= LUNAR_MAX_YEAR;
}

export function lunarLeapMonth(year: number): number {
  if (!isValidLunarYear(year)) return 0;
  return LUNAR_INFO[year - LUNAR_MIN_YEAR] & 0x0f;
}

export function lunarLeapDays(year: number): number {
  const leap = lunarLeapMonth(year);
  if (leap === 0) return 0;
  return (LUNAR_INFO[year - LUNAR_MIN_YEAR] & 0x10000) !== 0 ? 30 : 29;
}

export function lunarMonthDays(year: number, month: number): number {
  if (!isValidLunarYear(year) || !Number.isInteger(month) || month < 1 || month > 12) return 0;
  return (LUNAR_INFO[year - LUNAR_MIN_YEAR] & (0x8000 >> (month - 1))) !== 0 ? 30 : 29;
}

export function lunarYearDays(year: number): number {
  if (!isValidLunarYear(year)) return 0;
  const info = LUNAR_INFO[year - LUNAR_MIN_YEAR];
  let sum = 348; // 12 * 29
  for (let i = 0x8000; i > 0x08; i >>= 1) {
    if ((info & i) !== 0) sum++;
  }
  return sum + lunarLeapDays(year);
}

export function formatGanZhiYear(lunarYear: number): string {
  if (!Number.isFinite(lunarYear)) return '';
  const y = Math.trunc(lunarYear);
  const stem = HEAVENLY_STEMS[((y - 4) % 10 + 10) % 10];
  const branch = EARTHLY_BRANCHES[((y - 4) % 12 + 12) % 12];
  return stem + branch + '年';
}

export function formatZodiac(lunarYear: number): string {
  if (!Number.isFinite(lunarYear)) return '';
  const y = Math.trunc(lunarYear);
  return ZODIACS[((y - 4) % 12 + 12) % 12];
}

function formatMonthName(month: number, isLeap: boolean): string {
  const base = LUNAR_MONTH_NAMES[month - 1] || '';
  return isLeap ? '闰' + base : base;
}

function formatDayName(day: number): string {
  if (day === 10) return '初十';
  if (day === 20) return '二十';
  if (day === 30) return '三十';
  const tens = Math.floor(day / 10);
  const ones = day % 10;
  return LUNAR_DAY_PREFIX[tens] + LUNAR_DAY_DIGITS[ones];
}

function vsopSum(terms: readonly number[], tau: number): number {
  let sum = 0;
  for (let i = 0; i < terms.length; i += 3) {
    sum += terms[i] * Math.cos(terms[i + 1] + terms[i + 2] * tau);
  }
  return sum;
}

function toRad(deg: number): number {
  return (deg * Math.PI) / 180.0;
}

function mod360(deg: number): number {
  return ((deg % 360.0) + 360.0) % 360.0;
}

/** Apparent solar geocentric ecliptic longitude (deg) using VSOP87D + Meeus Ch. 22 nutation & aberration. */
function apparentSolarLongitudeDeg(jdTt: number): number {
  const tau = (jdTt - 2451545.0) / 365250.0;
  const T = tau * 10.0;
  const l0 = vsopSum(VSOP_L0, tau);
  const l1 = vsopSum(VSOP_L1, tau);
  const l2 = vsopSum(VSOP_L2, tau);
  const l3 = vsopSum(VSOP_L3, tau);
  const l4 = vsopSum(VSOP_L4, tau);
  const l5 = vsopSum(VSOP_L5, tau);
  const lRad = (l0 + tau * (l1 + tau * (l2 + tau * (l3 + tau * (l4 + tau * l5))))) / 1e8;
  const theta = mod360((lRad * 180.0) / Math.PI + 180.0);
  const thetaFk5 = theta - 0.09033 / 3600.0;

  // Meeus Ch. 22 nutation in longitude
  const omega = 125.04452 - 1934.136261 * T + 0.0020708 * T * T + (T * T * T) / 450000.0;
  const lm = 218.3164477 + 481267.88123421 * T;
  const ls = 280.4665 + 36000.7698 * T;
  const ms = 357.52772 + 35999.05029 * T;
  const dpsi =
    (-17.20 - 0.01742 * T) * Math.sin(toRad(omega)) -
    1.32 * Math.sin(toRad(2 * ls)) -
    0.23 * Math.sin(toRad(2 * lm)) +
    0.21 * Math.sin(toRad(2 * omega)) +
    0.14 * Math.sin(toRad(ms));

  // Aberration (-20.4898" / R)
  const r = 1.00014 - 0.01671 * Math.cos(toRad(ms)) - 0.00014 * Math.cos(toRad(2 * ms));
  const aberr = -20.4898 / r;
  return mod360(thetaFk5 + (dpsi + aberr) / 3600.0);
}

/** Espenak & Meeus polynomial for ΔT = TT - UT (in days). */
function deltaTDays(jd: number): number {
  const y = 2000.0 + (jd - 2451545.0) / 365.25;
  let dt = 0;
  if (y < 1920) {
    const t = y - 1900;
    dt = -2.79 + 1.494119 * t - 0.0598939 * t * t + 0.0061966 * t * t * t - 0.000197 * t * t * t * t;
  } else if (y < 1941) {
    const t = y - 1920;
    dt = 21.20 + 0.84493 * t - 0.076100 * t * t + 0.0020936 * t * t * t;
  } else if (y < 1961) {
    const t = y - 1950;
    dt = 29.07 + 0.407 * t - (t * t) / 233.0 + (t * t * t) / 2547.0;
  } else if (y < 1986) {
    const t = y - 1975;
    dt = 45.45 + 1.067 * t - (t * t) / 260.0 - (t * t * t) / 718.0;
  } else if (y < 2005) {
    const t = y - 2000;
    dt =
      63.86 +
      0.3345 * t -
      0.060374 * t * t +
      0.0017275 * t * t * t +
      0.000651814 * t * t * t * t +
      0.00002373599 * t * t * t * t * t;
  } else if (y < 2050) {
    const t = y - 2000;
    dt = 62.92 + 0.32217 * t + 0.005589 * t * t;
  } else {
    const u = (y - 1820) / 100.0;
    dt = -20 + 32 * u * u - 0.5628 * (2150 - y);
  }
  return dt / 86400.0;
}

function jdFromUtc(year: number, month: number, day: number, hour: number = 0): number {
  let y = year;
  let m = month;
  if (m <= 2) {
    y -= 1;
    m += 12;
  }
  const a = Math.floor(y / 100);
  const b = 2 - a + Math.floor(a / 4);
  return Math.floor(365.25 * (y + 4716)) + Math.floor(30.6001 * (m + 1)) + day + hour / 24.0 + b - 1524.5;
}

interface CstDateTime {
  readonly year: number;
  readonly month: number;
  readonly day: number;
  readonly hour: number;
  readonly minute: number;
  readonly second: number;
}

function calendarFromJd(jd: number): CstDateTime {
  const shifted = jd + 0.5;
  const z = Math.floor(shifted);
  const f = shifted - z;
  let a = z;
  if (z >= 2299161) {
    const alpha = Math.floor((z - 1867216.25) / 36524.25);
    a = z + 1 + alpha - Math.floor(alpha / 4);
  }
  const b = a + 1524;
  const c = Math.floor((b - 122.1) / 365.25);
  const d = Math.floor(365.25 * c);
  const e = Math.floor((b - d) / 30.6001);
  const dayVal = b - d - Math.floor(30.6001 * e) + f;
  const month = e < 14 ? e - 1 : e - 13;
  const year = month > 2 ? c - 4716 : c - 4715;
  const day = Math.floor(dayVal);
  const totalSec = Math.round((dayVal - day) * 86400);
  const clampedSec = Math.max(0, Math.min(86399, totalSec));
  const hour = Math.floor(clampedSec / 3600);
  const minute = Math.floor((clampedSec % 3600) / 60);
  const second = clampedSec % 60;
  return { year, month, day, hour, minute, second };
}

function pad2(n: number): string {
  return n < 10 ? '0' + String(n) : String(n);
}

function dateKeyOf(year: number, month: number, day: number): string {
  return String(year) + '-' + pad2(month) + '-' + pad2(day);
}

function computeSolarTermsForYear(year: number): readonly SolarTermEntry[] {
  const entries: SolarTermEntry[] = [];
  const baseJd = jdFromUtc(year, 1, 5, 12);
  for (let i = 0; i < 24; i++) {
    const targetDeg = (285 + i * 15) % 360;
    let jdTt = baseJd + i * 15.218425;
    for (let iter = 0; iter < 8; iter++) {
      const lon = apparentSolarLongitudeDeg(jdTt);
      const diff = (((targetDeg - lon + 540.0) % 360.0) + 360.0) % 360.0 - 180.0;
      const eps = 0.001;
      const dLon =
        ((((apparentSolarLongitudeDeg(jdTt + eps) - apparentSolarLongitudeDeg(jdTt - eps) + 540.0) % 360.0) + 360.0) % 360.0 - 180.0) /
        (2 * eps);
      const step = diff / dLon;
      jdTt += step;
      if (Math.abs(step) < 1e-8) break;
    }
    const jdCst = jdTt - deltaTDays(jdTt) + 8.0 / 24.0;
    const dt = calendarFromJd(jdCst);
    entries.push({
      index: i,
      name: SOLAR_TERM_NAMES[i],
      year: dt.year,
      month: dt.month,
      day: dt.day,
      hour: dt.hour,
      minute: dt.minute,
      second: dt.second,
      dateKey: dateKeyOf(dt.year, dt.month, dt.day)
    });
  }
  return entries;
}

export function getYearSolarTerms(year: number): readonly SolarTermEntry[] {
  if (!Number.isInteger(year) || year < LUNAR_MIN_YEAR || year > LUNAR_MAX_YEAR) return [];
  const cached = solarTermCache.get(year);
  if (cached) return cached;
  const computed = computeSolarTermsForYear(year);
  if (solarTermCache.size >= 256) {
    const oldestKey = solarTermCache.keys().next().value;
    if (oldestKey !== undefined) {
      solarTermCache.delete(oldestKey);
      solarTermDayCache.delete(oldestKey);
    }
  }
  solarTermCache.set(year, computed);
  const byDay: Map<string, string> = new Map();
  for (let i = 0; i < computed.length; i++) {
    byDay.set(computed[i].dateKey, computed[i].name);
  }
  solarTermDayCache.set(year, byDay);
  return computed;
}

export function getSolarTerm(year: number, month: number, day: number): string | undefined {
  if (!Number.isInteger(year) || year < LUNAR_MIN_YEAR || year > LUNAR_MAX_YEAR) return undefined;
  if (!Number.isInteger(month) || month < 1 || month > 12 || !Number.isInteger(day) || day < 1 || day > 31) return undefined;
  getYearSolarTerms(year);
  const map = solarTermDayCache.get(year);
  return map ? map.get(dateKeyOf(year, month, day)) : undefined;
}

function traditionalFestival(lunarYear: number, lunarMonth: number, lunarDay: number, isLeap: boolean): string {
  if (isLeap) return '';
  if (lunarMonth === 1 && lunarDay === 1) return '春节';
  if (lunarMonth === 12 && lunarDay === lunarMonthDays(lunarYear, 12)) return '除夕';
  if (lunarMonth === 1 && lunarDay === 15) return '元宵';
  if (lunarMonth === 2 && lunarDay === 2) return '龙抬头';
  if (lunarMonth === 5 && lunarDay === 5) return '端午';
  if (lunarMonth === 7 && lunarDay === 7) return '七夕';
  if (lunarMonth === 7 && lunarDay === 15) return '中元';
  if (lunarMonth === 8 && lunarDay === 15) return '中秋';
  if (lunarMonth === 9 && lunarDay === 9) return '重阳';
  if (lunarMonth === 12 && lunarDay === 8) return '腊八';
  if (lunarMonth === 12 && lunarDay === 23) return '小年';
  return '';
}

function isStatutoryTraditionalFestival(festival: string): boolean {
  return festival === '春节' || festival === '除夕' || festival === '端午' || festival === '中秋';
}

interface SolarHolidayInfo {
  readonly name: string;
  readonly isStatutory: boolean;
}

function solarCnHoliday(month: number, day: number): SolarHolidayInfo | undefined {
  if (month === 1 && day === 1) return { name: '元旦', isStatutory: true };
  if (month === 3 && day === 8) return { name: '妇女节', isStatutory: false };
  if (month === 5 && day === 1) return { name: '劳动节', isStatutory: true };
  if (month === 5 && day === 4) return { name: '青年节', isStatutory: false };
  if (month === 6 && day === 1) return { name: '儿童节', isStatutory: false };
  if (month === 9 && day === 10) return { name: '教师节', isStatutory: false };
  if (month === 10 && day === 1) return { name: '国庆节', isStatutory: true };
  return undefined;
}

function isValidGregorianDate(year: number, month: number, day: number): boolean {
  if (!Number.isInteger(year) || !Number.isInteger(month) || !Number.isInteger(day)) return false;
  if (month < 1 || month > 12 || day < 1 || day > 31) return false;
  const probe = new Date(Date.UTC(year, month - 1, day));
  return probe.getUTCFullYear() === year && probe.getUTCMonth() === month - 1 && probe.getUTCDate() === day;
}

export function solarToLunar(year: number, month: number, day: number): LunarDate | undefined {
  if (!isValidGregorianDate(year, month, day)) return undefined;
  const utcDays = Math.floor(Date.UTC(year, month - 1, day) / 86400000);
  if (utcDays < BASE_UTC_DAYS || utcDays > MAX_UTC_DAYS) return undefined;

  const key = dateKeyOf(year, month, day);
  const hit = lunarDateCache.get(key);
  if (hit) return hit;

  let offset = utcDays - BASE_UTC_DAYS;
  let lunarYear = LUNAR_MIN_YEAR;
  while (lunarYear <= LUNAR_MAX_YEAR) {
    const daysInYear = lunarYearDays(lunarYear);
    if (offset < daysInYear) break;
    offset -= daysInYear;
    lunarYear++;
  }
  if (lunarYear > LUNAR_MAX_YEAR) return undefined;

  const leapMonth = lunarLeapMonth(lunarYear);
  let lunarMonth = 1;
  let isLeap = false;
  let leapDone = false;
  while (lunarMonth <= 12 || (leapMonth === 12 && !leapDone)) {
    let daysInMonth = 0;
    if (leapMonth > 0 && lunarMonth === leapMonth + 1 && !isLeap && !leapDone) {
      lunarMonth--;
      isLeap = true;
      leapDone = true;
      daysInMonth = lunarLeapDays(lunarYear);
    } else {
      daysInMonth = lunarMonthDays(lunarYear, lunarMonth);
    }
    if (offset < daysInMonth) break;
    offset -= daysInMonth;
    if (isLeap) {
      isLeap = false;
    }
    lunarMonth++;
  }

  const lunarDay = offset + 1;
  const monthName = formatMonthName(lunarMonth, isLeap);
  const dayName = formatDayName(lunarDay);
  const ganZhiYear = formatGanZhiYear(lunarYear);
  const zodiac = formatZodiac(lunarYear);
  const solarTerm = getSolarTerm(year, month, day) || '';
  const festival = traditionalFestival(lunarYear, lunarMonth, lunarDay, isLeap);
  const solarHol = solarCnHoliday(month, day);
  const solarHoliday = solarHol ? solarHol.name : '';
  const isStatutoryHoliday =
    isStatutoryTraditionalFestival(festival) ||
    solarTerm === '清明' ||
    (solarHol ? solarHol.isStatutory : false);

  const result: LunarDate = {
    year,
    month,
    day,
    lunarYear,
    lunarMonth,
    lunarDay,
    isLeap,
    monthName,
    dayName,
    ganZhiYear,
    zodiac,
    solarTerm,
    festival,
    solarHoliday,
    isStatutoryHoliday
  };

  if (lunarDateCache.size >= LUNAR_CACHE_LIMIT) {
    const oldest = lunarDateCache.keys().next().value;
    if (oldest !== undefined) lunarDateCache.delete(oldest);
  }
  lunarDateCache.set(key, result);
  return result;
}

/**
 * Cell sub-label priority:
 * statutory festival > statutory holiday > festival > solarTerm > solarHoliday > month-1st > dayName.
 * Returns undefined for non-zh* locales or out-of-range dates.
 */
export function lunarDayCellLabel(year: number, month: number, day: number, locale: string): LunarCellLabel | undefined {
  if (!isChineseLunarLocale(locale)) return undefined;
  const info = solarToLunar(year, month, day);
  if (!info) return undefined;

  if (info.festival && isStatutoryTraditionalFestival(info.festival)) {
    return { text: info.festival, kind: 'festival', isStatutoryHoliday: true };
  }
  if (info.solarTerm === '清明') {
    return { text: info.solarTerm, kind: 'solarTerm', isStatutoryHoliday: true };
  }
  const solarHol = solarCnHoliday(month, day);
  if (solarHol && solarHol.isStatutory) {
    return { text: solarHol.name, kind: 'festival', isStatutoryHoliday: true };
  }
  if (info.festival) {
    return { text: info.festival, kind: 'festival', isStatutoryHoliday: false };
  }
  if (info.solarTerm) {
    return { text: info.solarTerm, kind: 'solarTerm', isStatutoryHoliday: false };
  }
  if (info.solarHoliday) {
    return { text: info.solarHoliday, kind: 'festival', isStatutoryHoliday: false };
  }
  if (info.lunarDay === 1) {
    return { text: info.monthName, kind: 'month', isStatutoryHoliday: false };
  }
  return { text: info.dayName, kind: 'day', isStatutoryHoliday: false };
}

export function lunarFullDateLine(year: number, month: number, day: number, locale: string): string {
  if (!isChineseLunarLocale(locale)) return '';
  const info = solarToLunar(year, month, day);
  if (!info) return '';
  const base = info.ganZhiYear + info.monthName + info.dayName;
  const tag = info.festival || info.solarTerm || (info.isStatutoryHoliday ? info.solarHoliday : '');
  return tag ? base + ' · ' + tag : base;
}

export function lunarYearHeading(year: number, locale: string): string {
  if (!isChineseLunarLocale(locale) || !Number.isFinite(year)) return '';
  const y = Math.trunc(year);
  return formatGanZhiYear(y) + ' · ' + formatZodiac(y) + '年';
}
