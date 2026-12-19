"""Each computer's home space, the user's own shells (My terminals; docs/integrations/terminal.md §19, the web's Terminal
page /shell): the hub says `pane_home_space`; GET /api/v1/machines/{mid}/panes lists the computer's home space (its
workspace labelled "Persona ~/", `role: "home"`, in the home folder) and says on its herdr host `abilities.home_space`;
and POST /api/v1/machines/{mid}/panes {"home": true, "reuse": <bool>, "cwd"?, "kind"?} opens a shell there as the hub
does: `reuse` gives the highest-numbered plain shell tab of the space (or a new one), without it always a new "shell"
tab, in `cwd` when given (Put in terminal's tab in an Agent's folder); the space is made on the first one, in the home
folder. A home request with a workspace_id or new_space is refused
(400); an offline computer, or one with no terminal host (the mock's Studio), cannot open one.

An Agent in one of the space's tabs is a session whose `space_role` is "home" (its `space_name` the node's label, which
clients never draw). The server also has an ordinary workspace herdr itself labels "~" (one started in the home folder),
holding an Agent: it stays an ordinary Agent workspace, never My terminals.

Its shells under control show a prompt in their folder ("me@host ~ $", "me@host ~/persona $"), and what is typed is kept
with the hub's own (GET /mock/terminal_input: each `terminal_input` as it came, so a test sees whether a Return, "\r",
went out): a bracketed paste (ESC[200~ … ESC[201~) is one edit whose CRs are new lines of it, as zsh takes it; a CR
outside one runs the line, which GET /mock/home_terminal lists under `ran` (Put in terminal's acceptance checks that
nothing ran). GET /mock/home_terminal says each computer's home space and the requests that came;
GET /mock/home_terminal?agent=<machine> starts an Agent in a new tab of that computer's home space (made if missing).

Its tabs are renamed and closed as the node menu asks (POST /api/v1/machines/{mid}/tabs/rename {tab_id, label} and
tabs/close {tab_id}, #24422), the listing following, and both are recorded with the hub's own (GET /mock/node_actions). A
rename to one of the words mock_hub.py refuses is refused the same way ("offline": 503 node_unreachable; "unsupported",
"closed": 502 with the node's words); a name is kept as one line, its runs of whitespace one space, and an empty one or
one over 80 characters is refused (400), as the node does. A tab of another space is the hub's
own. A seeded "build" tab runs `npm` in front (its `foreground`), the others a zsh at its prompt.

MOCK_HOME_TERMINAL=1 (with MOCK_TERMINAL_PANES=1, MOCK_TERMINAL_STREAM=1, MOCK_TERMINAL_CONTROL=1): no home space until
the first shell; =seeded: every computer with a terminal host starts with one (tabs "shell" and "build", and an Agent's
tab, which My terminals leaves out); =old: a hub from before it (no feature, no home space); =node_old: the hub has it
but the computers' nodes are older (their listing has no role nor ability, and a home request answers 409
node_outdated, the hub's shape for an older node).
"""
import base64
import copy
import os
import threading
import time

MODE = os.environ.get("MOCK_HOME_TERMINAL", "")
CONTROL = bool(os.environ.get("MOCK_TERMINAL_CONTROL"))  # a subscribe with control drives the shell (mock_hub.py's switch)
HELP = ("MOCK_HOME_TERMINAL=1|seeded|old|node_old  each computer's home space, My terminals (POST …/panes {home, reuse}, "
        "the web's /shell): made on the first shell (=1), there from the start (=seeded), a hub from before it (=old), "
        "older nodes (=node_old: 409 node_outdated)")
SPACE = "w9"  # the home space's workspace id on every computer
LABEL = "Persona ~/"  # the node's label for it: one herdr never gives a workspace by itself
TILDE = {"id": "w18", "label": "~", "agent": "4e5f6a7b-0000-4000-8000-000000000018"}  # herdr's own "~" workspace (server)
AGENT_IDS = "4e5f6a7b-0000-4000-8000-0000000009%02d"  # the sessions of Agents in a home space, by tab number
ABILITIES = {"rename": True, "close_pane": True, "split": True, "close_tab": True, "git": True, "run_here": True}
STATE = {"spaces": {}, "requests": [], "agents": [], "ran": []}  # machine id -> {"tabs": [...], "next": n}; every home
# request, as it came; the (machine, session id) of each Agent started in a home space; each line a CR ran ({machine,
# terminal, line})
LOCK = threading.Lock()
DRIVES = {}  # socket connection -> the home shell it drives: {"mid", "sid", "cols", "rows", "typed", "seq", "where",
# "pasting"}


def seed(hub=None):
    with LOCK:
        STATE["spaces"].clear()
        STATE["requests"].clear()
        STATE["ran"].clear()
        if hub is not None:  # the Agents a run started (?agent=) go with it; seeded ones come back below
            ids = {sid for _, sid in STATE["agents"]}
            hub.SESSIONS[:] = [s for s in hub.SESSIONS if s.get("session_id") not in ids]
        STATE["agents"].clear()
        if MODE == "seeded" and hub is not None:
            for m in hub.MACHINES:
                if hub.mock_panes(m["id"]).get("hosts"):
                    space = new_space()
                    add_tab(space, "shell")
                    add_tab(space, "build", title="npm run build")
                    STATE["spaces"][m["id"]] = space
                    start_agent(hub, m["id"], space)


def start_agent(hub, mid, space, title="Tidy the dotfiles"):
    """An Agent in a new tab of the home space, and its session as the hub lists it (`space_role: "home"`). Under LOCK."""
    tab = add_tab(space, "claude", title=title, agent="claude")
    tab["session_id"] = AGENT_IDS % tab["number"]
    hub.SESSIONS.append(hub.sess(mid, tab["session_id"], title, hub._machine_home(mid), "idle", "idle", LABEL, int(SPACE[1:]),
                                 tab["label"], tab["number"], 3, "Moved the shell aliases into one file.", space_role="home"))
    STATE["agents"].append((mid, tab["session_id"]))
    return tab


def tilde_session(hub):
    """The Agent in herdr's own "~" workspace on the server: an ordinary session (no space_role)."""
    return hub.sess("server", TILDE["agent"], "Check the backup script", hub._machine_home("server"), "idle", "idle", "~",
                    int(TILDE["id"][1:]), "1", 1, 20, "The nightly backup ran; nothing to fix.")


def new_space():
    return {"tabs": [], "next": 1}


def add_tab(space, label, title="zsh", agent="", cwd=""):
    n = space["next"]
    space["next"] += 1
    tab = {"id": "%s:t%d" % (SPACE, n), "number": n, "label": label, "pane": "%s:p%d" % (SPACE, n), "title": title}
    if cwd:
        tab["cwd"] = cwd
    if agent:
        tab["agent"] = agent
    space["tabs"].append(tab)
    return tab


def plain(tab):
    return not tab.get("agent")


def listing(hub, mid, data):
    """The computer's listing with its home space and the host that keeps it, as a node that knows them sends it; the
    server's herdr also has its own "~" workspace, an ordinary one, whatever the node's version."""
    hosts = data.get("hosts") or []
    herdr = next((h for h in hosts if h.get("kind") == "herdr"), None)
    if herdr is not None and mid == "server":
        wid, home = TILDE["id"], hub._machine_home(mid)
        herdr.setdefault("workspaces", []).append({"id": wid, "label": "~", "number": len(herdr["workspaces"]) + 1, "cwd": home})
        herdr.setdefault("tabs", []).append({"id": wid + ":t1", "workspace_id": wid, "label": "1", "number": 1})
        herdr.setdefault("panes", []).append({"pane": wid + ":p1", "terminal": "pane:" + wid + ":p1", "tab_id": wid + ":t1", "workspace_id": wid,
                                              "title": "Check the backup script", "cwd": home, "agent": "claude", "status": "idle",
                                              "session_id": TILDE["agent"]})
    if herdr is None or MODE == "node_old":
        return data
    herdr["abilities"] = {**ABILITIES, **(herdr.get("abilities") or {}), "home_space": True}
    with LOCK:
        space = STATE["spaces"].get(mid)
        tabs = [dict(t) for t in space["tabs"]] if space else []
    if space is None:
        return data
    home = hub._machine_home(mid)
    herdr.setdefault("workspaces", []).append({"id": SPACE, "label": LABEL, "number": len(herdr["workspaces"]) + 1, "cwd": home, "role": "home"})
    for t in tabs:
        herdr.setdefault("tabs", []).append({"id": t["id"], "workspace_id": SPACE, "label": t["label"], "number": t["number"]})
        pane = {"pane": t["pane"], "terminal": "pane:" + t["pane"], "tab_id": t["id"], "workspace_id": SPACE, "title": t["title"],
                "cwd": t.get("cwd") or home}
        if t.get("agent"):
            pane.update(agent=t["agent"], status="idle", **({"session_id": t["session_id"]} if t.get("session_id") else {}))
        else:
            pane["foreground"] = "zsh" if t["title"] == "zsh" else t["title"].split()[0]
        herdr.setdefault("panes", []).append(pane)
    return data


def get_panes(d, h, req):
    hub = d.hub
    if not os.environ.get("MOCK_TERMINAL_PANES") or os.environ.get("MOCK_PANES_FILE") or os.environ.get("MOCK_PANES_MANY"):
        return False  # the hub's own listing (or another made-up one)
    time.sleep(float(os.environ.get("MOCK_PANES_DELAY", "0")))
    mid = req.match["mid"]
    return h.send_json(listing(hub, mid, copy.deepcopy(hub.mock_panes(mid))))


def post_panes(d, h, req):
    hub = d.hub
    if not os.environ.get("MOCK_TERMINAL_PANES"):
        return False
    try:
        body = req.json()
    except ValueError:
        return False
    if not isinstance(body, dict) or body.get("home") is not True:
        return False  # "New terminal" in a workspace: the hub's own
    mid = req.match["mid"]
    with LOCK:
        STATE["requests"].append({"machine": mid, **body})
    if body.get("workspace_id") or body.get("new_space"):
        return h.send_json({"error": "home cannot be combined with workspace_id or new_space", "code": "bad_request"}, 400)
    if MODE == "node_old":
        return h.send_json({"error": "Persona on this computer is too old to open a shell in its home space; update it",
                            "code": "node_outdated"}, 409)
    if not hub.machine_online(mid):
        return h.send_json({"error": "%s: offline" % mid}, 503)
    if not hub.mock_panes(mid).get("hosts"):
        return h.send_json({"error": "no terminal host on this computer"}, 502)
    with LOCK:
        space = STATE["spaces"].setdefault(mid, new_space())
        shells = [t for t in space["tabs"] if plain(t)]
        cwd = body.get("cwd") if isinstance(body.get("cwd"), str) and body.get("cwd", "").startswith("/") else ""
        tab = max(shells, key=lambda t: t["number"]) if body.get("reuse") and shells else add_tab(space, "shell", cwd=cwd)
    return h.send_json({"pane": tab["pane"], "terminal": "pane:" + tab["pane"], "tab_id": tab["id"]})


TAB_NAME_MAX = 80  # the node's limit for a tab's name (server/internal/node/panes_actions.go maxLabel)


def tab_action(d, h, req, verb):
    """POST …/tabs/rename and …/tabs/close for a tab of the home space, as the node does them; another tab: the hub's."""
    hub = d.hub
    if not os.environ.get("MOCK_TERMINAL_PANES"):
        return False
    try:
        body = req.json()
    except ValueError:
        return False
    if not isinstance(body, dict):
        return False
    mid, tab_id = req.match["mid"], body.get("tab_id")
    with LOCK:
        space = STATE["spaces"].get(mid)
        tab = next((t for t in space["tabs"] if t["id"] == tab_id), None) if space else None
    if tab is None:
        return False
    hub.NODE_ACTIONS.append({"machine": mid, "route": "tabs/" + verb, **body})
    if not hub.machine_online(mid):
        return h.send_json({"error": "machine %s is offline" % mid, "code": "node_unreachable", "retryable": True, "delivered": "none"}, 503)
    if verb == "rename":
        label = body.get("label")
        label = " ".join(label.split()) if isinstance(label, str) else None  # one line, as the node keeps it
        if not label or len(label) > TAB_NAME_MAX:
            return h.send_json({"error": "label must be 1-%d characters" % TAB_NAME_MAX, "code": "bad_request"}, 400)
        # the words mock_hub.py's node_action refuses, refused the same way (#6996)
        if label == "offline":
            return h.send_json({"error": "machine %s is offline" % mid, "code": "node_unreachable", "retryable": True, "delivered": "none"}, 503)
        if label in ("unsupported", "closed"):
            words = "unsupported: this terminal app cannot do this" if label == "unsupported" else "tab %s is not running" % tab_id
            return h.send_json({"error": words, "code": "internal"}, 502)
        with LOCK:
            tab["label"] = label
        return h.send_json({})
    with LOCK:
        space["tabs"].remove(tab)
        sid = tab.get("session_id")
        if sid:  # an Agent's tab: its session goes with it
            STATE["agents"][:] = [a for a in STATE["agents"] if a != (mid, sid)]
            hub.SESSIONS[:] = [x for x in hub.SESSIONS if x.get("session_id") != sid]
    for conn, drive in list(DRIVES.items()):  # its stream ends
        if drive["mid"] == mid and drive["sid"] == "pane:" + tab["pane"]:
            DRIVES.pop(conn, None)
    return h.send_json({})


def home_tab(mid, sid):
    """The home space's tab whose terminal is `sid` (None: not one of them)."""
    with LOCK:
        space = STATE["spaces"].get(mid)
        return next((dict(t) for t in space["tabs"] if "pane:" + t["pane"] == sid), None) if space else None


def is_home(mid, sid):
    return home_tab(mid, sid) is not None


def where(home, cwd):
    """The folder as the prompt says it: ~ for the home folder and under it."""
    if not cwd or cwd == home:
        return "~"
    return "~" + cwd[len(home):] if cwd.startswith(home.rstrip("/") + "/") else cwd


def home_screen(cols, rows, typed="", at="~"):
    """A zsh in its folder at cols × rows: one command run, the prompt with what is typed (a pasted line break goes on
    the next row, as zsh draws an edit of several lines); and the last row's index."""
    E = "\x1b["
    g, b, r = E + "32m", E + "1;34m", E + "0m"
    prompt = g + "me@host" + r + " " + b + at + r + " $ "
    first, *more = typed.split("\n")
    lines = [prompt + "ls", "Desktop  Documents  Downloads  notes  persona", prompt + first] + more
    lines = lines[-rows:]
    return lines, len(lines) - 1


def frame(ws, drive, full):
    lines, at = home_screen(drive["cols"], drive["rows"], drive["typed"], drive.get("where", "~"))
    E = "\x1b["
    body = (E + "2J" if full else "") + "".join(E + "%d;1H" % (i + 1) + line + E + "K" for i, line in enumerate(lines))
    last = drive["typed"].split("\n")
    col = (len("me@host %s $ " % drive.get("where", "~")) if len(last) == 1 else 0) + 1 + len(last[-1])
    data = E + "?2026h" + body + E + "%d;%dH" % (at + 1, col) + E + "?2026l"
    drive["seq"] += 1
    ws.send({"type": "terminal", "machine_id": drive["mid"], "session_id": drive["sid"], "epoch": "mock-home", "seq": drive["seq"],
             "full": full, "cols": drive["cols"], "rows": drive["rows"], "data": base64.b64encode(data.encode()).decode()})


def subscribe(d, ws, msg):
    mid, sid = msg.get("machine_id"), msg.get("session_id")
    tab = home_tab(mid, sid)
    if tab is None:
        DRIVES.pop(ws.connection, None)
        return False
    ctl = msg.get("control") if CONTROL else None
    drive = {"mid": mid, "sid": sid, "cols": (ctl or {}).get("cols", 80), "rows": (ctl or {}).get("rows", 24), "typed": "", "seq": 0,
             "where": where(d.hub._machine_home(mid), tab.get("cwd", "")), "pasting": False}
    DRIVES[ws.connection] = drive
    frame(ws, drive, True)
    if ctl:
        ws.send({"type": "terminal_control", "machine_id": mid, "session_id": sid, "state": "active", "cols": drive["cols"], "rows": drive["rows"]})
    return True


def typed(d, ws, msg):
    drive = DRIVES.get(ws.connection)
    if not drive or msg.get("session_id") != drive["sid"]:
        return False
    d.hub.TERMINAL_INPUT.append(msg)
    take(drive, msg.get("text", ""))
    ctl = msg.get("control")
    if ctl:
        drive.update(cols=ctl["cols"], rows=ctl["rows"])
    frame(ws, drive, bool(ctl))
    return True


def take(drive, text):
    """What the shell's line editor does with typed bytes: a bracketed paste is one edit (its CRs and LFs new lines of
    it), a CR outside one runs the line (kept in STATE["ran"]), DEL rubs out, other escape sequences do nothing here."""
    i = 0
    while i < len(text):
        if text.startswith("\x1b[200~", i):
            drive["pasting"], i = True, i + 6
            continue
        if text.startswith("\x1b[201~", i):
            drive["pasting"], i = False, i + 6
            continue
        ch = text[i]
        i += 1
        if ch == "\x1b":  # an escape sequence (an arrow key…): skipped to its final byte
            if i < len(text) and text[i] in "[O":
                i += 1
                while i < len(text) and not ("\x40" <= text[i] <= "\x7e"):
                    i += 1
                i += 1
            continue
        if ch in "\r\n" and drive["pasting"]:
            drive["typed"] += "\n"
        elif ch == "\r":
            with LOCK:
                STATE["ran"].append({"machine": drive["mid"], "terminal": drive["sid"], "line": drive["typed"]})
            drive["typed"] = ""
        elif ch == "\x7f":
            drive["typed"] = drive["typed"][:-1]
        elif ch >= " ":
            drive["typed"] += ch


def unsubscribe(d, ws, msg):
    drive = DRIVES.get(ws.connection)
    if not drive or msg.get("session_id") != drive["sid"]:
        return False
    d.hub.TERMINAL_INPUT.append(msg)
    DRIVES.pop(ws.connection, None)
    return True


def mock_state(hub, h, req):
    """GET /mock/home_terminal: each home space and the requests; ?agent=<machine> first starts an Agent in that
    computer's home space (made if missing), as "Run agent here" in one of its shells would."""
    mid = (req.query.get("agent") or [""])[0]
    if mid:
        with LOCK:
            start_agent(hub, mid, STATE["spaces"].setdefault(mid, new_space()))
    return h.send_json(snapshot())


def register(d):
    d.help(HELP)
    if not MODE:
        return
    if MODE == "old":
        d.drop_feature("pane_home_space")
        return
    d.feature("pane_home_space")
    if any(m["id"] == "server" for m in d.hub.MACHINES):
        d.hub.SESSIONS.append(tilde_session(d.hub))
    seed(d.hub)
    d.route("GET", r"/api/v1/machines/(?P<mid>[^/]+)/panes", lambda h, req: get_panes(d, h, req))
    d.route("POST", r"/api/v1/machines/(?P<mid>[^/]+)/panes", lambda h, req: post_panes(d, h, req))
    d.route("POST", r"/api/v1/machines/(?P<mid>[^/]+)/tabs/rename", lambda h, req: tab_action(d, h, req, "rename"))
    d.route("POST", r"/api/v1/machines/(?P<mid>[^/]+)/tabs/close", lambda h, req: tab_action(d, h, req, "close"))
    d.route("GET", "/mock/home_terminal", lambda h, req: mock_state(d.hub, h, req))
    d.ws("terminal_subscribe", lambda ws, msg: subscribe(d, ws, msg))
    d.ws("terminal_input", lambda ws, msg: typed(d, ws, msg))
    d.ws("terminal_unsubscribe", lambda ws, msg: unsubscribe(d, ws, msg))
    d.on_ws_close(lambda ws: DRIVES.pop(ws.connection, None))
    d.on_reset(lambda: seed(d.hub))


def snapshot():
    with LOCK:
        return {"spaces": copy.deepcopy(STATE["spaces"]), "requests": list(STATE["requests"]),
                "agents": [list(a) for a in STATE["agents"]], "ran": list(STATE["ran"])}
