"""Loopback showcase page for ExtensionChartV17UITests. Set PORT to choose the listening port."""
import importlib.util
import os
from pathlib import Path

os.environ["MOCK_EXTENSIONS"] = "1"
os.environ["MOCK_EXTENSION_SHOWCASE"] = "1"
root = Path(__file__).resolve().parents[3]
spec = importlib.util.spec_from_file_location("chart_mock", root / "scripts/mock/mock_hub.py")
hub = importlib.util.module_from_spec(spec)
spec.loader.exec_module(hub)


def series(name, color, values, **fields):
    return dict(name=name, color=color, points=[
        {"label": day, "value": value} if value is not None else {"label": day, "value": 0, "missing": True}
        for day, value in zip(("Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"), values)
    ], **fields)


chart = {
    "type": "chart", "kind": "bar", "key": "week", "title": "Activity and sleep", "unit": "steps", "right_unit": "h",
    "series": [
        series("Walking", "teal", [6200, 8400, 7100, None, 7900, 9400, 6800]),
        series("Morning walk", "blue", [2800, 3200, None, 3100, None, 3900, 2700], kind="area"),
        series("Sleep", "purple", [7, 7.8, None, 8.2, None, 6.8, 7.6], kind="line", axis="right"),
    ],
    "reference_lines": [{"label": "Daily goal", "value": 8000, "tone": "positive"}],
    "reference_bands": [{"label": "Sleep range", "from": 7, "to": 8, "axis": "right", "tone": "caution"}],
}

if __name__ == "__main__":
    def showcase(handler, ui, body):
        handler.send_json({"view": {"title": "This week", "sections": [{"items": [chart]}]}})
        return True

    hub.mock_showcase = showcase
    with hub.ThreadingHTTPServer(("127.0.0.1", hub.PORT), hub.H) as server:
        server.serve_forever()
