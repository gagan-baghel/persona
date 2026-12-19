#!/usr/bin/env python3
"""Hold each Android @Composable function to a size budget, so a page splits before ART stops compiling it.

    android_compose_budget.py [--update-baseline]

ART compiles a method up to 10,000 dex code units and leaves a bigger one interpreted; scripts/release/check_android_shrink.py
measures that on a release build, which nothing runs on a PR (docs/android/android.md, "Release shrinking"). ChatPage
crossed it six times (#17578, #17580). This counts, from the source and in milliseconds, what makes such a function big:
its code lines (comments and blank lines left out), its `remember*` calls and its effects (LaunchedEffect,
DisposableEffect, SideEffect). A function over a cap must be in the baseline with the counts it had, and a listed count
may only go down: a count ratchet (docs/operations/testing.md, "Count ratchets"). A count the baseline does not list is
held to the cap, so a function under every cap needs no entry. Split a page that fails: its state into a holder, its
effects into a side-effect composable, its sheets and dialogs into their own composable.

Lambdas count toward the function they are written in, though the compiler gives a composable lambda a method of its
own: the source does not say which ones, and a function this long is hard to review either way. The release check
stays the authority on method size.
"""
import argparse
import json
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from android_token_baseline import MODULE_GROUPS, ROOT  # noqa: E402

BASELINE = Path(__file__).with_name('android_compose_budget_baseline.json')
# Caps a function may reach without a baseline entry. The largest functions on main exceed them by far (ChatPage had
# 1,350 code lines, 108 remembers and 20 effects); 400 lines or 30 remembers or 12 effects is where a few of the 1,800
# composables sit, and each of those was already near the ART limit or had crossed it.
CAPS = {'lines': 400, 'remembers': 30, 'effects': 12}
METRICS = tuple(CAPS)
# A @Composable function declaration (the annotation bare or as `@androidx.compose.runtime.Composable`), more
# annotations or modifiers, `fun`, type parameters, a receiver.
COMPOSABLE = re.compile(r'@(?:androidx\.compose\.runtime\.)?Composable\b')
ANNOTATION = re.compile(r'@[A-Za-z_][\w.]*')
MODIFIER = re.compile(
    r'(?:private|internal|public|protected|inline|noinline|crossinline|override|'
    r'actual|expect|suspend|operator|infix|tailrec|external)\b'
)
IDENT = re.compile(r'[A-Za-z_]\w*')
# Calls bare or qualified with the Compose runtime's package (`androidx.compose.runtime.saveable.rememberSaveable(...)`);
# a method of another object (`state.remember(...)`) is not one.
RUNTIME = r'(?<![\w.])(?:androidx\.compose\.runtime\.(?:\w+\.)*)?'
REMEMBER = re.compile(RUNTIME + r'remember\w*\s*(?:<[^\n]*?>)?\s*[({]')
EFFECT = re.compile(RUNTIME + r'(?:LaunchedEffect|DisposableEffect|SideEffect)\s*[({]')


# Comments and string or character literals, in the order a lexer meets them, so `//` in a string or a quote in a
# comment is read right. Block comments do not nest here (Kotlin's may); on the app's sources the counts are the same
# as with android_token_baseline.code_only, which nests them.
LITERALS = re.compile(r'//[^\n]*|/\*[\s\S]*?\*/|"""[\s\S]*?"""(?!")|"""[\s\S]*?"+(?=[^"]|$)'
                      r'|"(?:\\.|[^"\\\n])*"|\'(?:\\.|[^\'\\\n])*\'')
TOP_TOKEN = re.compile(r'//[^\n]*|/\*(?:[\s\S]*?\*/|[\s\S]*)|"""|"|\'')
EXPR_TOKEN = re.compile(r'//[^\n]*|/\*(?:[\s\S]*?\*/|[\s\S]*)|"""|"|\'|[{}]')
STR_TOKEN = re.compile(r'\\.|"|\n|\$\{')
RAW_TOKEN = re.compile(r'"{3,}|\$\{')
CHAR_LIT = re.compile(r"'(?:\\.|[^'\\\n])*'")
NOT_NEWLINE = re.compile(r'[^\n]')


def _blank(text):
    return NOT_NEWLINE.sub(' ', text)


def code_of(source):
    """source with comments and literals blanked to spaces (offsets and newlines kept): braces and words inside them are
    not read as code, while `${...}` template expressions keep their code offsets."""
    if '${' not in source:
        return LITERALS.sub(lambda match: _blank(match.group(0)), source)
    out = []
    n = len(source)

    def scan_string(i):
        out.append(' ')
        k = i + 1
        while k < n:
            m = STR_TOKEN.search(source, k)
            if m is None:
                out.append(_blank(source[k:]))
                return n
            tok = m.group(0)
            if tok == '\n':
                out.append(' ' * (m.start() - k))
                return m.start()
            if tok == '"':
                out.append(' ' * (m.end() - k))
                return m.end()
            if tok == '${':
                out.append(' ' * (m.end() - k))
                k = scan_code(m.end(), True)
                continue
            out.append(_blank(source[k:m.end()]))
            k = m.end()
        return n

    def scan_raw_string(i):
        out.append('   ')
        k = i + 3
        while k < n:
            m = RAW_TOKEN.search(source, k)
            if m is None:
                out.append(_blank(source[k:]))
                return n
            if m.group(0) == '${':
                out.append(_blank(source[k:m.end()]))
                k = scan_code(m.end(), True)
                continue
            out.append(_blank(source[k:m.end()]))
            return m.end()
        return n

    def scan_code(i, in_template):
        pattern = EXPR_TOKEN if in_template else TOP_TOKEN
        depth = 0
        while i < n:
            m = pattern.search(source, i)
            if m is None:
                out.append(source[i:])
                return n
            out.append(source[i:m.start()])
            tok = m.group(0)
            s = m.start()
            if tok == '{':
                depth += 1
                out.append('{')
                i = s + 1
            elif tok == '}':
                if depth == 0:
                    out.append(' ')
                    return s + 1
                depth -= 1
                out.append('}')
                i = s + 1
            elif tok == '"""':
                i = scan_raw_string(s)
            elif tok == '"':
                i = scan_string(s)
            elif tok == "'":
                cm = CHAR_LIT.match(source, s)
                end = cm.end() if cm else s + 1
                out.append(' ' * (end - s))
                i = end
            else:
                out.append(_blank(tok))
                i = m.end()
        return n

    scan_code(0, False)
    return ''.join(out)


def matching(code, start, open_ch, close_ch):
    """Index of the bracket closing code[start] (which is open_ch), or len(code)."""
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


def _skip_ws(code, i):
    n = len(code)
    while i < n and code[i].isspace():
        i += 1
    return i


def _declaration_after(code, i):
    """(name, params_open) if the @Composable ending at i annotates a `fun` declaration, else None."""
    n = len(code)
    while True:
        i = _skip_ws(code, i)
        ann = ANNOTATION.match(code, i)
        if ann:
            i = _skip_ws(code, ann.end())
            if i < n and code[i] == '<':
                i = _skip_ws(code, matching(code, i, '<', '>') + 1)
            if i < n and code[i] == '(':
                i = matching(code, i, '(', ')') + 1
            continue
        mod = MODIFIER.match(code, i)
        if mod:
            i = mod.end()
            continue
        break
    fun = re.match(r'fun\b', code[i:])
    if not fun:
        return None
    i = _skip_ws(code, i + fun.end())
    if i < n and code[i] == '<':
        i = _skip_ws(code, matching(code, i, '<', '>') + 1)
    last_ident = None
    while i < n:
        i = _skip_ws(code, i)
        if i >= n:
            return None
        ch = code[i]
        if ch == '(':
            close = matching(code, i, '(', ')')
            after = _skip_ws(code, close + 1)
            if after < n and code[after] == '?':
                after = _skip_ws(code, after + 1)
            if after < n and code[after] == '.':
                last_ident = None
                i = after + 1
                continue
            return (last_ident, i) if last_ident else None
        if ch == '<':
            i = matching(code, i, '<', '>') + 1
            continue
        if ch in '.?':
            last_ident = None
            i += 1
            continue
        ann = ANNOTATION.match(code, i)
        if ann:
            i = _skip_ws(code, ann.end())
            if i < n and code[i] == '(':
                i = matching(code, i, '(', ')') + 1
            continue
        ident = IDENT.match(code, i)
        if ident:
            last_ident = ident.group(0)
            i = ident.end()
            continue
        return None
    return None


def body_span(code, params_open):
    """(start, end) of the body of the function whose parameter list opens at params_open: a block body's braces, or
    an expression body up to the end of its line or its first block, or None for a declaration without a body."""
    i = matching(code, params_open, '(', ')') + 1
    # The return type, a `where` clause: anything up to `{` or `=` at this level.
    depth = 0
    while i < len(code):
        ch = code[i]
        if ch in '(<[':
            depth += 1
        elif ch in ')>]':
            if ch == '>' and i > 0 and code[i - 1] == '-':
                i += 1
                continue
            depth -= 1
        elif depth <= 0 and ch == '{':
            return i, matching(code, i, '{', '}')
        elif depth <= 0 and ch == '=' and code[i + 1:i + 2] != '=':
            n = len(code)
            j = _skip_ws(code, i + 1)
            edepth = 0
            while j < n:
                c = code[j]
                if c in '([':
                    edepth += 1
                    j += 1
                elif c in ')]}' and edepth == 0:
                    return i, max(i, j - 1)
                elif c in ')]':
                    edepth -= 1
                    j += 1
                elif c == '{':
                    end = matching(code, j, '{', '}')
                    if edepth == 0:
                        after = _skip_ws(code, end + 1)
                        if code[after:after + 4] == 'else' and (
                            after + 4 == n or not (code[after + 4].isalnum() or code[after + 4] == '_')
                        ):
                            j = after + 4
                            continue
                        return i, end
                    j = end + 1
                elif c == '\n' and edepth == 0:
                    nxt = _skip_ws(code, j + 1)
                    if nxt < n and code[nxt] == '{':
                        j = nxt
                        continue
                    return i, j
                else:
                    j += 1
            return i, n
        elif depth <= 0 and ch == '}':  # an abstract or expect declaration: no body
            return None
        i += 1
    return None


def functions(source):
    """[(name, {'lines', 'remembers', 'effects'})] of every @Composable function in a Kotlin source, in order."""
    code = code_of(source)
    found = []
    skip_until = 0
    for match in COMPOSABLE.finditer(code):
        if match.start() < skip_until:
            continue
        decl = _declaration_after(code, match.end())
        if decl is None:
            continue
        name, params_open = decl
        skip_until = params_open
        span = body_span(code, params_open)
        if span is None:
            continue
        body = code[span[0]:span[1] + 1]
        found.append((name, {
            'lines': sum(1 for line in body.splitlines() if line.strip()),
            'remembers': len(REMEMBER.findall(body)),
            'effects': len(EFFECT.findall(body)),
        }))
    return found


def source_files(root):
    """Production Kotlin of every app module, the way the other Android ratchets read it (no test source sets)."""
    for group in MODULE_GROUPS:
        base = root / 'android' / group
        if not base.is_dir():
            continue
        for module in [base] if (base / 'src').is_dir() else sorted(base.iterdir()):
            if not module.is_dir() or not (module / 'src').is_dir():
                continue
            for source_set in sorted((module / 'src').iterdir()):
                if source_set.is_dir() and 'test' not in source_set.name.lower():
                    yield from sorted(source_set.rglob('*.kt'))


def scan(root):
    """{'<path>::<function>': counts} of every @Composable function; a second one of a name in a file is `::<name>#2`."""
    counts = {}
    for path in source_files(root):
        seen = {}
        source = path.read_text(encoding='utf-8')
        if 'Composable' not in source:  # bare or `@androidx.compose.runtime.Composable`
            continue
        for name, metrics in functions(source):
            seen[name] = seen.get(name, 0) + 1
            key = f'{path.relative_to(root).as_posix()}::{name}' + (f'#{seen[name]}' if seen[name] > 1 else '')
            counts[key] = metrics
    return counts


def over_caps(metrics):
    """The counts of a function that are over their caps: what its baseline entry holds."""
    return {metric: value for metric, value in metrics.items() if value > CAPS[metric]}


def baseline_of(current):
    return {'version': 1, 'functions': {key: over_caps(metrics) for key, metrics in sorted(current.items())
                                        if over_caps(metrics)}}


def regressions(current, baseline):
    """A count above its limit: the baseline's for the counts it lists, the cap for the others."""
    failures = []
    for key, metrics in sorted(current.items()):
        listed = baseline['functions'].get(key, {})
        rises = [f'{metric} {value} (limit {listed.get(metric, CAPS[metric])})' for metric, value in metrics.items()
                 if value > listed.get(metric, CAPS[metric])]
        if rises:
            failures.append(f'{key}: {", ".join(rises)}')
    return failures


def update_raises(current, baseline):
    """What --update-baseline would raise or add: a listed count that went up, or a count newly over its cap."""
    new = baseline_of(current)['functions']
    return [f'{key}: {metric} {value}' + (f', baseline {baseline["functions"][key][metric]}'
                                          if metric in baseline['functions'].get(key, {}) else ', not in the baseline')
            for key, metrics in sorted(new.items()) for metric, value in metrics.items()
            if value > baseline['functions'].get(key, {}).get(metric, CAPS[metric])]


def slack(current, baseline):
    """Baseline counts above the current ones, and entries whose function is gone or back under every cap."""
    notes = []
    for key, listed in sorted(baseline['functions'].items()):
        metrics = current.get(key)
        if metrics is None:
            notes.append(f'{key}: gone')
            continue
        lower = [f'{metric} {metrics[metric]} (baseline {value})' for metric, value in listed.items()
                 if metrics[metric] < value]
        if lower:
            notes.append(f'{key}: {", ".join(lower)}')
    return notes


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split('\n', 1)[0])
    parser.add_argument('--root', type=Path, default=ROOT, help='repository root')
    parser.add_argument('--baseline', type=Path, default=BASELINE, help='baseline file')
    parser.add_argument('--update-baseline', action='store_true',
                        help='accept lower counts and rewrite the baseline (refuses any rise or new entry)')
    args = parser.parse_args(argv)
    current = scan(args.root)
    baseline = json.loads(args.baseline.read_text()) if args.baseline.is_file() else None
    if baseline is not None and baseline.get('version') != 1:
        parser.error('baseline version does not match')
    if args.update_baseline:
        rises = update_raises(current, baseline) if baseline is not None else []
        if rises:
            print('Refusing to raise the Compose budget baseline (counts may only go down; split the function):\n'
                  + '\n'.join(rises))
            return 1
        args.baseline.write_text(json.dumps(baseline_of(current), indent=2, sort_keys=True) + '\n')
        print('Compose budget baseline written')
        return 0
    if baseline is None:
        parser.error('no baseline; run --update-baseline first')
    print(f'Compose budget: {len(current)} @Composable functions, {len(baseline["functions"])} over a cap in the '
          f'baseline (caps: {CAPS["lines"]} code lines, {CAPS["remembers"]} remembers, {CAPS["effects"]} effects)')
    notes = slack(current, baseline)
    if notes:
        print(f'{len(notes)} baseline entr{"y" if len(notes) == 1 else "ies"} above the current counts; lowering them '
              'is tidying anyone can do, not this change\'s job: python3 scripts/ci/lower_baselines.py')
    failures = regressions(current, baseline)
    if failures:
        print('\nOver the Compose budget (split the function: its state into a holder, its effects into a '
              'side-effect composable, its sheets and dialogs into their own composable; docs/android/android.md '
              '"Release shrinking"):\n' + '\n'.join(failures))
        return 1
    print('Compose budget check passed')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
