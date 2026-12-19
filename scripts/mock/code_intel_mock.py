"""The code_intelligence extension point as the manager answers it, for mock_hub.py's MOCK_CODE_INTEL (the file
viewer's semantic navigation and its screenshots). A made-up Go repository under /src/demo; nothing reaches a real
extension or language server.

MOCK_CODE_INTEL=1      the feature code_intelligence and a provider "Code navigation (LSP)" on every computer
MOCK_CODE_INTEL=off    the feature, but no provider answers (available: false, reason no_provider): the viewer stays as it is
MOCK_CODE_INTEL_LATENCY=0.4   seconds every question waits (the loading state)
GET /mock/code-intel?available=0|1&warming=0|1&stale=0|1&no_server=0|1&latency=S   changes it while the mock runs and
                       sends code_intelligence_changed; warming=1 answers empty with warming true, stale=1 answers 409
                       code_intel_stale, no_server=1 answers no_server "go". No query: the state.

Positions are a 1-based line and a 1-based column in Unicode code points. Standard library only.
"""
import json
import os
import time

MODE = os.environ.get("MOCK_CODE_INTEL", "")
ENABLED = MODE != ""
PREFIX = "/api/v1/machines/"
SEGMENT = "/code-intel/"
REVISION_NOW = "1f4-17c3f0e5d4a3b900"

STATE = {
    "available": MODE not in ("", "off", "0"),
    "warming": False,
    "stale": False,
    "no_server": False,
    "latency": float(os.environ.get("MOCK_CODE_INTEL_LATENCY", "0.2") or 0),
}
LOG = []  # what the apps sent: (method, path, body), for the tests

ROOT = "/src/demo"
CAPABILITIES = ["definition", "implementation", "references", "hover", "symbols"]

# name -> (definition path, line, col, hover)
NAMES = {
    "Serve": (ROOT + "/server.go", 18, 18, "```go\nfunc (s *Server) Serve(addr string) error\n```\nServe listens on addr and answers requests until it is stopped."),
    "Server": (ROOT + "/server.go", 10, 6, "```go\ntype Server struct{ ... }\n```\nServer answers the demo's requests."),
    "Println": ("/usr/local/go/src/fmt/print.go", 314, 6, "```go\nfunc Println(a ...any) (n int, err error)\n```\nPrintln formats using the default formats and writes to standard output."),
}
REFERENCES = [(ROOT + "/main.go", 9, 4, "\tif err := s.Serve(\":8080\"); err != nil {"),
              (ROOT + "/server_test.go", 21, 10, "\tgo func() { _ = s.Serve(addr) }()")]
SYMBOLS = [
    {"name": "Server", "kind": "struct", "line": 10, "col": 6, "depth": 0},
    {"name": "addr", "kind": "field", "container": "Server", "line": 11, "col": 2, "depth": 1},
    {"name": "Serve", "kind": "method", "detail": "func(addr string) error", "container": "Server", "line": 18, "col": 18, "depth": 1},
    {"name": "New", "kind": "function", "detail": "func() *Server", "line": 30, "col": 6, "depth": 0},
]


def features(base):
    return base + (["code_intelligence"] if ENABLED and "code_intelligence" not in base else [])


def location(path, line, col, preview=""):
    out = {"path": path, "line": line, "col": col}
    if path.startswith(ROOT + "/"):
        out.update(repo=ROOT, rel=path[len(ROOT) + 1:])
    if preview:
        out["preview"] = preview
    return out


def status():
    if not STATE["available"]:
        return {"available": False, "reason": "no_provider"}
    return {"available": True, "extension": "code-nav", "contribution": "lsp", "name": "Code navigation (LSP)",
            "capabilities": CAPABILITIES, "roots": ["/src"],
            "languages": [{"lang": "go", "status": "missing" if STATE["no_server"] else "ok", "binary": "gopls"},
                          {"lang": "typescript", "status": "ok", "binary": "typescript-language-server"}]}


def _word(req):
    """The made-up word at a position: the line picks it (any line of /src/demo, mod 3)."""
    return ["Serve", "Server", "Println"][(int(req.get("line") or 1) - 1) % 3]


def _error(h, status, code, msg, **extra):
    h.send_json(dict({"message": msg, "code": code}, **extra), status)


def _check(h, req, position):
    path = req.get("path")
    if not isinstance(path, str) or not path.startswith("/") or len(path.encode()) > 4096:
        _error(h, 400, "invalid", "path: an absolute path of at most 4096 bytes")
        return False
    if position and (not isinstance(req.get("line"), int) or not isinstance(req.get("col"), int) or req["line"] < 1 or req["col"] < 1):
        _error(h, 400, "invalid", "line and col: 1 or more")
        return False
    if not path.startswith("/src/") and not path.startswith("/usr/local/go/"):
        _error(h, 403, "code_intel_forbidden", "the provider does not read this path")
        return False
    if STATE["stale"] and req.get("revision"):
        _error(h, 409, "code_intel_stale", "the file changed; open it again", revision=REVISION_NOW)
        return False
    return True


def answer(kind, req):
    """The answer to one question that passed the checks."""
    if STATE["no_server"] and req.get("path", "").endswith(".go"):
        return {"symbols": [], "no_server": "go"} if kind == "symbols" else (
            {"text": "", "no_server": "go"} if kind == "hover" else {"locations": [], "no_server": "go"})
    if STATE["warming"]:
        return {"symbols": [], "warming": True} if kind == "symbols" else (
            {"text": "", "warming": True} if kind == "hover" else {"locations": [], "warming": True})
    if kind == "symbols":
        return {"symbols": SYMBOLS}
    word = _word(req)
    path, line, col, hover = NAMES[word]
    if kind == "hover":
        return {"text": hover, "markdown": True, "word": word}
    if kind == "references":
        return {"locations": [location(*r) for r in REFERENCES], "word": word}
    if kind == "implementation":
        return {"locations": [location(path, line, col)] if word == "Serve" else [], "word": word}
    return {"locations": [location(path, line, col)], "word": word}


def route(h, method, p, q, body, broadcast):
    """Answers the code-intel routes and /mock/code-intel; False for anything else (and for all of it when off)."""
    if not ENABLED:
        return False
    if p == "/mock/code-intel" and method == "GET":
        changed = False
        for k in ("available", "warming", "stale", "no_server"):
            if k in q:
                STATE[k] = q[k][0] == "1"
                changed = True
        if "latency" in q:
            STATE["latency"] = float(q["latency"][0] or 0)
        if q.get("reset", [""])[0] == "1":
            LOG.clear()
        if changed:
            broadcast({"type": "code_intelligence_changed"})
        h.send_json(dict(STATE, log=LOG[-50:]))
        return True
    if not p.startswith(PREFIX) or SEGMENT not in p:
        return False
    mid, _, kind = p[len(PREFIX):].partition(SEGMENT)
    if not mid or "/" in mid or "/" in kind:
        return False
    try:
        req = json.loads(body) if body else {}
    except ValueError:
        req = None
    LOG.append([method, p, req])
    if kind == "status" and method == "GET":
        h.send_json(status())
        return True
    if method != "POST" or kind not in CAPABILITIES:
        _error(h, 404, "not_found", "not found")
        return True
    if not isinstance(req, dict):
        _error(h, 400, "invalid", "a JSON body with path")
        return True
    if not STATE["available"]:
        _error(h, 404, "code_intel_unavailable", "no code intelligence provider is available")
        return True
    if not _check(h, req, kind != "symbols"):
        return True
    if STATE["latency"]:
        time.sleep(STATE["latency"])
    h.send_json(answer(kind, req))
    return True
