import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { stripTypeScriptTypes } from 'node:module';

import { buildHubAddressEntries } from '../entry/src/main/ets/core/PostPairingNetwork.ts';

const testDir = dirname(fileURLToPath(import.meta.url));
const mainRoot = resolve(testDir, '../entry/src/main');
const etsRoot = resolve(mainRoot, 'ets');
const resRoot = resolve(mainRoot, 'resources');

const LOCALES = ['base', 'en_US', 'zh_CN', 'ja_JP'];

const WAVE_26_29_FILES = [
  'components/AssistantNotificationsPage.ets',
  'components/NotificationSettingsSheet.ets',
  'components/TodoCalendarDayCard.ets',
  'components/TodoKanbanBoard.ets',
  'components/CronScheduleEditor.ets',
  'components/SideSessionsViews.ets',
  'components/SecretCardsForm.ets',
  'components/PermissionDiffView.ets',
  'components/CloseoutCard.ets',
  'components/WorkflowSubagentCards.ets',
  'components/TurnReviewSheet.ets',
  'components/ComputerScreenPage.ets',
  'components/ComputerScreenPipOverlay.ets',
  'components/MachineOpsSections.ets',
  'components/StorageUsageSheet.ets',
  'components/MachineLimitSheet.ets',
  'components/VoiceBar.ets',
  'components/CallReturnPill.ets',
  'components/UrgentCallScreen.ets',
  'components/WeeklyReviewCallSheet.ets',
  'components/MapsRouteCard.ets',
  'components/ClipboardOfferBanner.ets',
  'components/BeautifulUI.ets',
  'components/OnboardingChecklist.ets',
  'components/ReadinessHomeCard.ets',
  'components/ShellNeedsYou.ets',
  'components/PersonaEmptyState.ets',
  'components/PersonaSkeleton.ets',
  'components/BatchSelectionBar.ets',
  'components/ShortcutCheatSheetHud.ets',
  'components/TokenCalendarCard.ets',
  'components/PostPairingNetworkSheet.ets',
  'components/MeetingTapesPage.ets',
  'components/ImageAnnotationEditor.ets',
  'components/FoldInspectorPanel.ets',
  'components/OfflineQueueBanner.ets',
  'pages/ShareSheetPage.ets'
];

function walkFiles(dir, exts) {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = resolve(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...walkFiles(full, exts));
    } else if (exts.some((ext) => entry.name.endsWith(ext))) {
      out.push(full);
    }
  }
  return out.sort();
}

function readEts(rel) {
  return readFileSync(resolve(etsRoot, rel), 'utf8');
}

function maskComments(src) {
  let out = '';
  let i = 0;
  while (i < src.length) {
    const ch = src[i];
    const next = src[i + 1];
    if (ch === "'" || ch === '"' || ch === '`') {
      const q = ch;
      out += ch;
      i++;
      while (i < src.length && src[i] !== q) {
        if (src[i] === '\\' && i + 1 < src.length) {
          out += src[i] + src[i + 1];
          i += 2;
          continue;
        }
        out += src[i];
        i++;
      }
      if (i < src.length) {
        out += src[i];
        i++;
      }
    } else if (ch === '/' && next === '/') {
      while (i < src.length && src[i] !== '\n') {
        out += ' ';
        i++;
      }
    } else if (ch === '/' && next === '*') {
      out += '  ';
      i += 2;
      while (i < src.length && !(src[i] === '*' && src[i + 1] === '/')) {
        out += src[i] === '\n' ? '\n' : ' ';
        i++;
      }
      if (i < src.length) {
        out += '  ';
        i += 2;
      }
    } else {
      out += ch;
      i++;
    }
  }
  return out;
}

function findMatchingDelim(src, openIdx, openCh, closeCh) {
  let depth = 0;
  let i = openIdx;
  while (i < src.length) {
    const ch = src[i];
    if (ch === "'" || ch === '"' || ch === '`') {
      const q = ch;
      i++;
      while (i < src.length && src[i] !== q) {
        if (src[i] === '\\') i++;
        i++;
      }
      i++;
      continue;
    }
    if (ch === openCh) depth++;
    else if (ch === closeCh) {
      depth--;
      if (depth === 0) return i;
    }
    i++;
  }
  return -1;
}

function isTransparentControlBlockBeforeBrace(src, boundStart, braceIdx) {
  let cursor = braceIdx - 1;
  while (cursor >= boundStart && /\s/.test(src[cursor])) cursor--;
  if (cursor < boundStart) return false;
  // Arrow function callback block (e.g. ForEach(..., (...) => { ... }))
  if (cursor >= boundStart + 1 && src[cursor - 1] === '=' && src[cursor] === '>') {
    return true;
  }
  // `else { ... }`
  if (/\belse$/.test(src.slice(Math.max(boundStart, cursor - 10), cursor + 1))) {
    return true;
  }
  // Balanced `if (...)` or `else if (...)` with arbitrary nested parentheses
  if (src[cursor] === ')') {
    let depth = 0;
    let p = cursor;
    let inStr = null;
    while (p >= boundStart) {
      const ch = src[p];
      if (inStr) {
        if (ch === inStr && src[p - 1] !== '\\') inStr = null;
        p--;
        continue;
      }
      if (ch === "'" || ch === '"' || ch === '`') {
        inStr = ch;
        p--;
        continue;
      }
      if (ch === ')') depth++;
      else if (ch === '(') {
        depth--;
        if (depth === 0) break;
      }
      p--;
    }
    if (depth === 0 && p >= boundStart) {
      const head = src.slice(Math.max(boundStart, p - 24), p).trimEnd();
      if (/\b(?:if|else\s+if)$/.test(head)) return true;
    }
  }
  return false;
}

function extractComments(src) {
  const comments = [];
  let i = 0;
  let line = 1;
  while (i < src.length) {
    const ch = src[i];
    const next = src[i + 1];
    if (ch === "'" || ch === '"' || ch === '`') {
      const q = ch;
      i++;
      while (i < src.length && src[i] !== q) {
        if (src[i] === '\\' && i + 1 < src.length) {
          if (src[i + 1] === '\n') line++;
          i += 2;
          continue;
        }
        if (src[i] === '\n') line++;
        i++;
      }
      if (i < src.length) i++;
      continue;
    }
    if (ch === '/' && next === '/') {
      const start = i;
      const startLine = line;
      while (i < src.length && src[i] !== '\n') i++;
      comments.push({ line: startLine, text: src.slice(start, i) });
      continue;
    }
    if (ch === '/' && next === '*') {
      const start = i;
      const startLine = line;
      i += 2;
      while (i < src.length && !(src[i] === '*' && src[i + 1] === '/')) {
        if (src[i] === '\n') line++;
        i++;
      }
      if (i < src.length) i += 2;
      comments.push({ line: startLine, text: src.slice(start, i) });
      continue;
    }
    if (ch === '\n') line++;
    i++;
  }
  return comments;
}

function extractModifierChain(src, startAfterNode) {
  const attrs = [];
  let cursor = startAfterNode;
  while (cursor < src.length) {
    while (cursor < src.length && /\s/.test(src[cursor])) cursor++;
    if (src[cursor] !== '.') break;
    const m = /^\.([A-Za-z0-9_]+)\s*\(/.exec(src.slice(cursor));
    if (!m) break;
    const open = cursor + m[0].length - 1;
    const close = findMatchingDelim(src, open, '(', ')');
    if (close === -1) break;
    attrs.push({
      name: m[1],
      arg: src.slice(open + 1, close).trim(),
      line: src.slice(0, cursor).split('\n').length
    });
    cursor = close + 1;
  }
  return { attrs, end: cursor };
}

function extractPlaceholders(str) {
  const found = [];
  const re = /\{[a-zA-Z0-9_]+\}|%(?:\d+\$)?[sdif%]/g;
  let m;
  while ((m = re.exec(str)) !== null) {
    if (m[0] !== '%%') found.push(m[0]);
  }
  return found.sort();
}

function parseHexColor(hex) {
  const h = hex.replace('#', '').trim();
  if (h.length === 8) {
    return {
      a: parseInt(h.slice(0, 2), 16) / 255,
      r: parseInt(h.slice(2, 4), 16),
      g: parseInt(h.slice(4, 6), 16),
      b: parseInt(h.slice(6, 8), 16)
    };
  }
  if (h.length === 6) {
    return {
      a: 1,
      r: parseInt(h.slice(0, 2), 16),
      g: parseInt(h.slice(2, 4), 16),
      b: parseInt(h.slice(4, 6), 16)
    };
  }
  throw new Error(`Invalid hex color: ${hex}`);
}

function compositeOver(fg, bg) {
  return {
    r: fg.r * fg.a + bg.r * (1 - fg.a),
    g: fg.g * fg.a + bg.g * (1 - fg.a),
    b: fg.b * fg.a + bg.b * (1 - fg.a),
    a: 1
  };
}

function relativeLuminance({ r, g, b }) {
  const linear = [r, g, b].map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2];
}

function contrastRatio(fg, bg) {
  const l1 = relativeLuminance(fg);
  const l2 = relativeLuminance(bg);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

test('1. 4-locale i18n sweep: zero collisions, 100% key & placeholder parity, zero missing tr()/$string: refs, and English-only comments', () => {
  const localeTables = {};
  const stringFileLists = {};

  for (const loc of LOCALES) {
    const dir = resolve(resRoot, loc, 'element');
    const files = readdirSync(dir).filter((f) => f.endsWith('.json')).sort();
    const strFiles = [];
    const map = new Map();
    const keySource = new Map();
    const collisions = [];

    for (const f of files) {
      const parsed = JSON.parse(readFileSync(resolve(dir, f), 'utf8'));
      if (!Array.isArray(parsed.string)) continue;
      strFiles.push(f);
      for (const entry of parsed.string) {
        assert.equal(typeof entry.name, 'string', `${loc}/${f} entry missing name`);
        assert.equal(typeof entry.value, 'string', `${loc}/${f}:${entry.name} missing value`);
        assert.ok(entry.value.trim().length > 0, `${loc}/${f}:${entry.name} has empty value`);
        if (map.has(entry.name)) {
          collisions.push(`${entry.name} (${keySource.get(entry.name)} vs ${f})`);
        }
        map.set(entry.name, entry.value);
        keySource.set(entry.name, f);
      }
    }
    assert.deepEqual(collisions, [], `${loc} has element JSON key collisions: ${collisions.join(', ')}`);
    localeTables[loc] = { map, keySource };
    stringFileLists[loc] = strFiles;
  }

  // Dedicated a11y_sweep.json must exist in all 4 locales and all string file lists must match.
  assert.ok(stringFileLists.base.includes('a11y_sweep.json'), 'base/element/a11y_sweep.json must exist');
  for (const loc of ['en_US', 'zh_CN', 'ja_JP']) {
    assert.deepEqual(stringFileLists[loc], stringFileLists.base, `${loc} string file list differs from base`);
  }

  // 100% identical key set and placeholder parity across all 4 locales.
  const baseKeys = [...localeTables.base.map.keys()].sort();
  assert.ok(baseKeys.length >= 5700, `expected >= 5700 string keys, found ${baseKeys.length}`);
  for (const loc of ['en_US', 'zh_CN', 'ja_JP']) {
    const locKeys = [...localeTables[loc].map.keys()].sort();
    assert.deepEqual(locKeys, baseKeys, `${loc} key set differs from base`);

    const placeholderDiffs = [];
    for (const key of baseKeys) {
      const basePh = extractPlaceholders(localeTables.base.map.get(key));
      const locPh = extractPlaceholders(localeTables[loc].map.get(key));
      if (JSON.stringify(locPh) !== JSON.stringify(basePh)) {
        placeholderDiffs.push(`${loc}.${key}: expected ${JSON.stringify(basePh)}, got ${JSON.stringify(locPh)}`);
      }
    }
    assert.deepEqual(placeholderDiffs, [], `Placeholder mismatches: ${placeholderDiffs.join('; ')}`);
  }

  // Zero kana contamination in zh_CN.
  const kanaRe = /[\u3040-\u30ff]/;
  const zhKana = [];
  for (const [k, v] of localeTables.zh_CN.map.entries()) {
    if (kanaRe.test(v)) zhKana.push(`${k}=${v}`);
  }
  assert.deepEqual(zhKana, [], `Unexpected Japanese kana in zh_CN: ${zhKana.join(', ')}`);

  // Zero missing static tr('...'), ternary tr(c ? 'a' : 'b'), app.string.*, or $string:* refs across harmony/entry/src/main.
  const allSrcFiles = walkFiles(mainRoot, ['.ets', '.ts', '.json', '.json5']);
  const missingRefs = [];
  for (const full of allSrcFiles) {
    const rel = relative(mainRoot, full);
    if (rel.startsWith('resources/') && rel.includes('/element/')) continue;
    const raw = readFileSync(full, 'utf8');
    const txt = rel.endsWith('.ets') || rel.endsWith('.ts') ? maskComments(raw) : raw;

    for (const m of txt.matchAll(/\btr\(\s*(['"])([a-zA-Z0-9_]+)\1\s*[,)]/g)) {
      if (!localeTables.base.map.has(m[2])) {
        missingRefs.push(`${rel}: tr('${m[2]}')`);
      }
    }
    for (const m of txt.matchAll(/\btr\(([^()]+)\?\s*(['"])([a-zA-Z0-9_]+)\2\s*:\s*(['"])([a-zA-Z0-9_]+)\4\s*\)/g)) {
      if (!localeTables.base.map.has(m[3])) missingRefs.push(`${rel}: tr(? '${m[3]}')`);
      if (!localeTables.base.map.has(m[5])) missingRefs.push(`${rel}: tr(: '${m[5]}')`);
    }
    for (const m of txt.matchAll(/app\.string\.([a-zA-Z0-9_]+)/g)) {
      if (!localeTables.base.map.has(m[1])) missingRefs.push(`${rel}: app.string.${m[1]}`);
    }
    for (const m of txt.matchAll(/\$string:([a-zA-Z0-9_]+)/g)) {
      if (!localeTables.base.map.has(m[1])) missingRefs.push(`${rel}: $string:${m[1]}`);
    }
  }
  assert.deepEqual(missingRefs, [], `Missing i18n string references: ${missingRefs.join('; ')}`);

  // Zero CJK characters inside line (//) or block (/* ... */) comments across all .ts/.ets files.
  const cjkRe = /[\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]/;
  const cjkComments = [];
  for (const full of walkFiles(etsRoot, ['.ets', '.ts'])) {
    const rel = relative(etsRoot, full);
    const raw = readFileSync(full, 'utf8');
    for (const c of extractComments(raw)) {
      if (!c.text.includes('i18n-ignore') && cjkRe.test(c.text)) {
        cjkComments.push(`${rel}:${c.line}`);
      }
    }
  }
  assert.deepEqual(cjkComments, [], `CJK characters found in comments: ${cjkComments.join(', ')}`);
});

test('2. ArkUI V2 invariants across ALL .ets files: zero chained .bindSheet(), zero .bindMenu(() => ...), zero FlexWrap.Wrap .layoutWeight() / unsized nested Flex, and Flex alignContent', () => {
  const allEts = walkFiles(etsRoot, ['.ets']);
  assert.ok(allEts.length >= 140, `expected >= 140 .ets files, found ${allEts.length}`);

  const chainedBindSheets = [];
  const bindMenuArrows = [];
  const flexWrapLayoutWeights = [];
  const flexMissingAlignContent = [];
  const unsizedNestedFlexes = [];

  for (const full of allEts) {
    const rel = relative(etsRoot, full);
    const src = maskComments(readFileSync(full, 'utf8'));

    // 2a. Zero chained .bindSheet() on the same node
    let pos = 0;
    while (true) {
      const idx = src.indexOf('.bindSheet(', pos);
      if (idx === -1) break;
      const open = idx + '.bindSheet'.length;
      const close = findMatchingDelim(src, open, '(', ')');
      if (close === -1) break;
      const { attrs } = extractModifierChain(src, close + 1);
      for (const attr of attrs) {
        if (attr.name === 'bindSheet') {
          chainedBindSheets.push(`${rel}:${attr.line}`);
          break;
        }
      }
      pos = idx + 11;
    }

    // 2b. Zero .bindMenu(() => ...) arrow wrappers
    for (const m of src.matchAll(/\.bindMenu\s*\(\s*\([^)]*\)\s*=>/g)) {
      const line = src.slice(0, m.index).split('\n').length;
      bindMenuArrows.push(`${rel}:${line}`);
    }

    // 2c. Zero .layoutWeight() or unsized nested Flex() directly inside Flex({ wrap: FlexWrap.Wrap }), and explicit alignContent: FlexAlign.Center on Flex(ItemAlign.Center)
    for (const m of src.matchAll(/\bFlex\s*\(\s*\{/g)) {
      if (m.index > 0 && (src[m.index - 1] === '.' || /[A-Za-z0-9_$]/.test(src[m.index - 1]))) continue;
      const optOpen = m.index + m[0].length - 1;
      const optClose = findMatchingDelim(src, optOpen, '{', '}');
      if (optClose === -1) continue;
      const opts = src.slice(optOpen, optClose + 1);

      if (opts.includes('ItemAlign.Center') && !/alignContent\s*:\s*FlexAlign\.Center/.test(opts)) {
        const line = src.slice(0, m.index).split('\n').length;
        flexMissingAlignContent.push(`${rel}:${line}`);
      }

      if (!opts.includes('FlexWrap.Wrap')) continue;
      let b = optClose + 1;
      while (b < src.length && src[b] !== '{' && src[b] !== ';') b++;
      if (src[b] !== '{') continue;

      const stack = ['root'];
      let inStr = null;
      for (let i = b + 1; i < src.length && stack.length > 0; i++) {
        const ch = src[i];
        if (inStr) {
          if (ch === '\\') { i++; continue; }
          if (ch === inStr) inStr = null;
          continue;
        }
        if (ch === "'" || ch === '"' || ch === '`') {
          inStr = ch;
          continue;
        }
        if (
          ch === 'F' &&
          stack.every((s) => s === 'root' || s === 'transparent') &&
          (i === 0 || !/[A-Za-z0-9_$.]/.test(src[i - 1])) &&
          /^Flex\s*\(/.test(src.slice(i, i + 16))
        ) {
          const nestedOpen = src.indexOf('(', i);
          const nestedClose = findMatchingDelim(src, nestedOpen, '(', ')');
          if (nestedClose !== -1) {
            let nb = nestedClose + 1;
            while (nb < src.length && /\s/.test(src[nb])) nb++;
            if (src[nb] === '{') {
              const nbClose = findMatchingDelim(src, nb, '{', '}');
              if (nbClose !== -1) {
                const { attrs } = extractModifierChain(src, nbClose + 1);
                const hasExplicitSize = attrs.some(
                  (a) => a.name === 'width' || a.name === 'flexBasis' || a.name === 'constraintSize'
                );
                if (!hasExplicitSize) {
                  const line = src.slice(0, i).split('\n').length;
                  unsizedNestedFlexes.push(`${rel}:${line}`);
                }
              }
            }
          }
        }
        if (ch === '{') {
          const isTransparent = isTransparentControlBlockBeforeBrace(src, b, i);
          stack.push(isTransparent ? 'transparent' : 'child');
        } else if (ch === '}') {
          stack.pop();
        } else if (ch === '.' && src.startsWith('.layoutWeight(', i)) {
          if (stack.every((s) => s === 'root' || s === 'transparent')) {
            const line = src.slice(0, i).split('\n').length;
            flexWrapLayoutWeights.push(`${rel}:${line}`);
          }
        }
      }
    }
  }

  assert.deepEqual(chainedBindSheets, [], `Chained .bindSheet() on one node: ${chainedBindSheets.join(', ')}`);
  assert.deepEqual(bindMenuArrows, [], `Arrow wrappers inside .bindMenu(): ${bindMenuArrows.join(', ')}`);
  assert.deepEqual(flexWrapLayoutWeights, [], `.layoutWeight() directly inside FlexWrap.Wrap: ${flexWrapLayoutWeights.join(', ')}`);
  assert.deepEqual(flexMissingAlignContent, [], `Flex(ItemAlign.Center) missing alignContent: FlexAlign.Center: ${flexMissingAlignContent.join(', ')}`);
  assert.deepEqual(unsizedNestedFlexes, [], `Unsized nested Flex() directly inside FlexWrap.Wrap: ${unsizedNestedFlexes.join(', ')}`);
});

test('3. Accessibility & touch targets: icon-only Buttons, Wave 26-29 Toggles, and +/- stepper buttons declare localized accessibilityText and >=44vp hit targets', () => {
  const allEts = walkFiles(etsRoot, ['.ets']);
  const iconBtnsNoA11y = [];
  const iconBtnsSmallTouch = [];

  for (const full of allEts) {
    const rel = relative(etsRoot, full);
    const src = maskComments(readFileSync(full, 'utf8'));

    for (const m of src.matchAll(/\bButton\s*\(/g)) {
      if (m.index > 0 && (src[m.index - 1] === '.' || /[A-Za-z0-9_$]/.test(src[m.index - 1]))) continue;
      const parenOpen = m.index + m[0].length - 1;
      const parenClose = findMatchingDelim(src, parenOpen, '(', ')');
      if (parenClose === -1) continue;

      let cursor = parenClose + 1;
      while (cursor < src.length && /\s/.test(src[cursor])) cursor++;
      if (src[cursor] !== '{') continue;
      const bodyEnd = findMatchingDelim(src, cursor, '{', '}');
      if (bodyEnd === -1) continue;

      const body = src.slice(cursor, bodyEnd + 1);
      const hasGraphic = /SymbolGlyph|PhoneOutlineIcon|Image\s*\(/.test(body);
      const hasVisibleText = /\bText\s*\(|ComposeListItemV2|PersonaSectionLabel|PersonaStatusPill/.test(body);
      if (!hasGraphic || hasVisibleText) continue;

      const { attrs } = extractModifierChain(src, bodyEnd + 1);
      const attrNames = new Set(attrs.map((a) => a.name));
      const line = src.slice(0, m.index).split('\n').length;

      if (!attrNames.has('accessibilityText') && !attrNames.has('accessibilityDescription') && !body.includes('.accessibilityText(')) {
        iconBtnsNoA11y.push(`${rel}:${line}`);
      }

      const wAttr = attrs.find((a) => a.name === 'width');
      const hAttr = attrs.find((a) => a.name === 'height');
      const modArg = attrs.find((a) => a.name === 'attributeModifier')?.arg || '';
      const hasRescue =
        attrNames.has('responseRegion') ||
        /ButtonStyles\.(icon|iconPrimary|chrome)\b/.test(modArg);
      const smallDim = (val) => val !== undefined && /^\d+$/.test(val) && Number(val) < 44;
      if (!hasRescue && (smallDim(wAttr?.arg) || smallDim(hAttr?.arg))) {
        iconBtnsSmallTouch.push(`${rel}:${line} (w=${wAttr?.arg ?? '-'}, h=${hAttr?.arg ?? '-'})`);
      }
    }
  }

  assert.deepEqual(iconBtnsNoA11y, [], `Icon-only Buttons missing accessibilityText: ${iconBtnsNoA11y.join(', ')}`);
  assert.deepEqual(iconBtnsSmallTouch, [], `Icon-only Buttons <44vp without responseRegion: ${iconBtnsSmallTouch.join(', ')}`);

  // Wave 26-29 Toggles and symbol-only (+/-) stepper buttons must declare accessibilityText.
  const toggleNoA11y = [];
  const symbolBtnNoA11y = [];
  for (const rel of WAVE_26_29_FILES) {
    const src = maskComments(readEts(rel));
    for (const m of src.matchAll(/\bToggle\s*\(/g)) {
      if (m.index > 0 && (src[m.index - 1] === '.' || /[A-Za-z0-9_$]/.test(src[m.index - 1]))) continue;
      const open = m.index + m[0].length - 1;
      const close = findMatchingDelim(src, open, '(', ')');
      if (close === -1) continue;
      const { attrs } = extractModifierChain(src, close + 1);
      if (!attrs.some((a) => a.name === 'accessibilityText')) {
        const line = src.slice(0, m.index).split('\n').length;
        toggleNoA11y.push(`${rel}:${line}`);
      }
    }
    for (const m of src.matchAll(/\bButton\s*\(\s*['"]([+\-×✕<>←→↑↓])['"]/g)) {
      const open = src.indexOf('(', m.index);
      const close = findMatchingDelim(src, open, '(', ')');
      if (close === -1) continue;
      const { attrs } = extractModifierChain(src, close + 1);
      if (!attrs.some((a) => a.name === 'accessibilityText')) {
        const line = src.slice(0, m.index).split('\n').length;
        symbolBtnNoA11y.push(`${rel}:${line} (${m[1]})`);
      }
    }
  }
  assert.deepEqual(toggleNoA11y, [], `Wave 26-29 Toggles missing accessibilityText: ${toggleNoA11y.join(', ')}`);
  assert.deepEqual(symbolBtnNoA11y, [], `Wave 26-29 symbol-only Buttons missing accessibilityText: ${symbolBtnNoA11y.join(', ')}`);
});

test('4. 4-Morph typography scaling (0.85x..3.2x), wrapping rows, WCAG AA Light/Dark contrast, and import type hygiene', () => {
  // 4a. Verify 5 canonical morph scales on Tokens for regular & compact slab
  const tokensSrc = readEts('design/Tokens.ets');
  const Tokens = new Function(
    'return ' + stripTypeScriptTypes(tokensSrc.slice(tokensSrc.indexOf('export class Tokens')).replace('export class ', 'class '))
  )();
  const morphScales = [0.85, 1.0, 1.3, 2.0, 3.2];
  for (const compact of [false, true]) {
    for (const role of ['pageTitle', 'navTitle', 'cardTitle', 'bodyUi', 'bodyReading', 'secondary', 'caption', 'label', 'badge', 'buttonPrimary', 'buttonSecondary']) {
      let prev = 0;
      for (const s of morphScales) {
        const eff = Tokens.effectiveFontVp(role, s, compact);
        assert.ok(eff >= prev, `${role} compact=${compact} scale=${s} must be monotonic`);
        prev = eff;
      }
    }
  }

  // 4b. Verify fixed-height TextArea and wrapping toolbars/footers fixed in Wave 30C
  assert.doesNotMatch(readEts('components/MeetingTapesPage.ets'), /TextArea\(\{[\s\S]*?\}\)\s*\.height\(\s*110\s*\)/);
  assert.match(readEts('components/MeetingTapesPage.ets'), /TextArea\(\{[\s\S]*?\}\)\s*\.constraintSize\(\{\s*minHeight:\s*110\s*\}\)/);
  for (const rel of [
    'components/TodoKanbanBoard.ets',
    'components/CronScheduleEditor.ets',
    'components/BeautifulUI.ets',
    'components/ReadinessHomeCard.ets',
    'components/BatchSelectionBar.ets',
    'components/TokenCalendarCard.ets',
    'components/PostPairingNetworkSheet.ets',
    'components/FoldInspectorPanel.ets',
    'components/OfflineQueueBanner.ets',
    'pages/ShareSheetPage.ets',
    'pages/AgentCardPage.ets',
    'pages/LiveViewLockScreenPage.ets',
    'pages/LiveFormCardPage.ets'
  ]) {
    assert.match(readEts(rel), /Flex\(\{\s*wrap:\s*FlexWrap\.Wrap/, `${rel} must use wrapping Flex for scaled action rows`);
  }
  // Verify B1-B4 & P1/P3 FlexWrap sizing & alignment guards
  assert.match(readEts('components/CronScheduleEditor.ets'), /\.flexBasis\(140\)[\s\S]*\.flexBasis\(140\)/);
  assert.match(readEts('components/WorkflowSubagentCards.ets'), /\.flexBasis\(180\)[\s\S]*\.flexBasis\(180\)/);
  assert.match(readEts('components/BeautifulUI.ets'), /justifyContent:\s*this\.questions\.length\s*>\s*1\s*\?\s*FlexAlign\.SpaceBetween\s*:\s*FlexAlign\.End/);
  assert.match(readEts('pages/Index.ets'), /\.responseRegion\(\{\s*x:\s*-4,\s*y:\s*-9,\s*width:\s*Tokens\.controlBar,\s*height:\s*Tokens\.controlBar\s*\}\)/);
  assert.match(readEts('pages/Index.ets'), /\.responseRegion\(\{\s*x:\s*-4,\s*y:\s*-1,\s*width:\s*Tokens\.controlBar,\s*height:\s*Tokens\.controlBar\s*\}\)/);

  // 4c. Verify Light & Dark WCAG AA (>= 4.5:1) semantic foreground/background contrast
  const loadColorMode = (mode) => {
    const dir = resolve(resRoot, mode, 'element');
    const map = new Map();
    for (const f of readdirSync(dir).filter((n) => n.endsWith('.json'))) {
      const j = JSON.parse(readFileSync(resolve(dir, f), 'utf8'));
      if (Array.isArray(j.color)) {
        for (const c of j.color) map.set(c.name, c.value);
      }
    }
    return map;
  };
  const lightColors = loadColorMode('base');
  const darkColors = loadColorMode('dark');
  assert.deepEqual([...darkColors.keys()].sort(), [...lightColors.keys()].sort(), 'base and dark color keys must match');

  const semanticPairs = [
    ['persona_ink', 'persona_canvas'],
    ['persona_ink', 'persona_surface'],
    ['persona_ink', 'persona_sheet_card'],
    ['persona_secondary', 'persona_canvas'],
    ['persona_secondary', 'persona_surface'],
    ['persona_needs', 'persona_needs_wash'],
    ['persona_working', 'persona_working_wash'],
    ['persona_unread', 'persona_unread_wash'],
    ['persona_danger', 'persona_danger_wash'],
    ['persona_ai', 'persona_ai_wash'],
    ['persona_teal', 'persona_teal_wash'],
    ['persona_positive', 'persona_surface'],
    ['persona_ink', 'persona_control'],
    ['persona_secondary', 'persona_control'],
    ['persona_ink', 'persona_beautiful_surface'],
    ['persona_inline_code_ink', 'persona_code_surface']
  ];
  const lowContrast = [];
  for (const [modeName, map] of [['light', lightColors], ['dark', darkColors]]) {
    const pageBg = parseHexColor(map.get('persona_canvas'));
    for (const [fgName, bgName] of semanticPairs) {
      const fgRaw = parseHexColor(map.get(fgName));
      const bgRaw = parseHexColor(map.get(bgName));
      const bgComp = bgRaw.a < 1 ? compositeOver(bgRaw, pageBg) : bgRaw;
      const fgComp = fgRaw.a < 1 ? compositeOver(fgRaw, bgComp) : fgRaw;
      const ratio = contrastRatio(fgComp, bgComp);
      if (ratio < 4.5) {
        lowContrast.push(`${modeName}:${fgName}/${bgName}=${ratio.toFixed(2)}:1`);
      }
    }
  }
  assert.deepEqual(lowContrast, [], `WCAG AA (<4.5:1) semantic color contrast violations: ${lowContrast.join(', ')}`);

  // 4d. Zero value imports of type-only exports across ets/core/*.ts and all Wave 26-29 components
  const allTsEts = walkFiles(etsRoot, ['.ts', '.ets']);
  const exportKinds = new Map();
  for (const full of allTsEts) {
    const src = readFileSync(full, 'utf8');
    const kinds = new Map();
    for (const m of src.matchAll(/export\s+(?:default\s+)?(?:class|function|const|let|var|enum|struct|async\s+function)\s+([A-Za-z0-9_]+)/g)) {
      kinds.set(m[1], 'value');
    }
    for (const m of src.matchAll(/export\s+(?:interface|type)\s+([A-Za-z0-9_]+)/g)) {
      if (!kinds.has(m[1])) kinds.set(m[1], 'type');
    }
    exportKinds.set(full, kinds);
  }

  const guardedImportFiles = [
    ...walkFiles(resolve(etsRoot, 'core'), ['.ts']),
    ...WAVE_26_29_FILES.map((rel) => resolve(etsRoot, rel)),
    resolve(etsRoot, 'pages/AgentCardPage.ets'),
    resolve(etsRoot, 'pages/LiveViewLockScreenPage.ets'),
    resolve(etsRoot, 'pages/LiveFormCardPage.ets')
  ];
  const typeImportViolations = [];
  for (const full of guardedImportFiles) {
    const rel = relative(etsRoot, full);
    const src = readFileSync(full, 'utf8');
    for (const m of src.matchAll(/^import\s+\{([^}]+)\}\s+from\s+['"](\.[^'"]+)['"]/gm)) {
      const specs = m[1].split(',').map((s) => s.trim()).filter(Boolean);
      let target = null;
      for (const ext of ['.ts', '.ets']) {
        const cand = resolve(dirname(full), m[2] + ext);
        if (exportKinds.has(cand)) { target = cand; break; }
      }
      if (!target) continue;
      const kinds = exportKinds.get(target);
      const bad = specs.filter((s) => !s.startsWith('type ') && kinds.get(s.split(/\s+as\s+/)[0].trim()) === 'type');
      if (bad.length > 0) {
        typeImportViolations.push(`${rel}: ${bad.join(', ')} from '${m[2]}'`);
      }
    }
  }
  assert.deepEqual(typeImportViolations, [], `Missing 'import type' on type-only exports: ${typeImportViolations.join('; ')}`);
});

test('5. PostPairingNetworkSheet CF Access badge requires cfConfigured=true before showing Cloudflare badge', () => {
  const sheetSrc = readEts('components/PostPairingNetworkSheet.ets');
  assert.match(
    sheetSrc,
    /buildHubAddressEntries\(\s*primary\s*,\s*this\.candidateUrls\(\)\s*,\s*this\.model\.connected\s*\?\s*primary\s*:\s*''\s*,\s*this\.cfConfigured\s*\?\s*this\.cfOrigin\s*:\s*''\s*\)/,
    'PostPairingNetworkSheet must gate cfOrigin on this.cfConfigured'
  );

  // Behavioral check: unconfigured passes '' -> hasAccessToken stays false; configured passes origin -> true.
  const unconfigured = buildHubAddressEntries(
    'https://hub.example.com',
    ['https://my-hub.local:8443'],
    'https://hub.example.com',
    ''
  );
  assert.equal(unconfigured[0].hasAccessToken, false);
  assert.equal(unconfigured[0].routeKind, 'direct');

  const configured = buildHubAddressEntries(
    'https://hub.example.com',
    ['https://my-hub.local:8443'],
    'https://hub.example.com',
    'https://hub.example.com'
  );
  assert.equal(configured[0].hasAccessToken, true);
  assert.equal(configured[0].routeKind, 'cloudflare');
  assert.equal(configured[1].hasAccessToken, false);
});
