"""Center/member mesh pairing and forwarding switches (#19592), kept out of mock_hub.py under the switch freeze
(#12737, scripts/mock/mock_hub_switches.txt).

- MOCK_MESH_CENTER=<hub_id>
    When set and != HUB_ID (a member hub), GET /api/v1/health includes "center": {"hub_id": "<hub_id>"} and hello.mesh
    marks self with "center": false. When set and == HUB_ID (the center hub), hello.mesh marks self with "center": true
    and GET /api/v1/health stays unchanged (no "center" object). Also bypasses /mock/down for forwarded member requests
    marked with X-Mock-Via-Member: 1 so tests can model direct-client blockage while center-member relay stays up.
- MOCK_MESH_FORWARD=<http://host:port>
    When set on a member mock, forwards non-health /api/* HTTP requests (GET, POST, PUT, DELETE and PATCH, as a real
    member hub forwards every request) and /api/v1/ws upgrades to the center with X-Mock-Via-Member: 1 while leaving
    /api/v1/health and /mock/* local to the member.
"""
import http.client
import os
import socket
import threading
from urllib.parse import urlparse

HELP = (
    "MOCK_MESH_CENTER=<hub_id>  Mesh center hub_id (#19592): members report center.hub_id on /api/v1/health; "
    "center sets center:true in hello.mesh and allows X-Mock-Via-Member forwarded traffic during /mock/down",
    "MOCK_MESH_FORWARD=<http://host:port>  Member mock forwards non-health /api/* HTTP (every method) and /api/v1/ws "
    "to the center with X-Mock-Via-Member: 1 (#19592)",
)

HOP_HEADERS = {
    "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
    "te", "trailers", "transfer-encoding", "upgrade", "host",
}


def parse_forward_target(raw):
    raw = (raw or "").strip()
    if not raw:
        return None
    parsed = urlparse(raw)
    if not parsed.hostname:
        return None
    port = parsed.port or (443 if parsed.scheme == "https" else 80)
    return (parsed.hostname, port)


def forward_http_to_center(handler, hub, target, body=b""):
    """Forwards non-health /api/* HTTP requests from a member mock to its center."""
    host, port = target
    p = urlparse(handler.path).path
    if handler.command != "GET":
        hub.HITS[handler.command + " " + p] = hub.HITS.get(handler.command + " " + p, 0) + 1
    fwd_headers = {k: v for k, v in handler.headers.items() if k.lower() not in HOP_HEADERS}
    fwd_headers["X-Mock-Via-Member"] = "1"
    conn = http.client.HTTPConnection(host, port, timeout=15)
    try:
        conn.request(handler.command, handler.path, body=body if body else None, headers=fwd_headers)
        resp = conn.getresponse()
        data = resp.read()
        handler.send_response(resp.status, resp.reason)
        for k, v in resp.getheaders():
            if k.lower() in HOP_HEADERS or k.lower() == "content-length":
                continue
            handler.send_header(k, v)
        handler.send_header("Content-Length", str(len(data)))
        handler.end_headers()
        handler.wfile.write(data)
    except OSError:
        handler.send_json({"error": "center unreachable"}, 502)
    finally:
        conn.close()


def forward_ws_to_center(handler, target):
    """Relays /api/v1/ws from a member mock to its center over TCP."""
    host, port = target
    try:
        up = socket.create_connection((host, port), timeout=5)
    except OSError:
        handler.send_json({"error": "center unreachable"}, 502)
        return
    lines = [f"GET {handler.path} HTTP/1.1", f"Host: {host}:{port}"]
    for k, v in handler.headers.items():
        if k.lower() == "host":
            continue
        lines.append(f"{k}: {v}")
    lines.append("X-Mock-Via-Member: 1")
    req_bytes = ("\r\n".join(lines) + "\r\n\r\n").encode("latin-1")
    try:
        up.sendall(req_bytes)
        buf = bytearray()
        while b"\r\n\r\n" not in buf and len(buf) < 65536:
            chunk = up.recv(4096)
            if not chunk:
                break
            buf.extend(chunk)
        idx = buf.find(b"\r\n\r\n")
        if idx < 0:
            handler.close_connection = True
            return
        head, tail = bytes(buf[:idx + 4]), bytes(buf[idx + 4:])
        first_line = head.split(b"\r\n", 1)[0]
        if b" 101 " not in first_line:
            cl = 0
            for hline in head.split(b"\r\n")[1:]:
                if hline.lower().startswith(b"content-length:"):
                    try:
                        cl = int(hline.split(b":", 1)[1].strip())
                    except ValueError:
                        cl = 0
            extra = bytearray(tail)
            while len(extra) < cl:
                chunk = up.recv(4096)
                if not chunk:
                    break
                extra.extend(chunk)
            handler.connection.sendall(head + bytes(extra))
            handler.close_connection = True
            return
        up.settimeout(None)
        handler.connection.sendall(head + tail)

        def pump_client():
            try:
                while True:
                    chunk = handler.rfile.read1(65536)
                    if not chunk:
                        break
                    up.sendall(chunk)
            except OSError:
                pass
            finally:
                try:
                    up.shutdown(socket.SHUT_WR)
                except OSError:
                    pass

        t = threading.Thread(target=pump_client, daemon=True)
        t.start()
        try:
            while True:
                chunk = up.recv(65536)
                if not chunk:
                    break
                handler.connection.sendall(chunk)
        except OSError:
            pass
        finally:
            try:
                handler.connection.shutdown(socket.SHUT_WR)
            except OSError:
                pass
        t.join(timeout=1)
        handler.close_connection = True
    except OSError:
        handler.close_connection = True
    finally:
        try:
            up.close()
        except OSError:
            pass


def register(d):
    d.help(*HELP)
    center = os.environ.get("MOCK_MESH_CENTER", "").strip()
    target = parse_forward_target(os.environ.get("MOCK_MESH_FORWARD", ""))
    if not center and not target:
        return

    hub = d.hub
    handler_cls = hub.H

    # Center allows member-forwarded traffic (X-Mock-Via-Member: 1) even when direct clients hit /mock/down.
    orig_bad_network = handler_cls.bad_network

    def bad_network_with_member_bypass(self):
        if getattr(self, "network_checked", False):
            return False
        if self.headers.get("X-Mock-Via-Member") == "1":
            self.network_checked = True
            return False
        return orig_bad_network(self)

    handler_cls.bad_network = bad_network_with_member_bypass

    if center:
        orig_mesh_hello = hub.mesh_hello

        def mesh_hello_with_center():
            res = orig_mesh_hello()
            if res and res.get("mesh", {}).get("hubs"):
                res["mesh"]["hubs"][0]["center"] = (center == hub.HUB_ID)
            return res

        hub.mesh_hello = mesh_hello_with_center

        if center != hub.HUB_ID:
            def member_health(h, _req):
                return h.send_json({
                    "ok": True,
                    "version": hub.SERVER_VERSION,
                    "channel": "release",
                    "build": 202611021500,
                    "protocol": 1,
                    "min_app_build": 0,
                    "features": hub.features(),
                    **hub.identity(),
                    **hub.hub_name_field(),
                    "center": {"hub_id": center},
                })

            d.route("GET", r"/api/v1/health", member_health)

    if target:
        orig_do_get = handler_cls.do_GET

        def do_get_with_forward(self):
            p = urlparse(self.path).path
            if p.startswith("/api/") and p != "/api/v1/health":
                hub.HITS["GET " + p] = hub.HITS.get("GET " + p, 0) + 1
                if self.bad_network():
                    return
                if p == "/api/v1/ws":
                    return forward_ws_to_center(self, target)
                return forward_http_to_center(self, hub, target)
            return orig_do_get(self)

        def with_forward(orig):
            # Every write method: the pairing engine step saves with PUT (#19592), and a member that answered it from
            # its own data would hide a write that never reached the center.
            def do_write_with_forward(self):
                p = urlparse(self.path).path
                if p.startswith("/api/") and p != "/api/v1/health":
                    if self.bad_network():
                        return
                    return forward_http_to_center(self, hub, target, self.body())
                return orig(self)
            return do_write_with_forward

        handler_cls.do_GET = do_get_with_forward
        for method in ("do_POST", "do_PUT", "do_DELETE", "do_PATCH"):
            setattr(handler_cls, method, with_forward(getattr(handler_cls, method)))
