"""MOCK_VOICE for the iOS and web voice modes (docs/assistant/voice.md 6.8, 6.11; web/e2e/voice.mjs): the voice extension at protocol 2, beside the protocol 1 script
that mock_hub.py keeps for Android (docs/android/android.md"Voice chat"). mock_hub.py loads it when MOCK_VOICE is set and hands
it its own module (`install`); everything here is made up.

What it adds, under /api/v1/extensions and the old /api/v1/plugins alike:
  GET  /api/v1/extensions                      the voice extension, running (needs_setup with MOCK_VOICE=setup)
  GET  …/voice/info                            protocol 2 and its features (404 with MOCK_VOICE=p1: an extension too old)
  GET  …/voice/-/                              its settings page (Settings › Extensions › the voice extension)
  GET  …/voice/models, …/voice/voices          as the protocol 1 mock has them; /voices fails, waits or says stale
                                               on demand (#2411): MOCK_VOICE_VOICES=fail|slow|slowfail|flaky|stale|
                                               none, the same per request with ?mock=…, or for the rest of the run
                                               with GET /mock/voice2?voices=fail|slow|slowfail|flaky|stale|none|ok
  GET  …/voice/ws                              a start with protocol 2 and a target gets the script below; any other
                                               start is handed to mock_hub.py's protocol 1 script unchanged
  POST …/voice/speak                           a text read aloud (docs/assistant/voice.md 4.15, #5004): `speak` in the
                                               features, and a quiet 440 Hz tone as audio/pcm at 24 kHz, streamed in
                                               100 ms pieces at about real time, MOCK_VOICE_SPEAK_SECONDS long (3 by
                                               default). MOCK_VOICE_SPEAK=ok|fail|slow|off: the tone / 502
                                               upstream_failed / the tone after 12 s (the phone's wait for the first
                                               audio runs out) / an extension from before it (no `speak`, a 404); or
                                               for the rest of the run GET /mock/voice2?speak=…&speak_seconds=…
  GET  …/voice/ws, start {"mode": "meeting"}   a meeting call (#3862 phase 4): scripts/mock/voice_meeting_mock.py, which
                                               also refuses an ordinary call bound to a room (meeting_room) and adds
                                               `meeting` to the features; GET /mock/voice_meeting shows what it got
  GET  /mock/voice2                            what the app sent (starts, texts, interrupts, resends, the PCM frames: how
                                               many, their bytes and sizes, how many were all zero, how many times it
                                               asked for the voices, the texts it had read aloud: speaks, newest last),
                                               the script's steps, how many protocol 2 sockets closed, the script's
                                               pace, and the speak mode and length; ?unprompted=1 has every call going
                                               on hand over something nobody was heard asking for (#5904: run refused,
                                               unprompted; resend, the app's Send Anyway, sends it); the starts keep
                                               `surface` ("call" for a system call, #9290), and `holds` the app's hold
                                               frames, oldest first (true on, false off)
  {"type":"hold","on":true|false}              #9290, feature `hold`: the call goes on hold and comes back. On answers
                                               link paused at once, off link waking then link live, as the extension
                                               does; a repeated value is kept in `holds` and answered by nothing. While
                                               held the script's own pause and wake send no link frame (the call stays
                                               paused till the off). A meeting call ignores it
  GET  …/voice/avatar/ws?call=…                #29298, feature `avatar` (docs/assistant/voice.md 5.13): off until GET
                                               /mock/voice2?avatar=on, so every other test sees the call as before. A
                                               start that offers {"avatar": {"video": ["h264"], "audio": ["opus"]}} then
                                               gets `avatar` in ready's features and ready.avatar {state: starting,
                                               token}, then avatar{live}, and every binary frame with its type byte:
                                               0x02 Opus ([gen 4B][pts_us 8B] + packet) while the voice speaks, 0x01
                                               PCM otherwise; GET …/voice/avatar/ws?call=<token> (404
                                               avatar_not_found for any other; a newer one closes the older, 1000
                                               replaced) gets the made-up avatar (scripts/mock/avatar/fixture.bin,
                                               make_fixture.sh) once the app said avatar_view{on:true}, from a keyframe:
                                               teal idle pictures (gen 0) between replies, orange speech pictures with
                                               the reply's gen while the voice speaks. A clear says the cut gen; the
                                               cut reply's pictures go on with that gen until the avatar answers the
                                               clear (?avatar_answer=<ms>, default 200; none: no answer, 2 s) and for
                                               300 ms after it (the app drops them), and a reply begun meanwhile starts
                                               at the answer (with no answer: as PCM, in reply frames of its own).
                                               ?avatar_video=stop|on stops and restarts the pictures (the socket stays);
                                               ?avatar_reply=on|off|pcm|late has every call with an avatar speak or
                                               stop now (pcm: a reply the avatar did not answer in time, as PCM, its
                                               gen used up; late: its start goes, its pictures carry its gen, no Opus
                                               comes, and 1.5 s on it goes on as PCM inside that same reply, pictures
                                               gen 0 again); ?avatar_state=lost: the avatar left (off, lost), replies as
                                               PCM, no video; ?avatar_loss=1: a packet lost, nothing until the next
                                               keyframe; ?avatar=failed: ready.avatar off (create_failed), all PCM;
                                               ?avatar_pause=<ms> (default 500): the pause between words (Opus DTX, no
                                               packets) 1 s into each reply's voice, avatar_pausing true while one is
                                               in it; /mock/voice2 lists avatar_views (the app's on/off, oldest first),
                                               avatar_sockets (opened), avatar_sent (pictures by kind) and avatar_clears
The model configuration's use plugin.voice comes from mock_hub.py's own MOCK_VOICE code.

The script (seconds after ready): the user's words come in as captions (partial, then final) and the voice hands them
over (run sending → sent → working, the instruction in the conversation, the conversation working); the upstream pauses
and comes back; a question card arrives and the voice asks it (ask asking; answered by voice at 21 s unless it was
tapped first: then released; the answer's caption comes after the voice began to reply, with before); a second
instruction is refused for the computer's unsent line (run refused, input_draft; resend picks it up); the first one is
done and read out. interrupt while the voice speaks: clear.
"""
import base64
import hashlib
import json
import math
import os
import struct
import threading
import time
import uuid
from datetime import datetime, timedelta, timezone

EXTENSION = "voice"
# MOCK_VOICE_PACE=0.1: the script ten times as fast (test_voice_mock.py); 1 for the app, at a pace a screen can follow.
PACE = float(os.environ.get("MOCK_VOICE_PACE") or "1")
# speech_gate (#5904): a run refused unprompted can be sent again (resend), and start takes speech_gate. hold (#9290):
# the app's hold frame pauses the upstream until its off.
FEATURES = ["target", "runs", "asks", "resume", "suspend", "speech_gate", "hold"]
LOG = {"starts": [], "texts": [], "interrupts": 0, "resends": [], "audio": 0, "audio_bytes": 0, "audio_sizes": {}, "audio_silent": 0, "steps": [], "closes": 0, "voices": 0,
       "speaks": [], "talks_ignored": 0, "holds": [],
       "avatar_views": [], "avatar_sockets": 0, "avatar_sent": {"idle": 0, "speech": 0, "stale": 0, "voice": 0, "pcm": 0, "late": 0}, "avatar_clears": []}
# The talking-head avatar (#29298): whether the extension has one (off: as before it), and whether its pictures flow.
AVATAR = {"mode": "off", "video": "on", "answer": 200, "pause": 500}
AVATAR_MODES = ("off", "on", "failed")
# voice_meeting_mock.py once install loaded it: the meeting calls (#3862 phase 4).
MEETING = None
# How POST …/speak answers (#5004): ok the tone, fail a 502 upstream_failed, slow the tone after SPEAK_SLOW seconds,
# off as an extension from before it (no `speak` in the features, the route a 404). seconds: how long the tone is.
SPEAK = {"mode": os.environ.get("MOCK_VOICE_SPEAK", "") or "ok",
         "seconds": float(os.environ.get("MOCK_VOICE_SPEAK_SECONDS") or "3")}
SPEAK_MODES = ("ok", "fail", "slow", "off")
SPEAK_SLOW = float(os.environ.get("MOCK_VOICE_SPEAK_SLOW") or "12")  # test_voice_mock.py shortens it
SPEAK_RATE = 24000
HUB_MODE = {"mode": lambda: "1"}  # MOCK_VOICE as install sees it (the extension's state)
CALLS = []  # the protocol 2 calls going on (GET /mock/voice2?unprompted=1 reaches them)
CALLS_LOCK = threading.Lock()


def features():
    """What /info and ready list: speak unless the mock plays an extension from before it."""
    return FEATURES + ([] if SPEAK["mode"] == "off" else ["speak"])
PREFIXES = ("/api/v1/extensions", "/api/v1/plugins")
# How GET …/voices answers (#2411): "" its list; fail a 502 (the hub could not reach the extension); slow its list
# after VOICES_DELAY seconds (the pickers' Loading voices…); slowfail a 502 after VOICES_DELAY seconds (a failure
# that takes longer than a picker's reopen gap: no asking in a loop while the menu redraws); flaky a 502 for the
# first two asks, then its list (the pickers' retry); stale its list marked stale (the hub answered with the last
# good one); none an empty list (a model without voices: the pickers' None for this model).
VOICES = {"mode": os.environ.get("MOCK_VOICE_VOICES", ""), "failed": 0}
VOICES_DELAY = float(os.environ.get("MOCK_VOICE_VOICES_DELAY") or "6")
VOICES_MODES = ("", "ok", "fail", "slow", "slowfail", "flaky", "stale", "none")

# The script's steps, as (seconds after ready, name); the names are what /mock/voice2 lists as they happen.
STEPS = [
    (1.2, "partial"), (2.6, "final"), (3.2, "sending"), (3.6, "handed"), (4.4, "sent"), (5.2, "working"),
    (6.4, "quiet"), (8.0, "paused"), (11.0, "live"), (12.0, "ask"), (21.0, "answered"), (23.0, "second"),
    (24.0, "refused"), (30.0, "done"), (35.0, "quiet"),
]


def _now():
    return datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")


def install(hub):
    """Wraps mock_hub.py's voice routes with protocol 2; returns the new voice_route."""
    old_route = hub.voice_route

    def mode():
        return hub.VOICE_MODE or "1"

    def extension():  # as mock_hub.py's protocol 1 list had it (the Android screenshots keep their words)
        if mode() == "off":
            return {"id": EXTENSION, "name": "语音", "kind": "voice", "status": "error", "error": "插件进程退出了"}
        if mode() == "setup":
            return {"id": EXTENSION, "name": "语音", "kind": "voice", "status": "needs_setup",
                    "needs_setup": ["还没填实时语音服务的 Key"]}
        return {"id": EXTENSION, "name": "语音", "kind": "voice", "status": "running"}

    def detail():
        """Settings › Extensions › the voice extension: the built-in one's form, its key set."""
        fields = [
            {"name": "url", "type": "string", "title": "服务地址", "format": "uri",
             "description": "兼容 GPT-Live 的会话地址，wss://<主机>/v1/live"},
            {"name": "dialect", "type": "string", "title": "协议", "default": "live",
             "enum": [{"value": "live", "title": "GPT-Live"}, {"value": "codex", "title": "Codex (gpt-live-1-codex)"}]},
        ]
        return {**extension(), "version": "202611090000", "source": "builtin", "enabled": True,
                "description": "和当前对话实时语音：快模型听你说、替你转交，慢活交给 Agent。", "contributes": {"voice": ["voice"]},
                "form": {"fields": fields}, "config": {"url": "wss://voice.example.com/v1/live", "dialect": "live"},
                "secrets": [{"name": "key", "title": "API Key", "set": mode() != "setup"}],
                "permissions": [{"key": "hub_api", "title": "完整使用 hub",
                                 "detail": "拿到 hub 的地址和 token，能做 hub 主人能做的一切：读知识库、驱动各台电脑上的 Agent……"}]}

    def voices(handler, q):
        LOG["voices"] += 1
        how = (q.get("mock") or [VOICES["mode"]])[0]
        if how == "flaky" and VOICES["failed"] < 2:
            VOICES["failed"] += 1
            how = "fail"
        if how == "slowfail":
            time.sleep(VOICES_DELAY)
            how = "fail"
        if how == "fail":
            handler.send_json({"error": "plugin voice is not answering: connection refused"}, 502)
            return
        if how == "slow":
            time.sleep(VOICES_DELAY)
        out = dict(hub.VOICE_VOICES.get(q.get("model", [hub.VOICE_MODELS["default"]])[0], {"voices": []}))
        if how == "none":
            out = {"voices": []}
        if how == "stale":
            out["stale"] = True
        handler.send_json(out)

    def route(handler, p, q):
        if not hub.VOICE_MODE:
            return False
        if p == "/mock/voice_meeting":
            return meeting_route(handler, q)
        if p == "/mock/voice2":
            how = (q.get("voices") or [None])[0]
            if how is not None and how in VOICES_MODES:
                VOICES["mode"], VOICES["failed"] = ("" if how == "ok" else how), 0
            speak_how = (q.get("speak") or [None])[0]
            if speak_how in SPEAK_MODES:
                SPEAK["mode"] = speak_how
            try:
                SPEAK["seconds"] = max(0.0, min(60.0, float((q.get("speak_seconds") or [SPEAK["seconds"]])[0])))
            except ValueError:
                pass
            avatar_how = (q.get("avatar") or [None])[0]
            if avatar_how in AVATAR_MODES:
                AVATAR["mode"] = avatar_how
            video_how = (q.get("avatar_video") or [None])[0]
            if video_how in ("on", "stop"):
                AVATAR["video"] = video_how
            answer_how = (q.get("avatar_answer") or [None])[0]
            if answer_how == "none":
                AVATAR["answer"] = None
            elif answer_how is not None:
                try:
                    AVATAR["answer"] = max(0, min(2000, int(answer_how)))
                except ValueError:
                    pass
            pause_how = (q.get("avatar_pause") or [None])[0]
            if pause_how is not None:
                try:
                    AVATAR["pause"] = max(0, min(5000, int(pause_how)))
                except ValueError:
                    pass
            reply_how = (q.get("avatar_reply") or [None])[0]
            state_how = (q.get("avatar_state") or [None])[0]
            loss = (q.get("avatar_loss") or [None])[0] == "1"
            with CALLS_LOCK:
                calls = [c for c in CALLS if c.media is not None]
            for call in calls:
                if state_how == "lost":
                    call.media.lose()
                if loss:
                    call.media.packet_lost()
                if reply_how == "pcm":
                    call.media.pcm_next = True
                if reply_how == "late":
                    call.media.late_next = True
                if reply_how in ("on", "off", "pcm", "late"):
                    call.speak(reply_how != "off")
            if (q.get("unprompted") or [None])[0] == "1":
                with CALLS_LOCK:
                    calls = list(CALLS)
                for call in calls:
                    call.unprompted()
            with CALLS_LOCK:
                media = [c.media for c in CALLS if c.media is not None]
            pausing = any(m.pausing() for m in media)
            handler.send_json(dict(LOG, pace=PACE, voices_mode=VOICES["mode"] or "ok", speak_mode=SPEAK["mode"],
                                   speak_seconds=SPEAK["seconds"], avatar_mode=AVATAR["mode"], avatar_video=AVATAR["video"],
                                   avatar_pause=AVATAR["pause"], avatar_pausing=pausing))
            return True
        if p == "/api/v1/extensions":
            handler.send_json({"extensions": [extension()]})
            return True
        if p == "/api/v1/plugins":
            handler.send_json({"plugins": [extension()]})
            return True
        for prefix in PREFIXES:
            base = prefix + "/" + EXTENSION + "/"
            if not p.startswith(base):
                continue
            rest = p[len(base):]
            if mode() == "off":
                handler.send_json({"error": "no such extension"}, 404)
            elif rest == "info":
                if mode() == "p1":
                    handler.send_json({"error": "not found"}, 404)
                else:
                    setup = ["还没填实时语音服务的 Key"] if mode() == "setup" else []
                    handler.send_json({"protocol": 2, "features": features(), "setup": setup, "warnings": []})
            elif rest == "models":
                handler.send_json(hub.VOICE_MODELS)
            elif rest == "voices":
                voices(handler, q)
            elif rest in ("-", "-/") and handler.command == "GET":
                handler.send_json(detail())
            elif rest == "ws":
                serve(hub, handler)
            elif rest == "avatar/ws":
                serve_avatar(handler, q)
            else:
                handler.send_json({"error": "not found"}, 404)
            return True
        return old_route(handler, p, q)

    hub.MOCK_HELP.append("MOCK_VOICE=setup|p1  语音扩展：需要设置（还没填 Key）/ 协议 1 的旧扩展（/info 404）；"
                         "iOS 语音模式的协议 2 脚本见 scripts/mock/voice_mock.py，GET /mock/voice2 看 App 发了什么")
    hub.MOCK_HELP.append("MOCK_VOICE_VOICES=fail|slow|slowfail|flaky|stale|none  语音扩展的音色列表：502 / 晚 MOCK_VOICE_VOICES_DELAY 秒（默认 6）/ "
                         "晚 MOCK_VOICE_VOICES_DELAY 秒再 502 / 前两次 502 / 标成 stale / 空列表；运行中用 GET /mock/voice2?voices=… 改（#2411）")
    hub.MOCK_HELP.append("MOCK_VOICE_SPEAK=ok|fail|slow|off  POST …/voice/speak (a text read aloud, #5004): a quiet tone of "
                         "MOCK_VOICE_SPEAK_SECONDS seconds (default 3) as audio/pcm at 24 kHz, at about real time / 502 "
                         "upstream_failed / the tone after 12 s / an extension from before it (no speak feature, 404); "
                         "while it runs: GET /mock/voice2?speak=…&speak_seconds=…")
    # mock_hub.py's do_POST has no voice hook: the speak route goes in front of the first route it asks
    # (custom_models_route, defined before this module is loaded and looked up by name on every request).
    old_post_route = hub.custom_models_route

    def post_route(h, method, p, q, body=b""):
        if method == "POST" and hub.VOICE_MODE and any(p == prefix + "/" + EXTENSION + "/speak" for prefix in PREFIXES):
            speak(h, body)
            return True
        return old_post_route(h, method, p, q, body)

    hub.custom_models_route = post_route
    HUB_MODE["mode"] = mode
    global MEETING
    import voice_meeting_mock
    MEETING = voice_meeting_mock
    meeting_route = voice_meeting_mock.install(hub)
    return route


# ---------- reading a text aloud (POST …/speak) ----------

def tone(seconds):
    """A quiet 440 Hz tone, PCM16 little-endian mono at SPEAK_RATE: what the mock's voice says."""
    n = int(seconds * SPEAK_RATE)
    return b"".join(struct.pack("<h", int(1600 * math.sin(2 * math.pi * 440 * i / SPEAK_RATE))) for i in range(n))


def speak(h, body):
    """POST …/speak as the built-in extension answers it (server/internal/modules/voice/speak.go): the text logged, then the
    voice as it comes (chunked, 100 ms at a time), or an error before any audio."""
    try:
        req = json.loads(body or b"{}")
    except ValueError:
        req = None
    if not isinstance(req, dict):
        h.send_json({"error": "the body is JSON: {text, model?, voice?, lang?}", "code": "bad_request"}, 400)
        return
    mode = SPEAK["mode"]
    voice = HUB_MODE["mode"]()
    if mode == "off" or voice in ("off", "p1"):  # an extension from before it, or none running
        h.send_json({"error": "not found"}, 404)
        return
    LOG["speaks"].append({k: req.get(k) for k in ("text", "model", "voice", "lang")})
    if voice == "setup":
        h.send_json({"error": "no realtime voice service is set up yet", "code": "no_upstream"}, 503)
        return
    if not str(req.get("text") or "").strip():
        h.send_json({"error": "no text to read", "code": "bad_request"}, 400)
        return
    if mode == "fail":
        h.send_json({"error": "the realtime voice service did not read it: HTTP 500", "code": "upstream_failed"}, 502)
        return
    if mode == "slow":
        time.sleep(SPEAK_SLOW)
    pcm = tone(SPEAK["seconds"])
    piece = SPEAK_RATE * 2 // 10  # 100 ms
    try:
        h.send_response(200)
        h.send_header("Content-Type", "audio/pcm")
        h.send_header("X-Persona-Audio-Rate", str(SPEAK_RATE))
        h.send_header("Cache-Control", "no-store")
        h.send_header("Transfer-Encoding", "chunked")
        h.end_headers()
        for i in range(0, len(pcm), piece):
            chunk = pcm[i:i + piece]
            h.wfile.write(b"%x\r\n%s\r\n" % (len(chunk), chunk))
            h.wfile.flush()
            if i + piece < len(pcm):
                time.sleep(0.1)
        h.wfile.write(b"0\r\n\r\n")
        h.wfile.flush()
    except OSError:
        h.close_connection = True  # the phone hung up (Stop Speaking, the next answer)


# ---------- the socket ----------

class _Recorder:
    """The request's input, keeping what was read so a protocol 1 start can be read again by the old script."""

    def __init__(self, raw):
        self.raw = raw
        self.seen = bytearray()

    def read(self, n):
        data = self.raw.read(n)
        self.seen += data
        return data


class _Replay:
    """The handler for mock_hub.py's protocol 1 script, after this module took the upgrade: the bytes it read come
    first, and the upgrade it would answer is already sent."""

    def __init__(self, h, seen):
        self._h = h
        self.headers = h.headers
        self.wfile = h.wfile
        self.rfile = _Prefixed(bytes(seen), h.rfile)

    def send_response(self, *a): pass
    def send_header(self, *a): pass
    def end_headers(self): pass

    def __setattr__(self, name, value):
        # close_connection and the like are the real handler's.
        if name in ("headers", "wfile", "rfile", "_h"):
            object.__setattr__(self, name, value)
        else:
            setattr(self._h, name, value)


class _Prefixed:
    """`first`, then the rest of the connection (only `read(n)`, as the script reads it)."""

    def __init__(self, first, rest):
        self.first, self.rest = first, rest

    def read(self, n):
        out, self.first = self.first[:n], self.first[n:]
        return out + self.rest.read(n - len(out)) if len(out) < n else out


def _upgrade(h):
    key = h.headers.get("Sec-WebSocket-Key", "")
    accept = base64.b64encode(hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()).decode()
    h.send_response(101, "Switching Protocols")
    h.send_header("Upgrade", "websocket")
    h.send_header("Connection", "Upgrade")
    h.send_header("Sec-WebSocket-Accept", accept)
    h.end_headers()
    h.wfile.flush()


def _read_frame(r):
    """(opcode, payload) of the next frame, or None when the connection closed."""
    hd = r.read(2)
    if len(hd) < 2:
        return None
    op, n = hd[0] & 0x0F, hd[1] & 0x7F
    if n == 126:
        n = struct.unpack(">H", r.read(2))[0]
    elif n == 127:
        n = struct.unpack(">Q", r.read(8))[0]
    mask = r.read(4) if hd[1] & 0x80 else b"\0\0\0\0"
    data = r.read(n)
    return op, bytes(b ^ mask[i % 4] for i, b in enumerate(data))


def serve(hub, h):
    _upgrade(h)
    rec = _Recorder(h.rfile)
    first = None
    while first is None:
        frame = _read_frame(rec)
        if frame is None:
            return
        op, payload = frame
        if op == 1:
            try:
                first = json.loads(payload or b"{}")
            except ValueError:
                first = {}
    if MEETING is not None and MEETING.take(hub, h, first):  # a meeting call, or an ordinary one bound to a room
        return
    if first.get("type") != "start" or (first.get("protocol") or 1) < 2 or not first.get("target"):
        # Android and other protocol 1 clients: the old script, from the frame it was sent.
        hub.voice_socket(_Replay(h, rec.seen))
        return
    Call(hub, h, first).run()


class Call:
    def __init__(self, hub, h, start):
        self.hub, self.h, self.start = hub, h, start
        self.lock = threading.Lock()
        self.open = True
        self.speaking = False
        self.cut = threading.Event()
        target = start.get("target") or {}
        self.mid, self.sid = target.get("machine_id", ""), target.get("session_id", "")
        # the hub's own row, not all_sessions()'s copy: the state changes below are what its sessions push sends
        self.session = next((s for s in hub.SESSIONS + hub.ASSISTANT if s["machine_id"] == self.mid and s["session_id"] == self.sid), None)
        self.label = "Persona" if (self.session or {}).get("assistant") else "Claude"
        self.runs = {}
        self.ask = None
        # this call made the conversation work and its script has not reached done yet
        self.left_working = False
        # the app put the call on hold (#9290): its upstream stays paused till the off
        self.held = False
        LOG["starts"].append({k: start.get(k) for k in ("model", "voice", "protocol", "target", "recent", "history", "resume",
                                                        "echo_cancellation", "speech_gate", "surface", "avatar")})
        offer = start.get("avatar") if isinstance(start.get("avatar"), dict) else {}
        # The extension has an avatar and the app takes what it sends (H.264 and Opus).
        self.avatar = AVATAR["mode"] in ("on", "failed") and "h264" in (offer.get("video") or []) and "opus" in (offer.get("audio") or [])
        # failed: the session could not start before ready (ready.avatar off, create_failed); the voice comes as PCM
        self.avatar_failed = self.avatar and AVATAR["mode"] == "failed"
        self.media = Media(self) if self.avatar and not self.avatar_failed else None
        self.avatar_token = uuid.uuid4().hex if self.avatar else None

    # frames out

    def frame(self, op, data):
        n = len(data)
        hdr = bytes([0x80 | op]) + (bytes([n]) if n < 126 else bytes([126]) + struct.pack(">H", n) if n < 65536 else bytes([127]) + struct.pack(">Q", n))
        with self.lock:
            if not self.open:
                return
            self.h.wfile.write(hdr + data)
            self.h.wfile.flush()

    def say(self, obj):
        self.frame(0x1, json.dumps(obj, ensure_ascii=False).encode())

    def caption(self, cid, role, text, final=True, before=None):
        frame = {"type": "transcript", "id": cid, "role": role, "text": text, "final": final}
        if before:
            frame["before"] = before
        self.say(frame)

    def run_frame(self, rid, state, **kw):
        run = self.runs.setdefault(rid, {"type": "run", "id": rid, "msg_ids": [rid], "base_seq": self._base(), "started_at": _now()})
        run.update(kw, state=state)
        self.say(dict(run))

    def link(self, state):
        self.say({"type": "link", "state": state})

    def hold(self, on):
        """The app's hold frame (#9290): paused at once on, waking then live off; a repeated value changes nothing."""
        LOG["holds"].append(on)
        if on == self.held:
            return
        self.held = on
        if on:
            self.link("paused")
        else:
            self.link("waking")
            self.link("live")

    def speak(self, on):
        if self.media is not None:  # the avatar speaks: its Opus and pictures, on its own clock
            self.speaking = on
            self.media.reply(on)
            return
        if on and not self.speaking:
            self.speaking = True
            threading.Thread(target=self._audio, daemon=True).start()
        elif not on:
            self.speaking = False

    def _audio(self):  # 20 ms of 24 kHz PCM16 silence every 20 ms while the voice speaks
        chunk = bytes(960)
        if self.avatar:  # with the avatar negotiated every binary frame has its type byte (0x01: PCM)
            chunk = b"\x01" + chunk
        while self.open and self.speaking:
            try:
                self.frame(0x2, chunk)
            except OSError:
                return
            time.sleep(0.02)

    # the conversation, as the hub would change it

    def _base(self):
        items = self.hub.ITEMS.get(self.sid) or []
        return items[-1]["seq"] if items else 0

    def _items(self, new):
        items = self.hub.ITEMS.get(self.sid)
        if items is None:
            return
        before = items[-1]["seq"] if items else 0
        self.hub.ITEMS[self.sid] = items + new
        for send, _ in list(self.hub.LIVE):
            try:
                send({"type": "items", "machine_id": self.mid, "session_id": self.sid, "items": new, **self.hub.span(new, before)})
            except Exception:
                pass

    def _state(self, state, activity=None):
        if self.session is None:
            return
        self.session.update(state=state, status="working" if state == "working" else "idle", state_since=_now(), updated_at=_now(),
                            activity=activity)
        self.hub.push_machine(self.mid)

    def _send_instruction(self, rid, task):
        self._items([self.hub.it("user", "text", 0, text=task, client_msg_id=rid)])
        self._state("working", "在跑测试")
        self.left_working = True

    def _card(self):
        ix = {"id": "ix_voice_%s" % uuid.uuid4().hex[:8], "machine_id": self.mid, "session_id": self.sid,
              "session_title": (self.session or {}).get("title", ""), "kind": "question", "tool_name": "AskUserQuestion",
              "created_at": _now(), "expires_at": (datetime.now(timezone.utc) + timedelta(minutes=30)).isoformat().replace("+00:00", "Z"),
              "questions": [{"question": "数据库用哪个？", "header": "数据库", "multi_select": False, "options": [
                  {"label": "Postgres (Recommended)", "description": "和线上一样，迁移脚本不用改"},
                  {"label": "SQLite", "description": "本地开发更轻，不用起容器"}]}]}
        self.hub.INTERACTIONS.append(ix)
        for send, _ in list(self.hub.LIVE):
            try:
                send({"type": "interaction", "interaction": ix})
            except Exception:
                pass
        return ix["id"]

    def _pending(self, ix_id):
        return any(x["id"] == ix_id for x in self.hub.INTERACTIONS)

    def _answer(self, ix_id):
        self.hub.INTERACTIONS[:] = [x for x in self.hub.INTERACTIONS if x["id"] != ix_id]
        for send, _ in list(self.hub.LIVE):
            try:
                send({"type": "interaction_resolved", "id": ix_id})
            except Exception:
                pass

    # the script

    def step(self, name):
        LOG["steps"].append(name)
        first, second = "voice-7c1e4a90b2d35f68", "voice-2b8d0e6f4a1c9375"
        task = "修登录页失败的测试" if self.label == "Claude" else "查明天下午的日程"
        if name == "partial":
            self.caption("u1", "user", "帮我把登录页", final=False)
        elif name == "final":
            self.caption("u1", "user", "帮我把登录页那个失败的测试修一下" if self.label == "Claude" else "查一下明天下午有什么会")
        elif name == "sending":
            self.run_frame(first, "sending", task=task)
        elif name == "handed":
            self.caption("a1", "assistant", "好，交给 Claude 了。" if self.label == "Claude" else "好，这就去查。")
            self.speak(True)
        elif name == "sent":
            self._send_instruction(first, task)
            self.run_frame(first, "sent")
        elif name == "working":
            self.run_frame(first, "working")
        elif name == "quiet":
            self.speak(False)
        elif name in ("paused", "live"):
            if not self.held:  # on hold it stays paused till the off (hold)
                self.link(name)
        elif name == "ask":
            self.ask = self._card()
            self.run_frame(first, "needs_you")
            self.say({"type": "ask", "interaction_id": self.ask, "state": "asking"})
            self.caption("a2", "assistant", "%s 问：数据库用哪个？Postgres，还是 SQLite？" % self.label)
        elif name == "answered":
            if self.ask and self._pending(self.ask):
                self._answer(self.ask)
                self.say({"type": "ask", "interaction_id": self.ask, "state": "answered", "by": "voice"})
                # A late caption (#5673): the voice begins to answer before the user's caption comes, which goes
                # before that answer; the answer goes on in its own line.
                self.caption("a3", "assistant", "好，", final=False)
                self.caption("u3", "user", "第一个", before="a3")
                self.caption("a3", "assistant", "好，告诉它了。")
            elif self.ask:
                self.say({"type": "ask", "interaction_id": self.ask, "state": "released", "by": "elsewhere"})
            self.run_frame(first, "working")
        elif name == "second":
            self.caption("u4", "user", "顺便把 lint 也修了")
            self.run_frame(second, "sending", task="顺便把 lint 也修了")
        elif name == "refused":
            self.run_frame(second, "refused", code="input_draft", message="电脑上 Claude 的输入框里有没发出去的内容",
                           draft="[⧉ Selected 3 lines from foo.go] fix it", clearable="fix it")
            self.caption("a4", "assistant", "%s 的输入框里有没发出去的字，要清空再发吗？" % self.label)
        elif name == "done":
            answer = "登录页的测试修好了，改了 Login.tsx 和 session.go 两处。"
            self._items([self.hub.it("assistant", "text", 0, text=answer)])
            self._state("idle")
            self.left_working = False
            self.run_frame(first, "done")
            self.caption("a5", "assistant", answer)
            self.speak(True)

    def script(self, began):
        for at, name in STEPS:
            if self.cut.wait(max(began + at * PACE - time.monotonic(), 0)) or not self.open:
                return
            try:
                self.step(name)
            except OSError:
                return

    def unprompted(self):
        """The voice hands over something nobody was heard asking for: the user-speech gate holds it back (#5904)."""
        LOG["steps"].append("unprompted")
        try:
            self.run_frame("voice-9a4c2e7b1d3f5086", "refused", task="顺便发布新版本", code="unprompted", resendable=True)
            self.caption("a6", "assistant", "刚才没听到你新的请求，为了安全先没发；要做的话再说一遍，或者点屏幕上的「仍然发送」。")
        except OSError:
            pass

    def resend(self, msg):
        rid = msg.get("id", "")
        LOG["resends"].append({"id": rid, "clear_draft": msg.get("clear_draft")})
        if rid not in self.runs:
            return
        self.run_frame(rid, "sending", resendable=None)
        self._send_instruction(rid, self.runs[rid].get("task", ""))
        self.run_frame(rid, "working", code=None, draft=None, clearable=None, message=None)

    def run(self):
        target = self.start.get("target") or {}
        # Register before ready: a client may request ?unprompted=1 immediately
        # after receiving it. Appending afterward left an empty-call window in
        # which the request was acknowledged but no run was ever emitted.
        with CALLS_LOCK:
            CALLS.append(self)
        ready = {"type": "ready", "protocol": 2, "features": features() + (["avatar"] if self.avatar else []),
                  "input_rate": 16000, "output_rate": 24000,
                  "model": self.start.get("model") or self.hub.VOICE_MODELS["default"], "voice": self.start.get("voice"),
                  "target": {"machine_id": target.get("machine_id"), "session_id": target.get("session_id"),
                             "kind": "main" if self.label == "Persona" else "agent",
                             "title": (self.session or {}).get("title", ""),
                             "agent_label": "" if self.label == "Persona" else "Claude Code", "machine_name": self.mid}}
        if self.avatar_failed:
            ready["avatar"] = {"state": "off", "reason": "create_failed", "token": self.avatar_token}
        elif self.avatar:
            ready["avatar"] = {"state": "starting", "token": self.avatar_token}
        self.say(ready)
        threading.Thread(target=self.script, args=(time.monotonic(),), daemon=True).start()
        if self.media is not None:
            self.media.start()
        r = self.h.rfile
        try:
            while True:
                frame = _read_frame(r)
                if frame is None:
                    break
                op, payload = frame
                if op == 2:
                    LOG["audio"] += 1
                    LOG["audio_bytes"] += len(payload)
                    size = str(len(payload))
                    LOG["audio_sizes"][size] = LOG["audio_sizes"].get(size, 0) + 1
                    if not any(payload):  # all zero: what a muted microphone sends
                        LOG["audio_silent"] += 1
                    continue
                if op == 8:
                    break
                if op == 9:
                    self.frame(0xA, payload)
                    continue
                if op != 1:
                    continue
                msg = json.loads(payload or b"{}")
                kind = msg.get("type")
                self.hub.LOG.write("  VOICE2 %s\n" % kind)
                self.hub.LOG.flush()
                if kind == "interrupt":
                    LOG["interrupts"] += 1
                    if self.speaking:
                        if self.media is not None:  # clear, then reply{end}, as a cut sends them
                            self.speaking = False
                            self.media.clear()
                        else:
                            self.speak(False)
                            self.say({"type": "clear"})
                elif kind == "avatar_view":
                    LOG["avatar_views"].append(msg.get("on") is True)
                    if self.media is not None:
                        self.media.view(msg.get("on") is True)
                elif kind == "text":
                    LOG["texts"].append(msg.get("text", ""))
                    self.caption("t%d" % len(LOG["texts"]), "user", msg.get("text", ""))
                elif kind == "resend":
                    self.resend(msg)
                elif kind == "talk":  # a meeting call's frame (voice_meeting_mock.py): an ordinary call ignores it
                    LOG["talks_ignored"] += 1
                elif kind == "hold":
                    self.hold(msg.get("on") is True)
        except OSError:
            pass
        finally:
            self.open = False
            if self.media is not None:
                self.media.stop()
            with CALLS_LOCK:
                if self in CALLS:
                    CALLS.remove(self)
            self.cut.set()
            self.h.close_connection = True
            # A call that closed before its script's done (Continue's, or the one a new voice replaced) leaves the
            # conversation as it found it: the next call's script starts from an idle conversation, whose line shows the
            # instruction being handed over (web/e2e/voice.mjs waits for it), not the work this one left behind.
            if self.left_working:
                self._state("idle")
            LOG["closes"] += 1


# ---------- the talking-head avatar (#29298) ----------

FIXTURE_PATH = os.path.join(os.path.dirname(os.path.abspath(__file__)), "avatar", "fixture.bin")
_FIXTURE = {}


def fixture():
    """The made-up avatar pictures and voice (scripts/mock/avatar/make_fixture.swift): {'I': idle pictures, 'S': speech pictures,
    'A': voice packets}, each a list of (keyframe, payload)."""
    if not _FIXTURE:
        data = open(FIXTURE_PATH, "rb").read()
        assert data[:4] == b"PAVF" and data[4] == 1, "not an avatar fixture"
        out, i = {"I": [], "S": [], "A": []}, 5
        while i < len(data):
            kind, flags = chr(data[i]), data[i + 1]
            n = struct.unpack(">I", data[i + 4:i + 8])[0]
            out[kind].append((bool(flags & 1), data[i + 8:i + 8 + n]))
            i += 8 + n
        _FIXTURE.update(out)
    return _FIXTURE


def opus_frame(gen, pts_us, packet):
    return bytes([0x02]) + struct.pack(">IQ", gen, pts_us) + packet


def video_frame(gen, pts_us, key, unit):
    return bytes([0x11, 1 if key else 0]) + struct.pack(">IQ", gen, pts_us) + unit


class Media:
    """One call's avatar as the hub relays it: a 20 ms clock on the avatar's timeline (pts from the call's ready). While
    a reply is spoken, every tick sends its voice packet (none for its first 300 ms: the TTS's leading silence, which
    Opus DTX does not send) and every second tick a speech picture with the reply's gen; between replies every second tick an idle
    picture (gen 0). Pictures go only to an open video socket the app said it views, from a keyframe on."""

    TICK = 0.02
    LEAD = 15  # ticks of a reply's leading silence: its first voice packet comes 300 ms after its first picture
    LATE = 75  # ticks a reply whose start went waits for the avatar's audio before it goes on as PCM (1.5 s)
    PAUSE_AT = LEAD + 50  # a pause between words 1 s into the voice: ?avatar_pause ms of no packets (Opus DTX)

    def __init__(self, call):
        self.call = call
        self.lock = threading.Lock()
        self.gen = 0
        self.replying = False
        self.viewing = False
        self.socket = None
        self.need_key = True
        self.tick = 0
        self.speech_at = 0  # the reply's tick count, 0 at its start
        self.idle_at = 0
        self.tail_gen = 0  # a cut reply's gen, on its pictures until tail_until (the clear's answer + 300 ms)
        self.tail_until = 0
        self.answer_at = 0  # the tick the avatar answers the last clear; until then no reply starts
        self.answered = True  # whether that answer comes (False: none within 2 s)
        self.held = False  # a reply asked for while the clear's answer was awaited, started at it
        self.last_speech = -1  # the speech loop's index of the last speech picture sent
        self.running = False
        self.pcm_next = False  # the next reply is one the avatar does not answer in time: PCM, its gen used up
        self.as_pcm = False  # the reply being spoken comes as PCM
        self.late_next = False  # the next reply's start goes but the avatar's audio never comes
        self.late = False  # the reply being spoken waits for the avatar's audio that never comes
        self.lost = False  # the avatar left the room (off, lost): every reply as PCM, no video

    def start(self):
        self.running = True
        threading.Thread(target=self.run, daemon=True).start()

    def stop(self):
        self.running = False
        with self.lock:
            sock, self.socket = self.socket, None
        if sock is not None:
            sock.close()

    def reply(self, on):
        """A reply begins or ends, reply{start} and reply{end} paired around it as the extension sends them."""
        edge = None
        with self.lock:
            if self.tick < self.answer_at:  # the clear's answer first: a reply begun meanwhile waits for it
                self.held = on
                return
            if on and not (self.replying or self.as_pcm):
                self.gen += 1  # used up even when the avatar does not answer it
                if self.pcm_next or self.lost:
                    self.pcm_next, self.as_pcm = False, True
                else:
                    self.replying, self.speech_at = True, 0
                    self.late, self.late_next = self.late_next, False
                edge = "start"
            elif not on and (self.replying or self.as_pcm):
                if self.replying:
                    self.replying, self.idle_at = False, 0
                self.as_pcm, self.late = False, False
                edge = "end"
        if edge:
            try:
                self.call.say({"type": "reply", "state": edge})
            except OSError:
                pass

    @classmethod
    def pause_ticks(cls):
        return int(AVATAR["pause"] / 1000 / cls.TICK)

    def pausing(self):
        """Whether the reply being spoken is in its pause between words now: no voice packets."""
        with self.lock:
            return self.replying and not self.late and self.PAUSE_AT <= self.speech_at < self.PAUSE_AT + self.pause_ticks()

    def lose(self):
        """The avatar left the room: off (lost); the replies after come as PCM, no more video."""
        with self.lock:
            self.lost, self.replying, self.as_pcm, self.late = True, False, self.replying or self.as_pcm, False
        self.call.say({"type": "avatar", "state": "off", "reason": "lost"})

    def packet_lost(self):
        """A packet lost on the way from the avatar ends the run: nothing more until the next keyframe."""
        with self.lock:
            self.need_key = True
        LOG["avatar_sent"]["runs_ended"] = LOG["avatar_sent"].get("runs_ended", 0) + 1

    def clear(self):
        """The voice cut off: clear with its gen at once, three more pictures of it in flight, then idle."""
        with self.lock:
            gen, was = self.gen, self.replying or self.as_pcm
            showing = self.replying and not self.late
            self.replying, self.as_pcm, self.late, self.idle_at, self.held = False, False, False, 0, False
            answer = AVATAR["answer"]
            self.answered = answer is not None
            self.answer_at = self.tick + (int(answer / 1000 / self.TICK) if self.answered else int(2 / self.TICK))
            # the media the avatar had queued for the cut reply still comes, with its gen, until the answer + 300 ms
            self.tail_gen = gen if showing else 0
            self.tail_until = self.answer_at + (self.LEAD if self.answered else 0)
        LOG["avatar_clears"].append(gen)
        self.call.say({"type": "clear", "gen": gen})
        if was:
            self.call.say({"type": "reply", "state": "end"})

    def view(self, on):
        """avatar_view: on starts a new run at a keyframe; off sends nothing more (nothing is queued here)."""
        with self.lock:
            self.viewing = on
            if on:
                self.need_key = True

    def attach(self, sock):
        """A newer video socket closes the older one (1000, replaced)."""
        with self.lock:
            old, self.socket = self.socket, sock
            self.need_key = True
        if old is not None:
            old.close(b"replaced")

    def detach(self, sock):
        with self.lock:
            if self.socket is sock:
                self.socket = None

    def run(self):
        began = time.monotonic()
        live_at = 8
        f = fixture()
        while self.running and self.call.open:
            self.tick += 1
            delay = began + self.tick * self.TICK - time.monotonic()
            if delay > 0:
                time.sleep(delay)
            if self.tick == live_at:
                try:
                    self.call.say({"type": "avatar", "state": "live"})
                except OSError:
                    return
            pts = self.tick * int(self.TICK * 1_000_000)
            start = None
            with self.lock:
                if self.held and self.tick >= self.answer_at:
                    # the clear's answer (or 2 s without one): the reply that waited starts now, as PCM without one
                    self.held, self.gen = False, self.gen + 1
                    if self.answered and not self.lost:
                        self.replying, self.speech_at = True, 0
                    else:
                        self.as_pcm = True
                    start = {"type": "reply", "state": "start"}
                if self.replying and self.late and self.speech_at >= self.LATE:
                    # no audio back from the avatar: cleared there (no clear to the app), the reply goes on as PCM
                    # inside the same reply frame, and the pictures go on with gen 0
                    self.replying, self.late, self.as_pcm, self.idle_at = False, False, True, 0
                replying, gen, sock, viewing = self.replying, self.gen, self.socket, self.viewing
                as_pcm, lost, late = self.as_pcm, self.lost, self.late
                tail = self.tail_gen if self.tick < self.tail_until else 0
                if replying:
                    at = self.speech_at
                    self.speech_at += 1
                else:
                    at = self.idle_at
                    self.idle_at += 1
            if start is not None:
                try:
                    self.call.say(start)
                except OSError:
                    return
            if as_pcm:  # the extension's own voice: 20 ms of 24 kHz PCM16 with its type byte
                try:
                    self.call.frame(0x2, b"\x01" + bytes(960))
                    LOG["avatar_sent"]["pcm"] += 1
                except OSError:
                    return
            if replying and not late:
                key, packet = f["A"][at % len(f["A"])]
                # a reply's leading 300 ms of silence sends nothing, as the avatar's Opus DTX does, nor a pause
                if at >= self.LEAD and not self.PAUSE_AT <= at < self.PAUSE_AT + self.pause_ticks():
                    try:
                        self.call.frame(0x2, opus_frame(gen, pts, packet))
                        LOG["avatar_sent"]["voice"] += 1
                    except OSError:
                        return
            # video only once live, viewed and on an open socket
            if self.tick % 2 or self.tick < live_at or lost or sock is None or not viewing or AVATAR["video"] != "on":
                continue
            if tail and not replying:  # the cut reply's queued pictures, its gen on them
                speech = f["S"]
                with self.lock:
                    self.last_speech = (self.last_speech + 1) % len(speech)
                    key, unit = speech[self.last_speech]
                    # the idle loop after the tail starts at its keyframe: its pictures refer to its own, not to these
                    self.idle_at = 0
                    if self.need_key and not key:
                        continue
                    self.need_key = False
                self.send(sock, video_frame(tail, pts, key, unit), "stale")
                continue
            # a reply waiting for the avatar's audio: the avatar does not speak yet, its pictures carry the reply's gen
            loop = f["S"] if replying and not late else f["I"]
            index = (at // 2) % len(loop)
            key, unit = loop[index]
            with self.lock:
                if self.need_key and not key:
                    continue
                self.need_key = False
            if replying and not late:
                self.last_speech = index
            kind = ("late" if late else "speech") if replying else "idle"
            self.send(sock, video_frame(gen if replying else 0, pts, key, unit), kind)

    def send(self, sock, frame, kind):
        try:
            sock.send(0x2, frame)
            LOG["avatar_sent"][kind] += 1
        except OSError:
            self.detach(sock)


class _VideoSocket:
    def __init__(self, h):
        self.h, self.lock, self.open = h, threading.Lock(), True

    def send(self, op, data):
        n = len(data)
        hdr = bytes([0x80 | op]) + (bytes([n]) if n < 126 else bytes([126]) + struct.pack(">H", n) if n < 65536 else bytes([127]) + struct.pack(">Q", n))
        with self.lock:
            if not self.open:
                raise OSError("closed")
            self.h.wfile.write(hdr + data)
            self.h.wfile.flush()

    def close(self, reason=None):
        with self.lock:
            if self.open and reason is not None:
                try:
                    payload = struct.pack(">H", 1000) + reason
                    self.h.wfile.write(bytes([0x88, len(payload)]) + payload)
                    self.h.wfile.flush()
                except OSError:
                    pass
            self.open = False


def serve_avatar(h, q):
    """GET …/voice/avatar/ws?call=<ready.avatar.token>: that call's pictures; an unknown or ended token is a 404. The
    parameter is `call`: a hub removes `token` (its own auth) before an extension sees the query, so it is never read."""
    token = (q.get("call") or [""])[0]
    with CALLS_LOCK:
        call = next((c for c in CALLS if c.media is not None and c.avatar_token == token), None)
    if call is None:
        h.send_json({"code": "avatar_not_found", "error": "no call with that avatar token"}, 404)
        return
    _upgrade(h)
    LOG["avatar_sockets"] += 1
    sock = _VideoSocket(h)
    call.media.attach(sock)
    try:
        while sock.open:
            frame = _read_frame(h.rfile)
            if frame is None or frame[0] == 8:
                break
            if frame[0] == 9:
                sock.send(0xA, frame[1])
    except OSError:
        pass
    finally:
        sock.close()
        call.media.detach(sock)
        h.close_connection = True
