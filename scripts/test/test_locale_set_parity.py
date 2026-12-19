#!/usr/bin/env python3
"""Every localized catalog ships the same set of languages as the hub (docs/protocol/i18n.md, "Adding a language").

The hub's `server/internal/i18n/locales/<code>/` directories are the reference set, which must include en, zh-Hans
and ja. The web locales, Android's `android/i18n/*.properties` languages and every Android `res/` directory with
string resources, every Apple String Catalog (`*.xcstrings`) and every HarmonyOS `resources/` directory with
localized strings must carry exactly that set. Run directly to print the problems, or under unittest.
"""
import json
import os
from pathlib import Path
import re
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
REQUIRED = {"en", "zh-Hans", "ja"}
SKIP_DIRS = {".git", "node_modules", "build", ".gradle", "DerivedData", ".build", "oh_modules", "dist", ".cxx"}
STRING_RESOURCE = re.compile(rb"<(string|plurals|string-array)\b")
HARMONY_QUALIFIERS = {"en_US": "en", "zh_CN": "zh-Hans", "ja_JP": "ja"}


def walk(root):
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        for name in filenames:
            yield Path(dirpath) / name


def subdirs(path):
    return {p.name for p in path.iterdir() if p.is_dir()} if path.is_dir() else set()


def android_languages(root):
    """Language code -> Android values directory, from android/i18n/<code>.properties."""
    out = {}
    for prop in sorted((root / "android" / "i18n").glob("*.properties")):
        for line in prop.read_text(encoding="utf-8").splitlines():
            if line.startswith("resources="):
                out[prop.stem] = line.split("=", 1)[1].strip()
    return out


def problems(root):
    root = Path(root)
    out = []
    hub = subdirs(root / "server/internal/i18n/locales")
    if not REQUIRED <= hub:
        out.append(f"server/internal/i18n/locales: missing {sorted(REQUIRED - hub)}")

    def compare(where, langs):
        if langs != hub:
            missing, extra = sorted(hub - langs), sorted(langs - hub)
            out.append(f"{where}: languages {sorted(langs)} differ from the hub's {sorted(hub)}"
                       f" (missing {missing}, extra {extra})")

    compare("web/src/i18n/locales", subdirs(root / "web/src/i18n/locales"))

    android = android_languages(root)
    compare("android/i18n/*.properties", set(android))
    by_dir = {v: k for k, v in android.items()}
    res_langs = {}
    harmony_langs = {}
    for path in walk(root):
        rel = path.relative_to(root).as_posix()
        if rel.startswith("android/") and path.suffix == ".xml" and path.parent.parent.name == "res":
            qualifier = path.parent.name
            if not qualifier.startswith("values") or not STRING_RESOURCE.search(path.read_bytes()):
                continue
            res = path.parent.parent.relative_to(root).as_posix()
            langs = res_langs.setdefault(res, set())
            if qualifier in by_dir:
                langs.add(by_dir[qualifier])
            elif re.fullmatch(r"values-(night|land|port|v\d+|sw\d+dp|w\d+dp|h\d+dp|[a-z]+dpi)", qualifier) is None:
                out.append(f"{rel}: string resources in {qualifier}/, which no android/i18n language names")
        elif path.suffix == ".xcstrings":
            data = json.loads(path.read_text(encoding="utf-8"))
            langs = {data.get("sourceLanguage", "")}
            for entry in data.get("strings", {}).values():
                langs.update(entry.get("localizations", {}).keys())
            compare(rel, langs)
        elif path.name == "string.json" and path.parent.name == "element" and rel.startswith("harmony/"):
            qualifier = path.parent.parent.name
            resources = path.parent.parent.parent.relative_to(root).as_posix()
            langs = harmony_langs.setdefault(resources, set())
            if qualifier in HARMONY_QUALIFIERS:
                langs.add(HARMONY_QUALIFIERS[qualifier])
            elif qualifier != "base":
                out.append(f"{rel}: unknown HarmonyOS string qualifier {qualifier}")
    for res, langs in sorted(res_langs.items()):
        compare(res + " (Android string resources)", langs)
    for res, langs in sorted(harmony_langs.items()):
        if langs:  # a resources directory with only base/ strings is not localized (the app name)
            compare(res + " (HarmonyOS string resources)", langs)
    return out


class RepositoryTest(unittest.TestCase):
    def test_repository_locale_sets_match(self):
        self.assertEqual(problems(ROOT), [])


class CheckerTest(unittest.TestCase):
    def tree(self, files):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        for rel, text in files.items():
            p = Path(tmp.name) / rel
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(text, encoding="utf-8")
        return tmp.name

    def base(self):
        files = {}
        for code, res in (("en", "values"), ("zh-Hans", "values-zh"), ("ja", "values-ja")):
            files[f"server/internal/i18n/locales/{code}/a.json"] = "{}"
            files[f"web/src/i18n/locales/{code}/a.json"] = "{}"
            files[f"android/i18n/{code}.properties"] = f"name=x\nresources={res}\n"
            files[f"android/app/src/main/res/{res}/strings.xml"] = '<resources><string name="a">a</string></resources>'
        files["android/app/src/main/res/values-night/themes.xml"] = "<resources><style name='x'/></resources>"
        files["android/app/src/debug/res/values/themes.xml"] = "<resources><style name='x'/></resources>"
        files["apple/Localizable.xcstrings"] = json.dumps({"sourceLanguage": "en", "strings": {"Open": {
            "localizations": {"en": {}, "zh-Hans": {}, "ja": {}}}}})
        for q in ("base", "en_US", "zh_CN", "ja_JP"):
            files[f"harmony/entry/src/main/resources/{q}/element/string.json"] = "{}"
        files["harmony/AppScope/resources/base/element/string.json"] = "{}"
        return files

    def test_consistent_tree_passes(self):
        self.assertEqual(problems(self.tree(self.base())), [])

    def test_web_language_missing_fails(self):
        files = self.base()
        del files["web/src/i18n/locales/ja/a.json"]
        self.assertTrue(any(p.startswith("web/src/i18n/locales") for p in problems(self.tree(files))))

    def test_hub_without_required_language_fails(self):
        files = self.base()
        for code in ("zh-Hans",):
            del files[f"server/internal/i18n/locales/{code}/a.json"]
        self.assertTrue(any("missing ['zh-Hans']" in p for p in problems(self.tree(files))))

    def test_new_hub_language_needs_every_client(self):
        files = self.base()
        files["server/internal/i18n/locales/ko/a.json"] = "{}"
        found = problems(self.tree(files))
        for where in ("web/src/i18n/locales", "android/i18n", "android/app/src/main/res", "apple/Localizable",
                      "harmony/entry/src/main/resources"):
            self.assertTrue(any(p.startswith(where) for p in found), (where, found))

    def test_android_module_missing_language_fails(self):
        files = self.base()
        files["android/feature/x/src/main/res/values/strings.xml"] = '<resources><string name="b">b</string></resources>'
        files["android/feature/x/src/main/res/values-ja/strings.xml"] = '<resources><string name="b">b</string></resources>'
        self.assertTrue(any("android/feature/x" in p for p in problems(self.tree(files))))

    def test_android_unmapped_language_directory_fails(self):
        files = self.base()
        files["android/app/src/main/res/values-ko/strings.xml"] = '<resources><string name="a">a</string></resources>'
        self.assertTrue(any("values-ko" in p for p in problems(self.tree(files))))

    def test_apple_catalog_extra_language_fails(self):
        files = self.base()
        files["apple/Other.xcstrings"] = json.dumps({"sourceLanguage": "en", "strings": {"Open": {
            "localizations": {"en": {}, "zh-Hans": {}, "ja": {}, "fr": {}}}}})
        self.assertTrue(any(p.startswith("apple/Other.xcstrings") for p in problems(self.tree(files))))

    def test_harmony_missing_language_fails(self):
        files = self.base()
        del files["harmony/entry/src/main/resources/ja_JP/element/string.json"]
        self.assertTrue(any(p.startswith("harmony/entry") for p in problems(self.tree(files))))


if __name__ == "__main__":
    if sys.argv[1:] == ["check"]:
        found = problems(ROOT)
        print("\n".join(found) or "locale sets match")
        sys.exit(1 if found else 0)
    unittest.main()
