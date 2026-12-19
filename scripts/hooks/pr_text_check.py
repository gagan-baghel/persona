#!/usr/bin/env python3
"""The PR text rules scripts/hooks/merge-pr.sh enforces before it merges (#22564).

  python3 scripts/hooks/pr_text_check.py --repo <owner/repo> --title-file <file> --body-file <file> [--bot] [--release]

1. The body links an issue of this repository (docs/operations/development-workflow.md, step 6): a keyword (fix, fixes,
   fixed, close, closes, closed, resolve, resolves, resolved, ref, refs, any case) then `#N` or `<owner/repo>#N`, or a
   link to one of its issues. Code blocks, code spans and HTML comments do not count. The parser is the one of
   .github/workflows/pr-needs-issue.yml, ported; scripts/test/test_merge_pr_sh.py runs both on the same bodies.
   PRs opened by a bot (--bot) and release PRs (--release, verified by their own gate) are exempt.
2. Title and body are English: no Chinese, Japanese or Korean letters outside what quotes data, which is code spans,
   fenced code blocks, HTML comments and text in double quotes ("...", “...”) or corner brackets (「...」, 『...』).

Exit codes: 0 both hold, 1 one fails (a line per problem), 2 bad arguments.
"""
import argparse
import re
import sys

FENCE = re.compile(r"^[ \t>]*(`{3,}|~{3,})(.*)$")
INLINE_CODE = re.compile(r"(?<!`)(`+)(?!`)((?:(?!\n[ \t]*\n)[\s\S])*?[^`])\1(?!`)")
COMMENT = re.compile(r"<!--[\s\S]*?-->")
QUOTED = re.compile(r'"[^"\n]*"|“[^”\n]*”|「[^」\n]*」|『[^』\n]*』')
# Han (with extensions and compatibility ideographs), kana and Hangul: letters, not punctuation.
CJK = re.compile("[\u1100-\u11ff\u3040-\u30ff\u3130-\u318f\u31f0-\u31ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7af"
                 "\uf900-\ufaff\uff66-\uff9d\U00020000-\U0003134f]")


def strip_code(text):
    """The text without what GitHub reads no references from: fenced code blocks (an unclosed fence runs to the end),
    HTML comments and inline code spans. Same as stripCode in pr-needs-issue.yml."""
    kept, fence = [], None
    for line in re.split(r"\r?\n", text):
        m = FENCE.match(line)
        if fence:
            if m and m.group(1)[0] == fence[0] and len(m.group(1)) >= len(fence) and m.group(2).strip() == "":
                fence = None
            continue
        if m and not (m.group(1)[0] == "`" and "`" in m.group(2)):
            fence = m.group(1)
            continue
        kept.append(line)
    return INLINE_CODE.sub(" ", COMMENT.sub(" ", "\n".join(kept)))


def linked_issues(body, owner, repo):
    """The issue numbers the body links, sorted. Same as linkedIssues in pr-needs-issue.yml."""
    text = strip_code(body or "")
    this = re.escape(owner) + "/" + re.escape(repo)
    keyword = re.compile(r"\b(?:fix(?:e[sd])?|close[sd]?|resolve[sd]?|refs?)(?::\s*|\s+)(?:%s)?#(\d+)\b" % this,
                         re.IGNORECASE)
    link = re.compile(r"\bhttps?://(?:www\.)?github\.com/%s/issues/(\d+)\b" % this, re.IGNORECASE)
    return sorted({int(m.group(1)) for pattern in (keyword, link) for m in pattern.finditer(text)})


def cjk_lines(text):
    """(line number, line) for each line with CJK letters outside code, comments and quotes."""
    # Code goes first, line by line so numbers stay right: blank out fenced blocks and keep every line.
    lines, fence = [], None
    for line in re.split(r"\r?\n", text):
        m = FENCE.match(line)
        if fence:
            if m and m.group(1)[0] == fence[0] and len(m.group(1)) >= len(fence) and m.group(2).strip() == "":
                fence = None
            lines.append("")
            continue
        if m and not (m.group(1)[0] == "`" and "`" in m.group(2)):
            fence = m.group(1)
            lines.append("")
            continue
        lines.append(line)
    blank = lambda m: re.sub(r"[^\n]", " ", m.group(0))  # noqa: E731 - keeps the line breaks
    rest = QUOTED.sub(blank, INLINE_CODE.sub(blank, COMMENT.sub(blank, "\n".join(lines))))
    original = re.split(r"\r?\n", text)
    return [(n, original[n - 1].strip()) for n, line in enumerate(rest.split("\n"), 1) if CJK.search(line)]


def problems(repo, title, body, bot=False, release=False):
    owner, _, name = repo.partition("/")
    found = []
    if not (bot or release) and not linked_issues(body, owner, name):
        found.append("the description links no issue: add a line `Fixes #<n>`, `Closes #<n>` or `Refs #<n>` (in code or "
                     "a comment it does not count; docs/operations/development-workflow.md, step 6)")
    for where, text in (("title", title), ("description", body)):
        for number, line in cjk_lines(text):
            found.append("the {0} is not English{1}: {2}".format(
                where, "" if where == "title" else " (line {0})".format(number), line[:120]))
    if any(p.startswith("the title is not") or p.startswith("the description is not") for p in found):
        found.append("PR titles and descriptions are English; quote data in `code`, a fenced block or \"double quotes\"")
    return found


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--repo", required=True, help="owner/repo the PR belongs to")
    parser.add_argument("--title-file", required=True)
    parser.add_argument("--body-file", required=True)
    parser.add_argument("--bot", action="store_true", help="the PR was opened by a bot: no issue link needed")
    parser.add_argument("--release", action="store_true", help="a release PR: no issue link needed")
    args = parser.parse_args(argv)
    if not re.fullmatch(r"[^/\s]+/[^/\s]+", args.repo):
        parser.error("--repo must be owner/repo")
    texts = []
    for path in (args.title_file, args.body_file):
        with open(path, encoding="utf-8", newline="") as source:
            texts.append(source.read())
    found = problems(args.repo, texts[0], texts[1], args.bot, args.release)
    for line in found:
        print("merge-pr: " + line, file=sys.stderr)
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
