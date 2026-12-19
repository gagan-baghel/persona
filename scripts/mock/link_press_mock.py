"""Links to press and hold in Persona's main conversation (#26211), a domain of scripts/mock/mock_domains.py.

MOCK_LINK_PRESS=1: the main conversation ends with a message of yours with a bare domain and a www. link, then a reply
whose link words are not its address, a long bare address, and words that read as one domain while the link goes to
another (LinkPressUITests). Synthetic text, reserved example domains only. Moved out of mock_hub.py, whose switches are
frozen (scripts/mock/mock_hub_switches.txt).
"""
import os

HELP = ("MOCK_LINK_PRESS=1  Persona's main conversation ends with links to press and hold: your bare domain and www. "
        "link, a reply's link words that are not its address, a long bare address and a lookalike domain (#26211)")
ON = os.environ.get("MOCK_LINK_PRESS") == "1"


def items(hub):
    """The two messages appended to the main conversation."""
    return [
        hub.it("user", "text", 2, text="帮我看看 example.com 和 www.example.org/team 这两个"),
        hub.it("assistant", "text", 1, text=(
            "看过了，整理在这里：\n\n"
            "- 安装步骤在 [官方文档](https://docs.example.com/guide/install?lang=zh-Hans&from=chat#macos) 里。\n"
            "- 原始数据：https://data.example.org/exports/2026/12/weekly-report-final-v3.csv\n"
            "- 账号设置在 [example.com/account](https://account-example.example.net/login?next=%2Fsettings) 。"))]


def register(d):
    d.help(HELP)
    if not ON:
        return
    hub = d.hub
    hub.ITEMS[hub.ASK1] = hub.ITEMS[hub.ASK1] + items(hub)
