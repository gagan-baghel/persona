"""The Agents list's orders read the same on the web and the iPhone (#21983).

The hub keeps one order every client follows (`sort` of `/api/v1/agents/display-settings`: `priority`, `updated`,
`structural`, #18750), so a person who picks one on one device must recognise it on the other. This compares, per
language, the web's Sort menu (`sidebar.sort_<hub word>` in `web/src/i18n/locales/<lang>/sidebar.json`) with the
iPhone's (`AgentSort.title` in `apple/Persona/Views/Chats/ChatsView.swift`, resolved through `Localizable.xcstrings`).
Capitalisation follows each platform (the web's sentence case, the iPhone's title case) and is not compared.
"""
import json
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
LANGS = ("en", "zh-Hans", "ja")
HUB_WORDS = ("priority", "updated", "structural")
# Left as they are by the owner's decision on #21983: only `priority` was renamed there.
KEPT = {("updated", "ja")}


def apple_sort_keys():
    """Hub word -> the catalog key `AgentSort.title` looks up."""
    source = (ROOT / "apple/Persona/Views/Chats/ChatsView.swift").read_text(encoding="utf-8")
    body = source.split("enum AgentSort:", 1)[1].split("\n}\n", 1)[0]
    title = body.split("var title: String", 1)[1].split("\n    }", 1)[0]
    hub = body.split("var hubWord: String", 1)[1].split("\n    }", 1)[0]
    titles = dict(re.findall(r'case \.(\w+): String\(localized: "([^"]+)"\)', title))
    words = dict(re.findall(r'case \.(\w+): "(\w+)"', hub))
    return {words[case]: key for case, key in titles.items()}


class AgentsSortNamesTest(unittest.TestCase):
    def test_web_and_iphone_name_each_order_alike(self):
        catalog = json.loads((ROOT / "apple/Shared/Localization/Localizable.xcstrings").read_text(encoding="utf-8"))
        keys = apple_sort_keys()
        self.assertEqual(set(HUB_WORDS), set(keys), "AgentSort's cases are the hub's three words")
        for lang in LANGS:
            web = json.loads((ROOT / f"web/src/i18n/locales/{lang}/sidebar.json").read_text(encoding="utf-8"))
            for word in HUB_WORDS:
                if (word, lang) in KEPT:
                    continue
                with self.subTest(order=word, lang=lang):
                    entry = catalog["strings"].get(keys[word])
                    self.assertIsNotNone(entry, f"Localizable.xcstrings has no {keys[word]!r}")
                    apple = entry["localizations"][lang]["stringUnit"]["value"]
                    self.assertEqual(web[f"sort_{word}"].casefold(), apple.casefold(),
                                     f"web sidebar.sort_{word} and iPhone {keys[word]!r} differ in {lang}")


if __name__ == "__main__":
    unittest.main()
