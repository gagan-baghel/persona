#!/usr/bin/env python3
"""Exercise the public PICO accessibility tree on a Space Pro demo cockpit.

With adb and pico-cli on PATH, open the demo on a test emulator, then run
python3 tools/check_quick_switcher.py --device <serial> from android/spacepro.
"""

import argparse
import json
from pathlib import Path
import subprocess
import time
import xml.etree.ElementTree as ET


def labels_for(controls):
    names = {c.get("name") for c in controls}
    for folder in ("values", "values-zh", "values-ja"):
        path = Path(__file__).resolve().parents[1] / "src/main/res" / folder / "strings.xml"
        labels = {s.attrib["name"]: s.text for s in ET.parse(path).findall("string")}
        if labels["spacepro_exit_demo"] in names:
            return labels
    raise AssertionError("Open the demo cockpit before running this test")


def has_action(control, key):
    return any(a["key"] == key for a in control.get("actions", []))


def is_selected(node):
    # Spatial Compose maps Selected on an actionable button to Android's checked state.
    return any(state in ("checked", "selected") for state in node.get("state", []))


def check(device, package):
    def interact(command, *args):
        result = json.loads(subprocess.check_output([
            "pico-cli", "interact", command, "--device", device, "--package", package,
            "--format", "json", *args,
        ], timeout=60))
        assert result["tool_status"] == "SUCCESS", result["summary"]
        return result["data"]

    def controls():
        data = interact("query")
        assert not data["partial"], "Cannot check modal isolation on a partial tree"
        return data["controls"] + data.get("content", [])

    def perform(node, key, *args):
        action = next(a for a in node["actions"] if a["key"] == key)
        result = interact("perform", "--node", node["node"], "--action-id", str(action["id"]), *args)
        assert result["performed"], "Action failed: " + key

    def click(nodes, label):
        button, = [n for n in nodes if n.get("name") == label and has_action(n, "click")]
        perform(button, "click")

    def key(code):
        subprocess.run(
            ["adb", "-s", device, "shell", "input", "-d", "0", "keyevent", "KEYCODE_" + code],
            check=True, timeout=15,
        )

    def wait_for(predicate, message):
        deadline = time.monotonic() + 20
        while True:
            nodes = controls()
            if predicate(nodes):
                return nodes
            if time.monotonic() >= deadline:
                raise AssertionError(message)

    home = controls()
    labels = labels_for(home)
    opener = labels["spacepro_quick_switcher_open"]
    settings = labels["spacepro_nav_settings"]
    close = labels["spacepro_close"]
    search = labels["spacepro_quick_switcher_placeholder"]
    empty = labels["spacepro_quick_switcher_empty"]
    home_windows = {n["window"] for n in home if has_action(n, "click")}

    def cockpit(nodes):
        actions = {n.get("name") for n in nodes if has_action(n, "click")}
        windows = {n["window"] for n in nodes if has_action(n, "click")}
        return {settings, opener} <= actions and search not in actions and home_windows <= windows

    def opened(nodes):
        return any(n.get("name") == close and has_action(n, "click") for n in nodes)

    def modal(nodes):
        fields = [n for n in nodes if n["role"] == "EditText"]
        assert len(fields) == 1 and fields[0].get("name") == search, "Expected one named search field"
        assert "focused" in fields[0].get("state", [])
        assert has_action(fields[0], "set_text")
        assert all(n["window"] == fields[0]["window"] for n in nodes), "Background window leaked"
        lists = {n["node"] for n in nodes if any(a["key"].startswith("scroll_") for a in n.get("actions", []))}
        buttons = [n for n in nodes if n["role"] == "Button"]
        rows = [n for n in buttons if n.get("parent") in lists]
        for row in rows:
            name = row.get("name", "")
            assert name and has_action(row, "click"), "Clipped or highlighted row lost its label or action"
            words = name.split()
            middle = len(words) // 2
            assert words[:middle] != words[middle:], "Row and children announced the same label twice"
        assert [n.get("name") for n in buttons if n not in rows] == [close], "Unexpected cockpit or backdrop button"
        assert all(n in fields + buttons for n in nodes if has_action(n, "click"))
        selected = [n for n in nodes if is_selected(n)]
        assert len(selected) == (1 if rows else 0)
        assert not rows or selected[0] in rows
        return rows, selected

    assert cockpit(home)
    click(home, opener)
    current = wait_for(opened, "Switcher did not open")
    rows, selected = modal(current)
    assert len(rows) >= 2 and selected == rows[:1], "First result should be selected"
    first, second = rows[0]["name"], rows[1]["name"]
    assert first != second
    for code, target in (("DPAD_DOWN", second), ("DPAD_UP", first)):
        key(code)
        current = wait_for(
            lambda ns: any(n.get("name") == target and is_selected(n) for n in ns),
            "Selection did not follow " + code,
        )
        modal(current)

    field = next(n for n in current if n["role"] == "EditText")
    arguments = {"ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE": "zzzzzzzzzzzzzzzz"}
    perform(field, "set_text", "--arguments", json.dumps(arguments))
    no_match = wait_for(lambda ns: any(n.get("name") == empty for n in ns), "Missing empty state")
    assert modal(no_match) == ([], [])
    click(no_match, close)
    restored = wait_for(cockpit, "Close did not restore cockpit controls")
    click(restored, opener)
    _, selected = modal(wait_for(opened, "Reopen failed"))
    assert selected and selected[0]["name"] == first
    key("ESCAPE")
    wait_for(cockpit, "Escape did not restore cockpit controls")
    print("Quick Switcher accessibility checks passed")


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run with Python assertions enabled")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--device", required=True)
    parser.add_argument("--package", default="com.example.persona.spacepro")
    args = parser.parse_args()
    check(args.device, args.package)
