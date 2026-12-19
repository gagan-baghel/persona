#!/usr/bin/env python3
"""Calls that cost milliseconds each time a view redraws, or that are never right, may not grow in the Apple sources
(docs/apple/performance.md, "Automated checks"): localization lookups with an explicit locale (P4), frame-rate
timelines that never pause (P9), `UserDefaults.synchronize()` (P2) and formatters created outside a `static`
(P4). Every `NSCache` also sets a bound (P11), with no baseline.

This is a ratchet: each file has a committed count per pattern (apple_perf_baseline.json) that may stay the same or go
down, never up, and a file with no entry starts at zero. A call that is known to be fine does not count when its line
carries `// perf-ok: <reason>` (the reason must be non-empty), for example
`// perf-ok: resolved once per locale`. Comments are ignored.

The calls that block the thread they run on (Photos fetches, keychain reads, file reads, directory listings, image
decodes) were counted here wherever they were written, because telling the main actor from a background task needs
more than a regex. scripts/test/isolation-lint.sh now reads the isolation of the code around each of them and counts
a call only on the main actor or where it cannot tell (#4262); `// perf-ok:` means nothing to it.

  python3 scripts/test/test_apple_perf_patterns.py            run the check (unittest)
  python3 scripts/test/test_apple_perf_patterns.py --update   rewrite the baseline downward after removing calls
  python3 scripts/test/test_apple_perf_patterns.py --list     print every counted call, file:line
"""
from collections import Counter
import json
from pathlib import Path
import re
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "i18n"))
import apple_comments  # noqa: E402

BASELINE = Path(__file__).resolve().with_name("apple_perf_baseline.json")
ESCAPE = re.compile(r"//\s*perf-ok:\s*\S")

# Rule ids match docs/apple/performance.md.
PATTERNS = {
    # P2: never needed, and it blocks on the defaults daemon.
    "defaults-synchronize": re.compile(r"\bUserDefaults\b[^\n]*\.\s*synchronize\s*\(\s*\)"),
    # P4: a localization lookup with an explicit locale reads the string tables on every call (1-2 ms; #5438).
    # `interfaceText(_:)` is one; its declaration is not a call.
    "localized-lookup": re.compile(r"(?<!func )\binterfaceText\s*\(|\bString\s*\(\s*localized:[^\n]*\blocale\s*:"),
    # P7: a view's frame in the window changes on every frame its page slides (the shell's strip, a sheet, a drag), so
    # state written from one is written, and its readers drawn, on each of them (#5438).
    "window-frame": re.compile(r"\.\s*frame\s*\(\s*in\s*:\s*\.global\s*\)"),
    # P4: a Foundation formatter is expensive to create; keep one in a `static let` (or use a FormatStyle). One created
    # on a `static let` / `static var` line, or in the closure that initializes one, does not count (STATIC_AROUND).
    "formatter-instance": re.compile(r"\b(?:DateFormatter|NumberFormatter|ByteCountFormatter|ISO8601DateFormatter|"
                                     r"DateComponentsFormatter|RelativeDateTimeFormatter|MeasurementFormatter)\s*\(\s*\)"),
    # P9: a frame-rate timeline that never pauses.
    "unpaused-animation": re.compile(r"\bTimelineView\s*\(\s*\.animation(?:\s*\((?![^()\n]*\bpaused\s*:)[^()\n]*\))?\s*\)"),
}

STATIC_AROUND = re.compile(r"\b(?:static|lazy)\s+(?:let|var)\b")
STATIC_LOOKBACK = 3  # lines above a formatter still taken as its static initializer closure

# P11: every NSCache sets totalCostLimit or countLimit, on the property or in the closure that creates it.
CACHE_DECL = re.compile(r"\b(?:let|var)\s+(\w+)\s*(?::\s*NSCache\s*<[^=\n]*>\s*)?=\s*(\{|NSCache\s*<)")
CACHE_LIMIT = re.compile(r"\.\s*(?:totalCostLimit|countLimit)\s*=")

# Test targets and tooling: they run on purpose where they run and ship nothing.
SKIP_PARTS = {"PersonaTests", "PersonaUITests", "PersonaWatchTests", "Tests", "verify"}


def blank_comments(src):
    """The source with its comments blanked out, lines kept."""
    out = list(src)
    for start, end in apple_comments.c_comments(src):
        for i in range(start, end):
            if out[i] != "\n":
                out[i] = " "
    return "".join(out)


def calls(src):
    """(rule, line) for each counted call in one Swift file."""
    raw = src.splitlines()
    code = blank_comments(src)
    found = []
    for rule, pattern in PATTERNS.items():
        for m in pattern.finditer(code):
            line = code.count("\n", 0, m.start()) + 1
            if ESCAPE.search(raw[line - 1]):
                continue
            if rule == "formatter-instance" and any(
                    STATIC_AROUND.search(row) for row in code.splitlines()[max(0, line - 1 - STATIC_LOOKBACK):line]):
                continue
            found.append((rule, line))
    return sorted(found, key=lambda x: (x[1], x[0]))


def unbounded_caches(src):
    """(name, line) for each NSCache property that never gets a totalCostLimit or countLimit."""
    code = blank_comments(src)
    out = []
    for m in CACHE_DECL.finditer(code):
        name, start = m.group(1), m.group(2)
        if start == "{":
            body_end = code.find("}()", m.end())
            body = code[m.end():body_end if body_end >= 0 else len(code)]
            if "NSCache" not in code[m.start():m.end()] + body[:200]:
                continue  # a closure that makes something else
            if CACHE_LIMIT.search(body):
                continue
        if re.search(rf"\b{re.escape(name)}\s*{CACHE_LIMIT.pattern}", code):
            continue
        out.append((name, code.count("\n", 0, m.start()) + 1))
    return out


def swift_files():
    for path in apple_comments.sources():
        p = Path(path)
        rel = p.relative_to(ROOT)
        if p.suffix == ".swift" and not SKIP_PARTS.intersection(rel.parts) and not rel.parts[1].endswith("Tests"):
            yield rel


def scan():
    """{file: {rule: count}} and the call sites behind it."""
    counts, sites = {}, []
    for rel in swift_files():
        found = calls((ROOT / rel).read_text(encoding="utf-8", errors="replace"))
        if found:
            counts[rel.as_posix()] = dict(sorted(Counter(rule for rule, _ in found).items()))
            sites += [f"{rel.as_posix()}:{line} {rule}" for rule, line in found]
    return dict(sorted(counts.items())), sites


def load_baseline():
    return json.loads(BASELINE.read_text(encoding="utf-8"))


def compare(counts, baseline):
    """(grown, shrunk): lines describing files over their baseline, and under it."""
    grown, shrunk = [], []
    for f in sorted(set(counts) | set(baseline)):
        now, was = counts.get(f, {}), baseline.get(f, {})
        for rule in sorted(set(now) | set(was)):
            n, w = now.get(rule, 0), was.get(rule, 0)
            if n > w:
                grown.append(f"{f}: {rule} {w} -> {n}")
            elif n < w:
                shrunk.append(f"{f}: {rule} {w} -> {n}")
    return grown, shrunk


def update():
    counts, _ = scan()
    baseline = load_baseline()
    grown, _ = compare(counts, baseline)
    if grown:
        print("refusing to raise the baseline (take the call out, or mark a verified one `// perf-ok: <reason>`):")
        print("\n".join(grown))
        return 1
    BASELINE.write_text(json.dumps(counts, indent=1, ensure_ascii=False) + "\n", encoding="utf-8")
    print(f"apple perf baseline: {sum(sum(r.values()) for r in counts.values())} calls in {len(counts)} files")
    return 0


class ApplePerfPatternTests(unittest.TestCase):
    def test_no_file_grows_its_counted_calls(self):
        counts, _ = scan()
        grown, shrunk = compare(counts, load_baseline())
        self.assertEqual(grown, [], "a per-call localization lookup, a formatter created outside a static, a read of a "
                         "window frame, an unpaused animation timeline or a UserDefaults.synchronize() was added "
                         "(docs/apple/performance.md, rules P2, P4, P7, P9): cache the lookup per locale, keep the "
                         "formatter in a `static let` or use a FormatStyle, measure in the page's own space or keep the "
                         "frame unobserved, pause the timeline, drop the call, or mark a verified one `// perf-ok: <reason>`")
        self.assertEqual(shrunk, [], "fewer counted calls than the baseline: run "
                         "python3 scripts/test/test_apple_perf_patterns.py --update and commit the baseline")

    def test_every_nscache_is_bounded(self):
        found = [f"{rel}:{line} {name}" for rel in swift_files()
                 for name, line in unbounded_caches((ROOT / rel).read_text(encoding="utf-8", errors="replace"))]
        self.assertEqual(found, [], "an NSCache without a bound (docs/apple/performance.md, rule P11): set its "
                         "totalCostLimit (with a cost per object) or countLimit")

    def test_what_is_a_bounded_cache(self):
        self.assertEqual(unbounded_caches("private let images = NSCache<NSString, UIImage>()"), [("images", 1)])
        self.assertEqual(unbounded_caches("let images = NSCache<NSString, UIImage>()\ninit() { images.countLimit = 6 }"), [])
        self.assertEqual(unbounded_caches("static let c: NSCache<NSString, UIImage> = {\n let c = NSCache<NSString, UIImage>()\n"
                                          " c.totalCostLimit = 96 << 20\n return c\n}()"), [])
        self.assertEqual(unbounded_caches("static let c: NSCache<NSString, UIImage> = {\n let c = NSCache<NSString, UIImage>()\n"
                                          " return c\n}()"), [("c", 1), ("c", 2)])
        self.assertEqual(unbounded_caches("let x = { 1 }()\n// let c = NSCache<A, B>()"), [])

    def test_what_counts(self):
        self.assertEqual(calls("UserDefaults.standard.synchronize()"), [("defaults-synchronize", 1)])
        self.assertEqual(calls("x\nUserDefaults.standard.synchronize()"), [("defaults-synchronize", 2)])
        self.assertEqual(calls('// UserDefaults.standard.synchronize()\n/* interfaceText("Done") */'), [])
        self.assertEqual(calls(".onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { r in }"), [("window-frame", 1)])
        self.assertEqual(calls("let f = g.frame( in: .global )"), [("window-frame", 1)])
        self.assertEqual(calls("$0.frame(in: .named(space))\n$0.frame(in: .local)"), [])
        self.assertEqual(calls("$0.frame(in: .global).minY // perf-ok: only y, and the box is unobserved"), [])
        self.assertEqual(calls("TimelineView(.animation) { c in }"), [("unpaused-animation", 1)])
        self.assertEqual(calls("TimelineView(.animation(minimumInterval: 1 / 30)) { c in }"), [("unpaused-animation", 1)])
        self.assertEqual(calls("TimelineView(.animation(minimumInterval: 1 / 60, paused: still)) { c in }"), [])
        self.assertEqual(calls("TimelineView(.periodic(from: .now, by: 1)) { c in }"), [])
        self.assertEqual(calls('Text(interfaceText("Needs You"))'), [("localized-lookup", 1)])
        self.assertEqual(calls("nonisolated func interfaceText(_ resource: LocalizedStringResource) -> String {"), [])
        self.assertEqual(calls('let s = String(localized: "Done", locale: .interface)'), [("localized-lookup", 1)])
        self.assertEqual(calls('let s = String(localized: "Done")'), [])
        self.assertEqual(calls('let s = interfaceText("Done") // perf-ok: resolved once per locale, StateName.text'), [])
        self.assertEqual(calls('let s = interfaceText("Done") // perf-ok:'), [("localized-lookup", 1)])
        self.assertEqual(calls("var body: some View { let f = DateFormatter()\n Text(f.string(from: d)) }"), [("formatter-instance", 1)])
        self.assertEqual(calls("let f = ISO8601DateFormatter() // perf-ok: once per import"), [])
        self.assertEqual(calls("private static let day = DateFormatter()"), [])
        self.assertEqual(calls("static let short: DateFormatter = {\n    let f = DateFormatter()\n    f.dateStyle = .short\n    return f\n}()"), [])
        self.assertEqual(calls("let n = NumberFormatter.localizedString(from: 3, number: .decimal)"), [])

    def test_thread_dependent_calls_belong_to_the_isolation_lint(self):
        # Counted by scripts/test/isolation-lint.sh from the isolation of the code around them, not here; what counts
        # as one is pinned in scripts/test/isolation-lint/Tests/IsolationLintTests/RuleAndProjectTests.swift.
        self.assertEqual(calls("let r = PHAsset.fetchAssets(with: o)\nlet d = try Data(contentsOf: url)\n"
                               "let i = UIImage(data: d)\nSecItemCopyMatching(q as CFDictionary, &out)\n"
                               "try fm.contentsOfDirectory(at: u, includingPropertiesForKeys: nil)"), [])
        self.assertEqual(set(PATTERNS), {"defaults-synchronize", "formatter-instance", "localized-lookup",
                                          "unpaused-animation", "window-frame"})

    def test_compare(self):
        self.assertEqual(compare({"a": {"x": 2}}, {"a": {"x": 1}}), (["a: x 1 -> 2"], []))
        self.assertEqual(compare({"b": {"x": 1}}, {}), (["b: x 0 -> 1"], []))
        self.assertEqual(compare({}, {"a": {"x": 1}}), ([], ["a: x 1 -> 0"]))
        self.assertEqual(compare({"a": {"x": 1}}, {"a": {"x": 1}}), ([], []))


if __name__ == "__main__":
    if sys.argv[1:] == ["--update"]:
        sys.exit(update())
    if sys.argv[1:] == ["--list"]:
        print("\n".join(scan()[1]))
        sys.exit(0)
    unittest.main()
