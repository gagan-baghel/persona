"""Swift that CI's Xcode 26.0 compiles but another Xcode miscompiles, crashes on or runs into a hang with
(docs/lessons/ios.md, "Minimum compiler"), plus the zero-count bans in BANS (#22564)."""

from pathlib import Path
import re
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "i18n"))
import apple_comments  # noqa: E402

# Swift 6.4 (Xcode 27.1) crashes in SILGen emitting the Objective-C thunk of a nonisolated async method that takes a
# bridged Foundation struct (URLRequest, URL, Date…) under the project's NonisolatedNonsendingByDefault (#1378). It
# happened in URLSession delegates twice (PushRelay.swift, then LocalProxies.swift); their completion-handler forms
# compile on both compilers. `@MainActor` and `@concurrent` methods compile too.
FUNC_ASYNC = re.compile(r"\bfunc\s+\w+\s*\((?P<params>[^{}]*?)\)\s*async\b")
DELEGATE = re.compile(r"\b(?:willPerformHTTPRedirection|willBeginDelayedRequest)\b")
BRIDGED = re.compile(r":\s*(?:URL|URLRequest|URLComponents|Date|UUID|IndexPath)\b")
SAFE = re.compile(r"@(?:MainActor|concurrent)\b")


# Patterns that are never right, each with why. All are at zero; there is no baseline.
BANS = {
    # Xcode 26.4-26.6 ship Swift 6.3 with the iOS 26 SDK, so a 6.0-6.3 guard is not an SDK check; the iOS 27 SDK is
    # `compiler(>=6.4)`, with the old behaviour under `#else` (#453).
    "compiler-guard-below-6.4": (re.compile(r"#if\s+compiler\s*\(\s*>=\s*6\.[0-3]\b"),
                                 "guard new-SDK symbols with `#if compiler(>=6.4)` and keep the old behaviour in `#else`"),
    # The async forms of UNUserNotificationCenterDelegate's methods are called off the main actor and crash or hang
    # the app on a notification tap; the completion-handler forms with DispatchQueue.main.async work.
    "async-notification-delegate": (re.compile(r"\bfunc\s+userNotificationCenter\s*\([^{}]*?\)\s*async\b"),
                                    "use the completion-handler form of the UNUserNotificationCenterDelegate method"),
    # Toggling the tab bar's visibility changes the safe area and relays out the whole page on the first frame of a
    # finger-following drag; fade it with UIKit alpha instead (docs/apple/ios.md).
    "tab-bar-visibility": (re.compile(r"\.\s*toolbarVisibility\s*\([^()]*\bfor\s*:\s*\.tabBar\b"),
                           "fade the tab bar with UIKit alpha instead of toggling .toolbarVisibility(_, for: .tabBar)"),
    # A system glass button style applied to `Button(configuration)` inside a ButtonStyle recurses until the stack
    # overflows (Styling.swift; `Menu(configuration).buttonStyle(.glass)` in a MenuStyle is fine).
    "glass-in-button-style": (re.compile(r"\bButton\s*\(\s*configuration\s*\)\s*\.\s*buttonStyle\s*\(\s*\.glass"),
                              "never wrap `Button(configuration)` in a system glass style inside a ButtonStyle"),
}


def banned(src: str) -> list[tuple[str, int]]:
    """(ban, line) for each banned pattern in one Swift file, comments ignored."""
    code = without_comments(src)
    return sorted(((name, code.count("\n", 0, m.start()) + 1)
                   for name, (pattern, _) in BANS.items() for m in pattern.finditer(code)), key=lambda x: (x[1], x[0]))


def without_comments(src: str) -> str:
    """The source with its comments blanked out, lines kept."""
    out = list(src)
    for start, end in apple_comments.c_comments(src):
        for i in range(start, end):
            if out[i] != "\n":
                out[i] = " "
    return "".join(out)


def traps(src: str) -> list[int]:
    """The lines where a function Xcode 27.1 cannot compile starts."""
    code = without_comments(src)
    found = []
    for m in FUNC_ASYNC.finditer(code):
        # Its attributes and modifiers: back to where the declaration before it ended.
        head = code[max(code.rfind(c, 0, m.start()) for c in "{};") + 1:m.start()]
        if SAFE.search(head):
            continue
        params = m.group("params")
        if DELEGATE.search(params) or ("@objc" in head and BRIDGED.search(params)):
            found.append(code.count("\n", 0, m.start()) + 1)
    return found


class AppleCompilerTrapTests(unittest.TestCase):
    def test_none_in_the_apple_sources(self):
        found = [
            f"{Path(path).relative_to(ROOT).as_posix()}:{line}"
            for path in apple_comments.sources() if path.endswith(".swift")
            for line in traps(Path(path).read_text(errors="replace"))
        ]
        self.assertEqual(found, [], "Xcode 27.1 crashes compiling these (#1378): use the completion-handler form")

    def test_no_banned_patterns(self):
        found = [
            f"{Path(path).relative_to(ROOT).as_posix()}:{line} {name}: {BANS[name][1]}"
            for path in apple_comments.sources() if path.endswith(".swift")
            and "Tests" not in Path(path).relative_to(ROOT).parts[1]
            for name, line in banned(Path(path).read_text(errors="replace"))
        ]
        self.assertEqual(found, [])

    def test_bans(self):
        self.assertEqual(banned("#if compiler(>=6.3)\nx\n#endif"), [("compiler-guard-below-6.4", 1)])
        self.assertEqual(banned("#if compiler(>=6.4)\nx\n#else\ny\n#endif\n// #if compiler(>=6.2)"), [])
        self.assertEqual(banned("nonisolated func userNotificationCenter(_ c: UNUserNotificationCenter,\n"
                                "    didReceive r: UNNotificationResponse) async {}"), [("async-notification-delegate", 1)])
        self.assertEqual(banned("nonisolated func userNotificationCenter(_ c: UNUserNotificationCenter, didReceive r: "
                                "UNNotificationResponse, withCompletionHandler done: @escaping () -> Void) {}"), [])
        self.assertEqual(banned(".toolbarVisibility(hidden ? .hidden : .visible, for: .tabBar)"), [("tab-bar-visibility", 1)])
        self.assertEqual(banned(".toolbar(picked == nil ? .automatic : .hidden, for: .tabBar)"), [])
        self.assertEqual(banned(".toolbarVisibility(.hidden, for: .navigationBar)"), [])
        self.assertEqual(banned("Button(configuration).buttonStyle(.glass)"), [("glass-in-button-style", 1)])
        self.assertEqual(banned("Button(configuration)\n    .buttonStyle(.glassProminent)"), [("glass-in-button-style", 1)])
        self.assertEqual(banned("Menu(configuration).buttonStyle(.glass)"), [])

    def test_what_is_found_and_what_is_not(self):
        redirect = "willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest"
        self.assertEqual(traps(f"/* a\nblock */\nfunc urlSession(_ s: URLSession, task: URLSessionTask, {redirect}) async -> URLRequest? {{ nil }}"), [3])
        self.assertEqual(traps("func urlSession(_ s: URLSession, task: URLSessionTask,\n    willBeginDelayedRequest request: URLRequest) async -> (URLSession.DelayedRequestDisposition, URLRequest?) { (.continueLoading, nil) }"), [1])
        self.assertEqual(traps("@objc func open(_ url: URL) async {}"), [1])
        # The completion-handler form, a comment that names the method, and the isolations that compile.
        self.assertEqual(traps(f"func urlSession(_ s: URLSession, task: URLSessionTask, {redirect},\n    completionHandler: @escaping @Sendable (URLRequest?) -> Void) {{ completionHandler(nil) }}"), [])
        self.assertEqual(traps("// willPerformHTTPRedirection: see below\nfunc load(_ id: String) async {}"), [])
        self.assertEqual(traps(f"@MainActor func download(_ d: WKDownload, {redirect}) async -> WKDownload.RedirectPolicy {{ .allow }}"), [])
        self.assertEqual(traps(f"@concurrent func urlSession(_ s: URLSession, task: URLSessionTask, {redirect}) async -> URLRequest? {{ nil }}"), [])
        self.assertEqual(traps("@objc func open(_ name: String) async {}"), [])


if __name__ == "__main__":
    unittest.main()
