"""Opt-in direction clearing, with one earlier transcript window for iOS screenshots."""

import os
from datetime import datetime, timedelta, timezone
from urllib.parse import unquote


MODE = os.environ.get("MOCK_DIRECTION_CLEAR", "")


def register(d):
    d.help("MOCK_DIRECTION_CLEAR=idle|busy|blocked|cleared  direction /clear with MOCK_LEADERS=1 (#20862)")
    if MODE not in {"idle", "busy", "blocked", "cleared"} or not d.hub.MOCK_LEADERS:
        return
    hub = d.hub
    lead = hub.MOCK_LEADERS[0]
    path = f"/api/v1/assistant/conversations/{lead}"
    items_path = f"/api/v1/sessions/server/{lead}/items"
    old = [hub.it("user", "text", 20, text="What should we do next?"),
           hub.it("assistant", "text", 19, text="The outline is ready for review.")]
    floor = old[-1]["seq"]
    state = {}

    def reset():
        state.update(epoch=2 if MODE == "cleared" else 1, operation=None, proof=None,
                     at=datetime.now(timezone.utc).isoformat())

    reset()
    d.on_reset(reset)
    d.feature("assistant_direction_clear")
    d.feature("mock_direction_clear_dialog", when=lambda: MODE in {"busy", "blocked"} and state["epoch"] == 1)

    def history():
        return "direction-" + str(state["epoch"])

    def segments(h, _req):
        return h.send_json({"enabled": True, "epoch": state["epoch"], "direction_clear": True})

    def clear(h, req):
        body = req.json()
        operation = body.get("operation_id")
        receipt = {"operation_id": operation, "epoch": state["epoch"], "phase": "accepted",
                   "history": history(), "clear_floor_seq": floor, "clear_floor_at": state["at"]}
        if operation and operation == state["operation"]:
            return h.send_json(receipt)
        if body.get("machine_id") != "server" or body.get("expected_epoch") != state["epoch"]:
            return h.send_json({"code": "segment_clear_epoch_changed", "message": "The chat changed."}, 409)
        if MODE == "blocked":
            return h.send_json({"code": "segment_interaction_pending", "message": "Answer the waiting card first."}, 409)
        if MODE == "busy" and state["epoch"] == 1:
            if not body.get("confirmation_token"):
                expires = datetime.now(timezone.utc) + timedelta(minutes=2)
                confirmation = {"status": "working", "turn_id": "turn-104", "expires_at": expires.isoformat()}
                state["proof"] = (operation, expires)
                return h.send_json({"code": "segment_confirmation_required", "message": "Confirm this turn.",
                                    "state": confirmation, "confirmation_token": "example-proof"}, 409)
            proof = state["proof"]
            if not proof or proof[0] != operation or body["confirmation_token"] != "example-proof" or datetime.now(timezone.utc) >= proof[1]:
                return h.send_json({"code": "segment_confirmation_expired", "message": "Confirmation expired."}, 409)
        state.update(epoch=state["epoch"] + 1, operation=operation, at=datetime.now(timezone.utc).isoformat())
        receipt.update(epoch=state["epoch"], history=history(), clear_floor_at=state["at"])
        return h.send_json(receipt)

    def page(query):
        cleared = state["epoch"] > 1
        boundary = {"clear_floor_seq": floor} if cleared else {}
        earlier = query.get("include_before_clear") == ["1"]
        if any(query.get("around_seq") == [str(item["seq"])] for item in old):
            earlier = True
        shown = [] if cleared and not earlier else old
        before = query.get("before_seq")
        if before:
            shown = [item for item in shown if item["seq"] < int(before[0])]
        if query.get("user_inputs") == ["1"]:
            inputs = [{"id": it["id"], "seq": it["seq"]} for it in shown if it["role"] == "user"]
            return {"total": len(inputs), "inputs": inputs, "history": history(), **boundary}
        start = 0 if shown else floor
        return {"items": shown, "history": history(), "has_more": False, "from_seq": start, "to_seq": floor, **boundary}

    def feed(h, req):
        if state["epoch"] == 1:
            return h.send_json({"items": [], "next_cursor": ""})
        earlier = req.query.get("before_clear") == ["1"]
        cards = [{"id": "old-notice", "conversation": lead, "kind": "notice", "at": old[-1]["ts"],
                  "body": {"text": "An earlier task update"}}] if earlier else []
        return h.send_json({"items": cards, "next_cursor": "", "clear_floor_at": state["at"]})

    def subscribe(ws, msg):
        if msg.get("machine_id") != "server" or msg.get("session_id") != lead:
            return False
        ws.send({"type": "items", "machine_id": "server", "session_id": lead, "backlog": True, **page({})})
        return True

    d.route("GET", path + "/segments", segments)
    d.route("POST", path + "/clear", clear)
    d.route("GET", path + "/feed", feed)
    def full_item(h, req):
        item_id = unquote(req.match["item"])
        item = next((item for item in old if item["id"] == item_id), None)
        if item is None:
            return h.send_json({"message": "Message not found."}, 404)
        return h.send_json(item)

    d.route("GET", items_path, lambda h, req: h.send_json(page(req.query)))
    d.route("GET", items_path + r"/(?P<item>[^/]+)/full", full_item)
    d.ws("subscribe", subscribe)
