"""Sentry SDK envelopes (#35649, #35954; docs/apple/ios.md "Sentry SDK"): MOCK_TELEMETRY_SDK=<directory>.

Answers POST /api/v1/telemetry/envelope (docs/protocol/protocol.md "Sentry SDK envelopes") whether the switch is on or
not. On, the hub offers the `telemetry_sdk` feature and answers 200 {"enabled": true}, keeping each envelope the app
sends as <n>.envelope in the directory the switch names (any other non-empty value keeps none). Off, it answers
200 {"enabled": false}, as a server without a backend does.
"""
import itertools
import os

MODE = os.environ.get("MOCK_TELEMETRY_SDK", "")
HELP = ("MOCK_TELEMETRY_SDK=<directory>  the telemetry_sdk feature; each Sentry SDK envelope the app sends is kept "
        "there as <n>.envelope (any other value keeps none) (#35649)")
ENVELOPES = itertools.count(1)


def envelope(h, req):
    if MODE and os.path.isdir(MODE):
        with open(os.path.join(MODE, "%d.envelope" % next(ENVELOPES)), "wb") as f:
            f.write(req.body or b"")
    h.send_json({"enabled": bool(MODE)})


def register(d):
    d.help(HELP)
    d.route("POST", "/api/v1/telemetry/envelope", envelope)
    if MODE:
        d.feature("telemetry_sdk")
