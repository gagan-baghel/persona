"""The Changed files card's switch in the mock hub (#23287; docs/protocol/protocol.md "Changed files after each reply"),
a domain of scripts/mock/mock_domains.py: GET and PUT /api/v1/agents/turn-changes/settings (the hub pushes nothing).

MOCK_TURN_CHANGES=on starts with the card on; =off with it off; =old plays a hub from before the switch (both routes
404). With any of them, the finished blog migration (BLOG) edits three files before its answer, so its chat has a card
to show. Unset, the switch is there and off, as on a hub that never stored it, and the fixtures are as they were.
"""
import os

HUB = None  # mock_hub.py's globals (mock_domains.Hub), from register
MODE = os.environ.get("MOCK_TURN_CHANGES", "")
STATE = {}


def reset():
    STATE.clear()
    STATE.update(shown=MODE == "on", configured=MODE in ("on", "off"))
    if MODE:
        HUB.ITEMS[HUB.BLOG] = blog_with_edits()


def answer(h):
    return h.send_json({"shown": STATE["shown"], "configured": STATE["configured"], "can_write": True})


def read(h, req):
    return answer(h)


def save(h, req):
    try:
        body = req.json()
    except ValueError:
        body = None
    shown = body.get("shown") if isinstance(body, dict) else None
    if not isinstance(shown, bool):
        return h.send_json({"error": "Send whether the Changed files card shows (shown: true or false)."}, 400)
    if not (body.get("only_if_unset") is True and STATE["configured"]):
        STATE.update(shown=shown, configured=True)
    return answer(h)


def blog_with_edits():
    """The blog migration (BLOG) as it ends, with the files it changed before building the site."""
    it, tool = HUB.it, HUB.tool
    cwd = "/Users/me/code/blog"
    answer = HUB.ITEMS[HUB.BLOG][-1]["text"]
    return ([it("user", "text", 50, text="把博客从 Jekyll 迁移到 Astro，旧链接不能失效")]
            + tool("Write", {"file_path": cwd + "/astro.config.mjs",
                             "content": "import { defineConfig } from \"astro/config\";\nimport { redirects } from \"./src/redirects\";\n\n"
                                        "export default defineConfig({\n  site: \"https://blog.example.com\",\n  redirects,\n});\n"},
                   "File created successfully at: " + cwd + "/astro.config.mjs", 30)
            + tool("Edit", {"file_path": cwd + "/src/redirects.ts", "old_string": "export const redirects = {};",
                            "new_string": "export const redirects = {\n  \"/2023/05/hello.html\": \"/posts/hello\",\n"
                                          "  \"/2023/06/notes.html\": \"/posts/notes\",\n};"},
                   "The file " + cwd + "/src/redirects.ts has been updated.", 25)
            + tool("Edit", {"file_path": cwd + "/package.json", "old_string": "\"jekyll\": \"^4.3.0\"",
                            "new_string": "\"astro\": \"^5.0.0\""},
                   "The file " + cwd + "/package.json has been updated.", 20)
            + tool("Bash", {"command": "npm run build", "description": "构建站点"}, "✓ 32 page(s) built in 4.81s", 15)
            + [it("assistant", "text", 12, text=answer)])


def register(d):
    global HUB
    HUB = d.hub
    d.help("MOCK_TURN_CHANGES=on|off|old  the Changed files card's switch: on or off from the start, or a hub without it;"
           " the blog migration edits files (#23287)")
    reset()
    d.on_reset(reset)
    if MODE == "old":  # a hub from before the switch: neither route is there
        d.route(["GET", "PUT"], r"/api/v1/agents/turn-changes/settings",
                lambda h, req: h.send_json({"error": "not found", "code": "not_found"}, 404))
        return
    d.route("GET", r"/api/v1/agents/turn-changes/settings", read)
    d.route("PUT", r"/api/v1/agents/turn-changes/settings", save)
