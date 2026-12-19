#!/usr/bin/env python3
"""The Apple sources' code comments are in English (#5055, CLAUDE.md "Conventions").

  apple_comments.py check            no comment under apple/ has Chinese or Japanese text outside corner brackets
  apple_comments.py strip <file>     prints the file's code with its comments removed (to check that a comment-only
                                     change left the code as it was: compare the output before and after)

Inside paired U+300C/U+300D corner brackets the original text stays: a documentation heading or text the code must
match word for word (hub output, a prompt, a test's expected UI string). Swift, Objective-C and JavaScript comments
(`//`, `/* */`, nested), `#` comments in YAML and shell, `<!-- -->` in HTML are checked; string literals are not
comments (the UI strings are checked by apple_l10n.py).
"""

import io
import os
from pathlib import PurePath
import re
import sys
import tokenize

ROOT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".."))
APPLE = os.path.join(ROOT, "apple")
CJK = re.compile(r"[぀-ヿ㐀-䶿一-鿿豈-﫿ｦ-ﾟ]")
QUOTED = re.compile(r"「[^」\n]*」")
C_LIKE = (".swift", ".m", ".h", ".mm", ".c", ".js", ".ts")
HASH = (".yml", ".yaml", ".sh", ".py")
HTML = (".html",)
SKIP_DIRS = {".build", "DerivedData", "build", "node_modules", ".swiftpm"}
JS_REGEX_KEYWORDS = frozenset({
    "return", "case", "throw", "else", "do", "typeof", "yield", "await",
    "in", "of", "void", "delete", "new",
})
JS_REGEX_PRECEDERS = set("([{=,:;!?&|+-*%^~<>}")


def c_comments(src, path=".swift"):
    """The (start, end) spans of the comments in Swift / C-like source; string literals (raw, multi-line, with
    interpolations that hold strings and comments of their own) are skipped."""
    spans, n = [], len(src)
    js = path.endswith((".js", ".ts"))
    swift = path.endswith(".swift")

    def swift_string(i):
        j = i
        while j < n and src[j] == "#":
            j += 1
        hashes = j - i
        multi = src.startswith('"""', j)
        close = ('"""' if multi else '"') + "#" * hashes
        esc = "\\" + "#" * hashes
        k = j + (3 if multi else 1)
        while k < n:
            if src.startswith(esc, k):
                m = k + len(esc)
                if m < n and src[m] == "(":
                    k = code(m + 1, ")")
                    continue
                k = m + 1
                continue
            if src.startswith(close, k):
                return k + len(close)
            if not multi and src[k] == "\n":
                return k
            k += 1
        return k

    def quoted(i):
        quote = src[i]
        k = i + 1
        while k < n:
            if src[k] == "\\":
                k += 2
                continue
            if src[k] == quote:
                return k + 1
            if src[k] == "\n":
                return k
            k += 1
        return k

    def js_template(i):
        k = i + 1
        while k < n:
            if src[k] == "\\":
                k += 2
                continue
            if src.startswith("${", k):
                k = code(k + 2, "}")
                continue
            if src[k] == "`":
                return k + 1
            k += 1
        return k

    def js_regex(i):
        k = i + 1
        in_class = False
        while k < n and src[k] != "\n":
            ch = src[k]
            if ch == "\\":
                k += 2
                continue
            if ch == "[":
                in_class = True
            elif ch == "]":
                in_class = False
            elif ch == "/" and not in_class:
                k += 1
                while k < n and src[k].isalpha():
                    k += 1
                return k
            k += 1
        return i + 1

    def c_char(i):
        if i > 0 and (src[i - 1].isalnum() or src[i - 1] == "_"):
            for p in ("u8", "L", "u", "U"):
                start = i - len(p)
                if start >= 0 and src[start:i] == p and (
                    start == 0 or not (src[start - 1].isalnum() or src[start - 1] == "_")
                ):
                    break
            else:
                return i + 1
        k = i + 1
        while k < n and src[k] != "\n":
            if src[k] == "\\":
                k += 2
                continue
            if src[k] == "'":
                return k + 1
            k += 1
        return i + 1

    def code(i, stop=None):
        open_ch = "(" if stop == ")" else ("{" if stop == "}" else None)
        depth = 0
        prev_token = "expr"
        while i < n:
            c = src[i]
            if src.startswith("//", i):
                j = src.find("\n", i)
                j = n if j < 0 else j
                spans.append((i, j))
                i = j
                continue
            if src.startswith("/*", i):
                start, d, i = i, 1, i + 2
                while i < n and d:
                    if swift and src.startswith("/*", i):
                        d, i = d + 1, i + 2
                    elif src.startswith("*/", i):
                        d, i = d - 1, i + 2
                    else:
                        i += 1
                spans.append((start, i))
                continue
            if js:
                if c in "\"'":
                    i = quoted(i)
                    prev_token = "value"
                    continue
                if c == "`":
                    i = js_template(i)
                    prev_token = "value"
                    continue
                if c == "/" and prev_token == "expr":
                    end = js_regex(i)
                    if end > i + 1:
                        i = end
                        prev_token = "value"
                        continue
            elif swift:
                if c == '"' or (c == "#" and re.match(r'#+"', src[i:i + 8])):
                    i = swift_string(i)
                    continue
            else:
                if c == '"':
                    i = quoted(i)
                    continue
                if c == "'":
                    i = c_char(i)
                    continue
            if stop:
                if c == open_ch:
                    depth += 1
                elif c == stop:
                    if depth == 0:
                        return i + 1
                    depth -= 1
            if js and not c.isspace():
                if c.isalpha() or c in "_$":
                    j = i + 1
                    while j < n and (src[j].isalnum() or src[j] in "_$"):
                        j += 1
                    prev_token = "expr" if src[i:j] in JS_REGEX_KEYWORDS else "value"
                    i = j
                    continue
                if c.isdigit() or c in ")]":
                    prev_token = "value"
                elif c in "+-" and i + 1 < n and src[i + 1] == c:
                    prev_token = "value"
                    i += 2
                    continue
                elif c in JS_REGEX_PRECEDERS or c == "/":
                    prev_token = "expr"
                else:
                    prev_token = "value"
            i += 1
        return i

    code(0)
    return spans


def python_comments(src):
    """Comment (start, end) spans in Python source via the standard tokenizer."""
    line_starts = [0]
    for line in src.splitlines(keepends=True):
        line_starts.append(line_starts[-1] + len(line))
    spans = []
    try:
        for tok in tokenize.generate_tokens(io.StringIO(src).readline):
            if tok.type == tokenize.COMMENT:
                start = line_starts[tok.start[0] - 1] + tok.start[1]
                end = line_starts[tok.end[0] - 1] + tok.end[1]
                spans.append((start, end))
    except (tokenize.TokenError, IndentationError):
        pass
    return spans


def hash_comments(src, path=".yml"):
    """`#` comments of YAML, shell, and Python: outside quotes (and multi-line strings for Python)."""
    if path.endswith(".py"):
        return python_comments(src)
    yaml = path.endswith((".yml", ".yaml"))
    shell = path.endswith(".sh")
    spans, pos = [], 0
    for line in src.splitlines(keepends=True):
        quote = None
        k, m = 0, len(line)
        while k < m:
            c = line[k]
            if quote == '"':
                if c == "\\":
                    k += 2
                    continue
                if c == '"':
                    quote = None
            elif quote == "'":
                if yaml and k + 1 < m and c == "'" and line[k + 1] == "'":
                    k += 2
                    continue
                if c == "'":
                    quote = None
            elif shell and c == "\\":
                k += 2
                continue
            elif c in "\"'" and (not yaml or k == 0 or line[k - 1] in " \t:,[]{}"):
                quote = c
            elif c == "#" and (k == 0 or line[k - 1].isspace()):
                spans.append((pos + k, pos + len(line.rstrip("\n"))))
                break
            k += 1
        pos += len(line)
    return spans


def html_comments(src):
    return [m.span() for m in re.finditer(r"<!--.*?-->", src, re.S)]


def comments(path, src):
    if path.endswith(C_LIKE):
        return c_comments(src, path)
    if path.endswith(HASH):
        return hash_comments(src, path)
    if path.endswith(HTML):
        return html_comments(src)
    return []


def offending(text):
    return bool(CJK.search(QUOTED.sub("", text)))


def problems(path, src):
    """`line: comment` for each comment with Chinese / Japanese text outside paired corner brackets."""
    out = []
    for s, e in comments(path, src):
        text = src[s:e]
        if offending(text):
            out.append(f"{src.count(chr(10), 0, s) + 1}: {text.strip().splitlines()[0][:120]}")
    return out


def strip(src, path=".swift"):
    spans, parts, p = comments(path, src), [], 0
    for s, e in spans:
        parts.append(src[p:s])
        p = e
    parts.append(src[p:])
    return "".join(parts)


def sources():
    for root, dirs, files in os.walk(APPLE):
        dirs[:] = sorted(d for d in dirs if d not in SKIP_DIRS)
        for f in sorted(files):
            if f.endswith(C_LIKE + HASH + HTML):
                yield os.path.join(root, f)


def check():
    bad = 0
    for path in sources():
        with open(path, encoding="utf-8", errors="replace") as fh:
            found = problems(path, fh.read())
        for p in found:
            print(f"{PurePath(os.path.relpath(path, ROOT)).as_posix()}:{p}")
        bad += len(found)
    if bad:
        print(f"\n{bad} comment(s) under apple/ have Chinese / Japanese text outside 「…」: write them in English "
              "(keep 「…」 only for a Chinese doc heading that still exists, which test_doc_sections.py checks, or text the "
              "code matches word for word).")
        return 1
    print("OK: the comments under apple/ are in English")
    return 0


def main(argv):
    if len(argv) >= 2 and argv[1] == "check":
        return check()
    if len(argv) == 3 and argv[1] == "strip":
        with open(argv[2], encoding="utf-8") as fh:
            sys.stdout.write(strip(fh.read(), argv[2]))
        return 0
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
