"""Replies that name files on the computer (#25541): their pictures drawn as thumbnails, the other files folded.

MOCK_REPLY_FILES=1: an Agents chat on the MacBook ("截图和报告") whose three answers name files that are there: three
screenshots; one picture, a PDF and a CSV; and four files with no picture (a PDF, a Word document, a CSV and a zip).
The files are in the mock's file table, so …/stat finds them, …/file/thumb draws them (Quick Look) and
…/file/download serves them. =more: the same chat answered with eight screenshots (a row that wraps) and with a
picture whose thumbnail cannot be drawn next to one that can. Made-up content.
"""
import os

MODE = os.environ.get("MOCK_REPLY_FILES", "")
HELP = ("MOCK_REPLY_FILES=1|more  an Agents chat whose answers name files on the computer: pictures as thumbnails, "
        "the other files folded (more: eight pictures, and one whose thumbnail fails) (#25541)")

SESSION = "a1f3c2d4-0000-4000-8000-000000025541"
ROOT = "/Users/me/code/weather"
SHOTS = ROOT + "/shots"
Q4 = ROOT + "/q4"


def screen(hub, w, h, dark, accent):
    """A made-up app screen: a title, four rows with a coloured mark, and a block of the accent at the bottom."""
    bg, card, line = ((17, 18, 20), (29, 30, 34), (58, 59, 64)) if dark else ((244, 244, 246), (255, 255, 255), (217, 217, 222))

    def pixel(x, y):
        if 30 <= y < 52 and 20 <= x < 150:
            return (230, 230, 235, 255) if dark else (20, 20, 24, 255)
        for row in range(4):
            top = 80 + row * 70
            if top <= y < top + 56 and 14 <= x < w - 14:
                if 26 <= x < 62 and top + 10 <= y < top + 46:
                    return (*accent, 255)
                if 74 <= x < w - 60 - row * 20 and top + 18 <= y < top + 28:
                    return (*line, 255)
                return (*card, 255)
        if 380 <= y < h - 30 and 14 <= x < w - 14:
            t = (x - 14) / max(1, w - 28)
            return (*(int(a * (1 - t) + b * t) for a, b in zip(accent, card)), 255)
        return (*bg, 255)

    return hub._png_rgba(w, h, pixel)


def exchanges():
    """The chat's question and answer pairs for the switch."""
    if MODE == "more":
        shots = "\n".join(f"{SHOTS}/{name}-{n}.png" for n, name in enumerate(["home-dark", "settings-light", "usage-chart"] * 3, 1) if n <= 8)
        return [
            ("把八个页面都截一下", f"八张截图都放在 shots 下了：\n\n```\n{shots}\n```"),
            ("这两张图呢", f"两张图：`{SHOTS}/home-dark.png`、`{SHOTS}/broken.png`。第二张的文件坏了，预览画不出来。"),
        ]
    return [
        ("把首页、设置页和用量图重新截一下",
         f"三张截图都更新好了：首页深色、设置页浅色和用量图。\n\n`{SHOTS}/home-dark.png`、`{SHOTS}/settings-light.png`、`{SHOTS}/usage-chart.png`"),
        ("季度报告和数据好了吗",
         f"报告和数据都生成好了，用量图也截了一张：\n\n```\n{Q4}/usage-chart.png\n{Q4}/q4-report.pdf\n{Q4}/stations.csv\n```"),
        ("把要发出去的文件整理一下",
         f"四个文件都放在 q4 下了：报告、摘要、原始数据和打包的附件。\n\n```\n{Q4}/q4-report.pdf\n{Q4}/summary.docx\n{Q4}/stations.csv\n{Q4}/attachments.zip\n```"),
    ]


def files(hub):
    """The files the answers name, as the computer has them."""
    home, settings, chart = screen(hub, 300, 600, True, (124, 92, 255)), screen(hub, 300, 600, False, (255, 138, 61)), hub._bar_png(640, 400)
    out = {
        f"{SHOTS}/home-dark.png": home,
        f"{SHOTS}/settings-light.png": settings,
        f"{SHOTS}/usage-chart.png": chart,
        f"{SHOTS}/broken.png": b"\x89PNG\r\n\x1a\nnot a picture",
        f"{Q4}/usage-chart.png": chart,
        f"{Q4}/q4-report.pdf": hub.mock_pdf(),
        f"{Q4}/summary.docx": hub.office_docx(),
        f"{Q4}/stations.csv": "station,city,rain_mm\nS-01,Northport,12.4\nS-02,Lakeside,8.1\n".encode(),
        f"{Q4}/attachments.zip": hub._zip({"readme.txt": b"made-up attachments"}),
    }
    for n, picture in enumerate([home, settings, chart] * 3, 1):
        if n <= 8:
            out[f"{SHOTS}/{['home-dark', 'settings-light', 'usage-chart'][(n - 1) % 3]}-{n}.png"] = picture
    return out


def register(d):
    d.help(HELP)
    if not MODE:
        return
    hub = d.hub
    hub.FILES.update(files(hub))
    pairs = exchanges()
    items = []
    for n, (question, answer) in enumerate(pairs):
        minutes = (len(pairs) - n) * 4
        items += [hub.it("user", "text", minutes + 1, text=question), hub.it("assistant", "text", minutes, text=answer)]
    hub.ITEMS[SESSION] = items
    hub.SESSIONS.append(hub.sess("macbook", SESSION, "截图和报告", ROOT, "done", "read", "weather", 1, "reply-files", 4, 4,
                                 pairs[-1][1].split("\n")[0]))
