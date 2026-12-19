"""The knowledge base's topic tree in the mock hub (Labs, docs/web/web.md "Labs"), a domain of
scripts/mock/mock_domains.py. Topics sit under parent topics (each GET /api/v1/kb/topics row's string `parent`), a
group being a topic with no points of its own, and a topic's points carry subtopic paths of any depth. The list is the
hub's: the topics that hold points, and with ?groups=1 also the groups above them (the web asks for those only while
its Labs switch is on).

MOCK_KB_TOPIC_TREE=1 replaces the knowledge base's topics with fictional ones nested that way.
MOCK_KB_TOPICS_DIR=<a topics/ directory> reads the topics from files instead (topics/<slug>/meta.json with its
`parent`, points.json, summary.md, the knowledge base's own layout), for looking at a real base's shape without
starting a hub. Nothing is written to it. GET /mock/kb_topic_tree says how many topics were read.
"""
import json
import os
from urllib.parse import unquote

MODE = os.environ.get("MOCK_KB_TOPIC_TREE", "")
DIR = os.environ.get("MOCK_KB_TOPICS_DIR", "")
HELP = ("MOCK_KB_TOPIC_TREE=1  fictional topics under parent topics with deep subtopics (the web's Labs switch is "
        "browser-local, so it is turned on in the web client, not here); MOCK_KB_TOPICS_DIR=<topics dir> reads the "
        "topics from files")
STATE = {"topics": 0}
HUB = None


def fixtures():
    """Fictional topics: two groups, a topic under a topic, and a subtopic five levels down."""
    def p(path, kind, text, why=""):
        return {"path": list(path), "kind": kind, "text": text, "why": why, "when": "2026-11-20",
                "sources": [{"kind": "projects", "id": "garden-app", "day": "2026-11-20"}]}
    return [
        ("home-and-garden", "Home and garden", "Everything about the house and the garden", "", []),
        ("vegetable-beds", "Vegetable beds", "What grows where and when", "home-and-garden", [
            p(["Sowing"], "practice", "Sow after the last frost date for the region"),
            p(["Sowing", "Spring"], "fact", "Peas and spinach go in first"),
            p(["Sowing", "Spring", "Early"], "practice", "Cover early rows with fleece at night"),
            p(["Sowing", "Spring", "Early", "Indoors"], "practice", "Start tomatoes on a sunny windowsill"),
            p(["Sowing", "Spring", "Early", "Indoors", "Light"], "pitfall", "Seedlings stretch without enough light", "A north window gives too little"),
            p(["Watering"], "decision", "Water in the morning", "Leaves dry before evening, fewer fungal problems"),
            p(["Watering"], "fact", "Beds need about 2 cm of water a week"),
            p([], "concept", "Four raised beds, rotated each year"),
        ]),
        ("composting", "Composting", "Turning kitchen and garden waste into soil", "vegetable-beds", [
            p([], "practice", "Mix green and brown material about half and half"),
            p(["Problems"], "pitfall", "A wet heap smells", "Too much green material, add leaves"),
        ]),
        ("house-repairs", "House repairs", "Small fixes and who to call", "home-and-garden", [
            p(["Plumbing"], "fact", "The main water valve is under the stairs"),
            p(["Plumbing", "Leaks"], "practice", "Photograph a leak before calling for help"),
        ]),
        ("cooking", "Cooking", "Recipes and kitchen habits", "", [
            p(["Bread"], "practice", "Let dough rest overnight in the fridge"),
            p(["Bread", "Sourdough"], "fact", "Feed the starter twice a day at room temperature"),
            p([], "decision", "Plan meals on Sunday", "Fewer trips to the shop"),
        ]),
    ]


def from_dir(path):
    out = []
    for slug in sorted(os.listdir(path)):
        d = os.path.join(path, slug)
        if not os.path.isfile(os.path.join(d, "meta.json")):
            continue
        meta = json.load(open(os.path.join(d, "meta.json"), encoding="utf-8"))
        if meta.get("status") == "merged":
            continue  # as the hub's list: a merged topic is not listed
        pts = []
        if os.path.isfile(os.path.join(d, "points.json")):
            pts = json.load(open(os.path.join(d, "points.json"), encoding="utf-8")).get("points") or []
        parent = meta.get("parent")
        out.append((slug, meta.get("name") or slug, meta.get("note") or "", parent if isinstance(parent, str) else "", pts))
    return out


def reset():
    rows, details = [], {}
    source = from_dir(DIR) if DIR else fixtures()
    for i, (slug, name, note, parent, points) in enumerate(source):
        pts = [dict(x, id=x.get("id") or "p%d" % (j + 1)) for j, x in enumerate(points)]
        row = {"kind": "topics", "id": slug, "name": name, "one_line": note, "importance": "P2", "relevance": 60, "tags": [],
               "updated": HUB.ago(hours=i + 1), "extra": str(len(pts))}
        if parent:
            row["parent"] = parent  # always a string: older apps decode the row's parent as one
        rows.append(row)
        srcs = sorted({(s.get("kind"), s.get("id")) for x in pts for s in (x.get("sources") or []) if s.get("kind") and s.get("id")})
        links = [{"kind": k, "id": v, "name": v, "relevance": 0} for k, v in srcs]
        details[slug] = {"summary": "# %s\n\n%s" % (name, note), "points": pts, "links": links,
                         "meta": {"name": name, "note": note, "points": len(pts), **({"parent": parent} if parent else {})}}
    HUB.KB["topics"] = rows
    for k in [k for k in HUB.KB_DETAIL if k[0] == "topics"]:
        del HUB.KB_DETAIL[k]
    for slug, d in details.items():
        HUB.KB_DETAIL[("topics", slug)] = d
    STATE.update(topics=len(rows))


def listing(h, req):
    """GET /api/v1/kb/topics as the hub answers it: the topics that hold points; with ?groups=1 (a client drawing the
    tree) also the groups above them. A tag filter is left to mock_hub.py's own list."""
    if (req.query.get("tag") or [""])[0]:
        return False
    rows = HUB.KB.get("topics", [])
    listed = [r for r in rows if r.get("extra") != "0"]
    if (req.query.get("groups") or [""])[0] == "1":
        parents = {r["id"]: r["parent"] for r in rows if r.get("parent")}
        above = set()
        for r in listed:
            at = parents.get(r["id"])
            while at and at not in above:
                above.add(at)
                at = parents.get(at)
        listed += [r for r in rows if r["id"] in above and r.get("extra") == "0"]
    return h.send_json({"items": listed, "tags": []})


def detail(h, req):
    """GET /api/v1/kb/topics/{slug}: slugs here may be non-ASCII (a real base's are), so the path is decoded first."""
    slug = unquote(req.match.group(1))
    e = next((x for x in HUB.KB.get("topics", []) if x["id"] == slug), None)
    if e is None:
        return False
    d = dict({"kind": "topics", "id": slug, "path": "/home/me/.persona/data/topics/" + slug}, **HUB.KB_DETAIL[("topics", slug)])
    return h.send_json({"detail": d})


def register(d):
    global HUB
    HUB = d.hub
    d.help(HELP)
    if not MODE:
        return
    d.route("GET", r"/api/v1/kb/topics", listing)
    d.route("GET", r"/api/v1/kb/topics/([^/]+)", detail)
    d.route("GET", r"/mock/kb_topic_tree", lambda h, req: h.send_json(dict(STATE)))
    d.on_reset(reset)
    reset()
