#!/usr/bin/env python3
"""Keep a design-system component's composable slot last (#4146).

A component in `android/core/designsystem` that takes a composable slot (`@Composable … -> …`) ends with a function-typed
parameter, so a caller can pass the slot as a trailing lambda: `JSectionHeader(title) { … }`. A parameter added after the
slot binds that lambda to it and breaks every such caller at compile time, which is how #4124 broke `main` (#4145). New
parameters go before the slots.

Components that already end otherwise are listed in the baseline (their callers can't use a trailing lambda, so nothing
breaks); the list may only shrink, as the token baseline does.
"""
import argparse
import json
import re
from pathlib import Path

from android_token_baseline import code_only

ROOT = Path(__file__).resolve().parents[2]
SOURCES = 'android/core/designsystem/src/main'
BASELINE = ROOT / 'android/core/designsystem/tools/slot-order-baseline.json'
FUN_KEYWORD = re.compile(r'\bfun\b')
COMPOSABLE = re.compile(r'@(?:androidx\.compose\.runtime\.)?Composable\b')
ANNOTATION = re.compile(r'@[A-Za-z_][\w.]*')
IDENT = re.compile(r'[A-Za-z_]\w*')
MODIFIERS = {
    'public', 'internal', 'private', 'protected', 'inline', 'noinline', 'crossinline',
    'override', 'actual', 'expect', 'suspend', 'operator', 'infix', 'tailrec', 'external',
}
OPEN, CLOSE = '([{<', ')]}>'
BRACKET_OPEN, BRACKET_CLOSE = '([{', ')]}'


def _skip_ws(code, i):
    n = len(code)
    while i < n and code[i].isspace():
        i += 1
    return i


def _matching(code, start, open_ch, close_ch):
    depth = 0
    for i in range(start, len(code)):
        if code[i] == open_ch:
            depth += 1
        elif code[i] == close_ch:
            if close_ch == '>' and i > start and code[i - 1] == '-':
                continue
            depth -= 1
            if depth == 0:
                return i
    return len(code)


def _matching_backward(code, end, open_ch, close_ch):
    depth = 0
    for i in range(end, -1, -1):
        if code[i] == close_ch:
            if close_ch == '>' and i > 0 and code[i - 1] == '-':
                continue
            depth += 1
        elif code[i] == open_ch:
            depth -= 1
            if depth == 0:
                return i
    return -1


def _strip_annotations(text):
    out, i, n = [], 0, len(text)
    while i < n:
        ann = ANNOTATION.match(text, i)
        if ann:
            i = _skip_ws(text, ann.end())
            if i < n and text[i] == '(':
                i = _matching(text, i, '(', ')') + 1
            out.append(' ')
            continue
        out.append(text[i])
        i += 1
    return ''.join(out)


def _generic_end(code, start):
    """End index of a balanced generic argument list at code[start] == '<', or -1 if it is a comparison."""
    n = len(code)
    angle = 0
    bracket = 0
    i = start
    while i < n:
        c = code[i]
        if c == '-' and code.startswith('->', i):
            i += 2
            continue
        if c in BRACKET_OPEN:
            bracket += 1
        elif c in BRACKET_CLOSE:
            if bracket == 0:
                return -1
            bracket -= 1
        elif bracket == 0:
            if c == '<':
                angle += 1
            elif c == '>':
                angle -= 1
                if angle == 0:
                    return i
            elif c in '=;+-/%^!|' or (c == ':' and not code.startswith('::', i) and (i == start or code[i - 1] != ':')):
                return -1
            elif c == '&' and code.startswith('&&', i):
                return -1
        i += 1
    return -1


def parameters(code, start):
    """The top-level parameters of the list opening at code[start] == '('."""
    depth, current, out, i, n = 0, [], [], start, len(code)
    while i < n:
        c = code[i]
        if c == '-' and code.startswith('->', i):
            current.append('->')
            i += 2
            continue
        if c in BRACKET_OPEN:
            depth += 1
            if depth > 1:
                current.append(c)
        elif c in BRACKET_CLOSE:
            depth -= 1
            if depth == 0:
                out.append(''.join(current))
                break
            current.append(c)
        elif c == '<' and depth == 1:
            end = _generic_end(code, i)
            if end >= 0:
                current.append(code[i:end + 1])
                i = end + 1
                continue
            current.append(c)
        elif c == ',' and depth == 1:
            out.append(''.join(current))
            current = []
        else:
            current.append(c)
        i += 1
    return [p.strip() for p in out if p.strip()]


def split_top(text, sep):
    """[text] split at its first [sep] outside brackets and generics."""
    depth, i, n = 0, 0, len(text)
    while i < n:
        c = text[i]
        if c == '-' and text.startswith('->', i):
            i += 2
            continue
        if c in BRACKET_OPEN:
            depth += 1
        elif c in BRACKET_CLOSE:
            depth -= 1
        elif c == '<' and depth == 0:
            end = _generic_end(text, i)
            if end >= 0:
                i = end + 1
                continue
        elif c == sep and depth == 0:
            return text[:i], text[i + 1:]
        i += 1
    return text, ''


def _wrapped(t):
    """Whether the parentheses at both ends of [t] enclose all of it: `(… -> …)`, not `() -> Unit`."""
    if not (t.startswith('(') and t.endswith(')')):
        return False
    depth = 0
    for i, c in enumerate(t):
        if c == '>' and i and t[i - 1] == '-':
            continue
        if c in OPEN:
            depth += 1
        elif c in CLOSE:
            depth -= 1
            if depth == 0 and i < len(t) - 1:
                return False
    return True


def is_function(type_text):
    """A function type, nullable, annotated, suspending or with a receiver: `(@Composable RowScope.() -> Unit)?`."""
    t = _strip_annotations(type_text)
    while True:
        t = re.sub(r'^suspend\s+', '', t.strip()).rstrip('?').strip()
        if not _wrapped(t):
            break
        t = t[1:-1]
    depth = 0
    for i, c in enumerate(t):
        if c == '-' and t.startswith('->', i):
            if depth == 0:
                return True
            continue
        if c == '>' and i and t[i - 1] == '-':
            continue
        if c in OPEN:
            depth += 1
        elif c in CLOSE:
            depth -= 1
    return False


def _word_before(code, end):
    start = end
    while start > 0 and (code[start - 1].isalnum() or code[start - 1] in '_.'):
        start -= 1
    return start, code[start:end]


def declaration_head(code, fun_at):
    """The annotations and modifiers of the declaration whose `fun` is at [fun_at], including multi-line annotations."""
    pos = fun_at
    while pos > 0:
        p = pos
        while p > 0 and code[p - 1].isspace():
            p -= 1
        if p == 0:
            pos = 0
            break
        if code[p - 1] == ')':
            open_at = _matching_backward(code, p - 1, '(', ')')
            if open_at < 0:
                break
            q = open_at
            while q > 0 and code[q - 1].isspace():
                q -= 1
            if q > 0 and code[q - 1] == '>':
                angle_at = _matching_backward(code, q - 1, '<', '>')
                if angle_at < 0:
                    break
                q = angle_at
                while q > 0 and code[q - 1].isspace():
                    q -= 1
            start, token = _word_before(code, q)
            if start > 0 and code[start - 1] == '@' and token and (token[0].isalpha() or token[0] == '_'):
                pos = start - 1
                continue
            break
        start, token = _word_before(code, p)
        if start > 0 and code[start - 1] == '@' and token and (token[0].isalpha() or token[0] == '_'):
            pos = start - 1
            continue
        if token in MODIFIERS and (start == 0 or code[start - 1] not in '@$'):
            pos = start
            continue
        break
    return code[pos:fun_at]


def _components(code):
    """(fun_at, name, params_open) for each PascalCase `fun` declaration in [code]."""
    n = len(code)
    for m in FUN_KEYWORD.finditer(code):
        i = _skip_ws(code, m.end())
        if i < n and code[i] == '<':
            i = _skip_ws(code, _matching(code, i, '<', '>') + 1)
        last_ident = None
        while i < n:
            i = _skip_ws(code, i)
            if i >= n:
                break
            ch = code[i]
            if ch == '(':
                close = _matching(code, i, '(', ')')
                after = _skip_ws(code, close + 1)
                if after < n and code[after] == '?':
                    after = _skip_ws(code, after + 1)
                if after < n and code[after] == '.':
                    last_ident = None
                    i = after + 1
                    continue
                if last_ident and last_ident[0].isupper():
                    yield m.start(), last_ident, i
                break
            if ch == '<':
                i = _matching(code, i, '<', '>') + 1
                continue
            if ch in '.?':
                last_ident = None
                i += 1
                continue
            ann = ANNOTATION.match(code, i)
            if ann:
                i = _skip_ws(code, ann.end())
                if i < n and code[i] == '(':
                    i = _matching(code, i, '(', ')') + 1
                continue
            ident = IDENT.match(code, i)
            if ident:
                last_ident = ident.group(0)
                i = ident.end()
                continue
            break


def violations(source):
    """(component, last parameter, slot) for each non-private composable component whose slot isn't last."""
    code = code_only(source)
    found = []
    for fun_at, comp_name, params_open in _components(code):
        head = declaration_head(code, fun_at)
        if not COMPOSABLE.search(head) or re.search(r'\bprivate\b', _strip_annotations(head)):
            continue
        params = parameters(code, params_open)
        named = []
        for p in params:
            name, rest = split_top(p, ':')
            type_text = split_top(rest, '=')[0]
            named.append((name.split()[-1] if name.split() else name, type_text))
        slots = [name for name, t in named if COMPOSABLE.search(t) and is_function(t)]
        if slots and not is_function(named[-1][1]):
            found.append((comp_name, named[-1][0], slots[-1]))
    return found


def scan(root):
    counts, details = {}, {}
    for path in sorted((root / SOURCES).rglob('*.kt')):
        rel = path.relative_to(root).as_posix()
        for name, last, slot in violations(path.read_text()):
            key = f'{rel}::{name}'
            counts[key] = counts.get(key, 0) + 1
            details.setdefault(key, []).append((last, slot))
    return counts, details


def main():
    parser = argparse.ArgumentParser(description="Check that design-system components keep a composable slot last.")
    parser.add_argument('--root', type=Path, default=ROOT, help='repository root')
    parser.add_argument('--baseline', type=Path, default=BASELINE, help='baseline file')
    parser.add_argument('--update-baseline', action='store_true', help='accept the current components and rewrite the baseline')
    args = parser.parse_args()
    counts, details = scan(args.root)
    if args.update_baseline:
        args.baseline.parent.mkdir(parents=True, exist_ok=True)
        args.baseline.write_text(json.dumps({'version': 1, 'components': counts}, indent=2, sort_keys=True) + '\n')
        print(f'slot order: baseline rewritten, {len(counts)} component(s) end without a slot')
        return 0
    allowed = json.loads(args.baseline.read_text())['components'] if args.baseline.exists() else {}
    failures = []
    for key, n in sorted(counts.items()):
        if n > allowed.get(key, 0):
            path, name = key.split('::')
            for last, slot in details[key]:
                failures.append(f'{path}: {name} ends with `{last}` after its composable slot `{slot}`; keep a slot last '
                                f'so callers can pass it as a trailing lambda (new parameters go before the slots)')
    for message in failures:
        print(message)
    shrunk = sorted(k for k, n in allowed.items() if counts.get(k, 0) < n)
    if shrunk:
        print('slot order: these now keep a slot last; run with --update-baseline to drop them: ' + ', '.join(shrunk))
    print(f'slot order: {sum(counts.values())} component(s) end without a slot, {len(failures)} not in the baseline')
    return 1 if failures else 0


if __name__ == '__main__':
    raise SystemExit(main())
