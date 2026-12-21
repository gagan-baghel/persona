"""Loopback extension for ExtensionFormV18UITests. Set PORT before starting the fixture."""
import json

from extension_charts_hub import hub


def field(name, label, **extra):
    return {"type": "field", "kind": "text", "key": name, "name": name, "label": label, **extra}


workshop = {
    "title": "Workshop registration",
    "sections": [
        {"key": "attendees", "title": "Attendee", "columns": 3, "items": [
            field("first", "Name", bind="attendee", value="Sam"),
            field("badge", "Badge name", bind="attendee", value="Sam"),
            field("table", "Table", value="Garden"),
            {"type": "text", "key": "instructions", "span": "full", "text": "Your badge is ready at the welcome desk."},
        ]},
        {"key": "venue", "title": "Venue", "collapsible": True, "items": [
            {"type": "text", "key": "address", "text": "Meet in the garden room."},
        ]},
        {"key": "access", "title": "Entry code", "collapsible": True, "collapsed": True, "items": [
            {"type": "button", "title": "Copy entry code", "action": {"id": "copy-entry",
             "copy": {"text": "sample-entry", "sensitive": True, "clear_after_seconds": 5, "toast": "Entry code copied"}}},
        ]},
        {"key": "navigation", "items": [
            {"type": "button", "title": "Guest details", "action": {"id": "guest", "push": {
                "ui": "guest", "title": "Guest details", "presentation": "sheet"}}},
        ]},
    ],
}
guest = {"title": "Guest details", "sections": [{"items": [
    field("first", "Guest name", bind="attendee", value="Guest"),
    {"type": "text", "text": "Add a guest to your workshop reservation."},
]}]}


def showcase(handler, ui, body):
    request = json.loads(body) if body else {}
    if request.get("action") or request.get("context", {}).get("ui_version") != 18:
        handler.send_json({"error": "Unexpected form request"}, 400)
    else:
        handler.send_json({"view": guest if ui == "guest" else workshop})
    return True


if __name__ == "__main__":
    hub.mock_showcase = showcase
    with hub.ThreadingHTTPServer(("127.0.0.1", hub.PORT), hub.H) as server:
        server.serve_forever()
