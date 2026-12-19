"""The hub's To-dos board with its due buckets (#19376), a domain of mock_domains.py.

MOCK_TODO_BOARD=1: GET /api/v1/todos carries `board` as a todos_v2 manager sends it (schema/wire/todo-board.schema.json),
built from the mock's to-dos: status groups by a rough reading of each row (closed: Done or Cancelled; Someday; an
open ask: Needs you; an Agent on it: Working; else To do), their counts, and `due`, the open to-dos by when they are
due in the assistant's time zone, by the hub's rules (server/internal/assistant/todo/duegroups): overdue (the most
recently due first), due today (all-day first, then by time) and later (by day, then the undated), with the next
moment a to-do changes bucket; two made-up to-dos are due today (one all day, one later today when the mock starts
before 22:30). Read at request time, so a to-do due at 16:00 today is Today before then and Overdue after. Direction
groups and the sidebar tree are empty; project groups and pending decisions are left out. Not with MOCK_TODO_VIEW.
MOCK_TODO_BOARD=old: the same board without `due`, as a manager from before #19376 sends it.
"""
import copy
import os
from datetime import date, datetime, timedelta, timezone

HELP = ("MOCK_TODO_BOARD=1|old  GET /api/v1/todos carries the todos_v2 `board` built from the mock's to-dos, with `due`: "
        "the open to-dos overdue / due today / later in the assistant's zone and the next boundary (#19376); old: no `due`")

SECTIONS = ["needs_you", "can_wait", "in_progress", "pending_review", "waiting", "todo", "someday", "done", "cancelled"]
OPEN = {"needs_you", "can_wait", "in_progress", "pending_review", "waiting", "todo"}


def section(row):
    """Where a row stands on the board, roughly as a manager places it."""
    if row.get("done_at"):
        return "cancelled" if row.get("cancelled_at") or row.get("done_by") == "cancelled" else "done"
    if row.get("someday_until"):
        return "someday"
    if row.get("ask"):
        return "needs_you"
    if any(not a.get("released_at") for a in row.get("agents") or []):
        return "in_progress"
    return "todo"


def _parse(at):
    return datetime.fromisoformat(at.replace("Z", "+00:00"))


def due_moments(row, zone):
    """(at, day, all_day) as projection.DueMoments: when the row falls due, the midnight starting that day in zone, and
    whether it is due on a day; None without a due."""
    if row.get("due_at"):
        at = _parse(row["due_at"])
        local = at.astimezone(zone)
        return at, datetime(local.year, local.month, local.day, tzinfo=zone), False
    if row.get("due_date"):
        d = date.fromisoformat(row["due_date"])
        nxt = d + timedelta(days=1)
        return datetime(nxt.year, nxt.month, nxt.day, tzinfo=zone), datetime(d.year, d.month, d.day, tzinfo=zone), True
    return None


def due(rows, now, zone, zone_name):
    """The board's `due` for rows (in the list's order) at now: duegroups.Board's buckets and next boundary."""
    local = now.astimezone(zone)
    today = datetime(local.year, local.month, local.day, tzinfo=zone)
    overdue, due_today, later, nxt = [], [], [], None
    for index, row in enumerate(rows):
        if section(row) not in OPEN:
            continue
        moments = due_moments(row, zone)
        if moments is None:
            later.append((index, row["id"], None))
            continue
        at, day, all_day = moments
        member = (index, row["id"], (at, day, all_day))
        if now >= at:
            overdue.append(member)
        elif day == today:
            due_today.append(member)
            nxt = at if nxt is None or at < nxt else nxt
        else:
            later.append(member)
            nxt = day if nxt is None or day < nxt else nxt
    overdue.sort(key=lambda m: (-m[2][0].timestamp(), m[0]))

    def soonest(m):
        if m[2] is None:
            return (1, 0, 0, 0, m[0])
        at, day, all_day = m[2]
        return (0, day.timestamp(), 0 if all_day else 1, at.timestamp(), m[0])

    due_today.sort(key=soonest)
    later.sort(key=soonest)
    out = {"groups": [{"key": key, "total_count": len(ms), "visible_count": len(ms), "todo_ids": [m[1] for m in ms]}
                      for key, ms in (("overdue", overdue), ("due_today", due_today), ("later", later))]}
    if nxt is not None:
        out["next_boundary"] = nxt.astimezone(zone).isoformat()
    if zone_name:
        out["zone"] = zone_name
    return out


def board(rows, now, zone, zone_name, with_due=True):
    """A todos_v2 board for rows: every section listed in the manager's order, the counts, and `due` (with_due)."""
    by_section = {key: [] for key in SECTIONS}
    for row in rows:
        by_section[section(row)].append(row["id"])
    counts = {key: len(ids) for key, ids in by_section.items()}
    counts["open_total"] = sum(counts[key] for key in OPEN)
    out = {
        "status_groups": [{"key": key, "total_count": len(ids), "visible_count": len(ids),
                           "entries": [{"todo_id": tid} for tid in ids]} for key, ids in by_section.items()],
        "direction_groups": [],
        "sidebar_tree": [],
        "counts": counts,
    }
    if with_due:
        out["due"] = due(rows, now, zone, zone_name)
    return out


def register(d):
    d.help(HELP)
    mode = os.environ.get("MOCK_TODO_BOARD", "")
    if mode not in ("1", "old"):
        return
    hub = d.hub
    name = hub.ASSISTANT_CONFIG.get("timezone") or ""
    zone = hub.zone_info(name) if name else timezone.utc
    # Something due today whatever the hour the mock starts: a day due today, and a moment later today when there is
    # room for one (the fixtures' own times today may all have passed).
    start = hub.NOW.astimezone(zone)
    extra = [{"id": "todo_due_library", "title": "Renew library books", "notes": "", "due_date": start.date().isoformat(),
              "done_at": None, "created_at": hub.ago(hours=5), "updated_at": hub.ago(hours=5), "spaces": [], "agents": []}]
    tonight = (start + timedelta(minutes=90)).replace(second=0, microsecond=0)
    if tonight.date() == start.date():
        extra.append({"id": "todo_due_call", "title": "Call the plumber back", "notes": "",
                      "due_at": tonight.astimezone(timezone.utc).isoformat().replace("+00:00", "Z"), "done_at": None,
                      "created_at": hub.ago(hours=3), "updated_at": hub.ago(hours=3), "spaces": [], "agents": []})
    hub.TODOS_INIT.extend(extra)
    hub.TODOS.extend(copy.deepcopy(extra))

    def todos(h, req):
        rows = hub.sorted_todos()
        return h.send_json({"todos": rows,
                            "board": board(rows, datetime.now(timezone.utc), zone, name, with_due=mode == "1")})

    d.route("GET", "/api/v1/todos", todos)
