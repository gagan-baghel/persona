"""A message's pictures as one block (#23286, the web's #21136): the blog conversation ends with one message of yours
that carries MOCK_MESSAGE_PICTURES=<n> made-up pictures, then the agent's answer. Their shapes take turns (landscape,
portrait, square) and each has a color of its own, so the block's crops and its "+N" past nine show in a screenshot."""
import os

HELP = "MOCK_MESSAGE_PICTURES=<n>  Blog conversation ends with one message of yours carrying n pictures (#23286)"
# (width, height) by turn: a lone picture is the first, a landscape page.
MESSAGE_PICTURE_SHAPES = ((1600, 1000), (750, 1334), (1200, 1200))
MESSAGE_PICTURE_COLORS = ((37, 99, 235), (13, 148, 136), (234, 88, 12), (147, 51, 234), (220, 38, 38), (202, 138, 4),
                          (8, 145, 178), (219, 39, 119), (22, 163, 74), (71, 85, 105), (79, 70, 229), (190, 18, 60))


def count():
    try:
        return max(0, int(os.environ.get("MOCK_MESSAGE_PICTURES", "0")))
    except ValueError:
        return 0


def register(d):
    d.help(HELP)
    n = count()
    if not n:
        return
    hub = d.hub
    white, ink = (255, 255, 255), (30, 41, 59)
    # One message: its pictures and its words are blocks of one transcript line ("<line>#<block>"), the pictures first,
    # as Claude writes a pasted picture before the text.
    pictures = []
    for i in range(n):
        w, h = MESSAGE_PICTURE_SHAPES[i % len(MESSAGE_PICTURE_SHAPES)]
        bg = MESSAGE_PICTURE_COLORS[i % len(MESSAGE_PICTURE_COLORS)]
        # Drawn at a fifth of its size: the shape is what the block reads, from width and height.
        data = hub.mock_shot(w // 5, h // 5, bg, ink, hub._cards(0.3, 0.5, 2, white) + [(0.1, 0.62, 0.9, 0.72, white)],
                             bar_h=0.1)
        pictures.append(hub.it("user", "image", 2, image={"mime": "image/png", "data": data, "width": w, "height": h}))
    words = hub.it("user", "text", 2, text="首页在几台设备上的样子，帮我看看")
    line = pictures[0]["id"].split("#")[0]
    for block, x in enumerate(pictures + [words]):
        x["id"] = "%s#%d" % (line, block)
    hub.ITEMS[hub.BLOG] = hub.ITEMS[hub.BLOG] + pictures + [words] + [
        hub.it("assistant", "text", 1, text="都看到了：手机上标题换了行，平板和桌面上的版式没有问题。")
    ]
